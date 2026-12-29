package prepare

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/klauspost/compress/zstd"
)

func archive(dst string, build func(*tar.Writer) error) error {
	f, e := os.Create(dst)
	if e != nil {
		return e
	}
	gz, _ := gzip.NewWriterLevel(f, gzip.BestSpeed)
	tw := tar.NewWriter(gz)
	return errors.Join(build(tw), tw.Close(), gz.Close(), f.Close())
}

func (b Builder) mysql(ctx context.Context, dir string) error {
	rows := fields("components/mysql/rpm.sha256")
	for _, target := range []struct{ cpu, arch string }{{"aarch64", "arm64"}, {"x86_64", "amd64"}} {
		for _, v := range []string{"8.4.8", "8.4.9"} {
			name := "mysql-" + v + "-" + target.arch + ".tgz"
			err := archive(filepath.Join(dir, name), func(tw *tar.Writer) error {
				count := 0
				seen := map[string]bool{}
				for _, row := range rows {
					file := row[1]
					if !strings.HasSuffix(file, "-"+v+"-1.el9."+target.cpu+".rpm") {
						continue
					}
					src, e := b.fetch(ctx, "https://repo.mysql.com/yum/mysql-8.4-community/el/9/"+target.cpu+"/"+file, file, row[0])
					if e != nil {
						return e
					}
					if e = rpmFiles(src, tw, seen); e != nil {
						return fmt.Errorf("%s: %w", file, e)
					}
					count++
				}
				if count != 6 {
					return errors.New("incomplete MySQL package set")
				}
				for _, file := range []string{"usr/sbin/mysqld", "usr/bin/mysql", "usr/bin/mysqldump", "usr/lib64/mysql/plugin/group_replication.so"} {
					if !seen[file] {
						return fmt.Errorf("missing %s", file)
					}
				}
				return nil
			})
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// Only the SHA-pinned EL9 RPMs are supported. Skip the lead and both headers,
// then stream the zstd-compressed newc payload straight into the delivery tar.
// No RPM scriptlets run and no RPM paths are materialized on the build host.
func rpmFiles(src string, tw *tar.Writer, seen map[string]bool) error {
	f, e := os.Open(src)
	if e != nil {
		return e
	}
	defer f.Close()
	var lead [96]byte
	if _, e = io.ReadFull(f, lead[:]); e != nil || binary.BigEndian.Uint32(lead[:]) != 0xedabeedb {
		return errors.New("invalid RPM lead")
	}
	for i := 0; i < 2; i++ {
		var h [16]byte
		if _, e = io.ReadFull(f, h[:]); e != nil || binary.BigEndian.Uint32(h[:]) != 0x8eade801 {
			return errors.New("invalid RPM header")
		}
		n := int64(binary.BigEndian.Uint32(h[8:]))*16 + int64(binary.BigEndian.Uint32(h[12:]))
		if i == 0 {
			n = (n + 7) &^ 7
		}
		if _, e = f.Seek(n, io.SeekCurrent); e != nil {
			return e
		}
	}
	zr, e := zstd.NewReader(f, zstd.WithDecoderConcurrency(1))
	if e != nil {
		return e
	}
	defer zr.Close()
	return readCPIO(bufio.NewReader(zr), tw, seen)
}

func selected(name string) bool {
	switch name {
	case "usr/bin/mysql", "usr/bin/mysqldump", "usr/sbin/mysqld", "usr/lib64/mysql/plugin/group_replication.so":
		return true
	}
	for _, p := range []string{"usr/lib64/mysql/private/", "usr/lib64/mysql/libmysqlclient.so.", "usr/share/mysql-8.4/", "usr/share/doc/"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func readCPIO(r io.Reader, tw *tar.Writer, seen map[string]bool) error {
	var h [110]byte
	for {
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return err
		}
		if string(h[:6]) != "070701" {
			return errors.New("unsupported CPIO header")
		}
		mode, e1 := strconv.ParseUint(string(h[14:22]), 16, 32)
		size, e2 := strconv.ParseInt(string(h[54:62]), 16, 64)
		length, e3 := strconv.ParseInt(string(h[94:102]), 16, 64)
		if e1 != nil || e2 != nil || e3 != nil || length < 2 || length > 4096 || size < 0 {
			return errors.New("invalid CPIO entry")
		}
		raw := make([]byte, length)
		if _, e := io.ReadFull(r, raw); e != nil {
			return e
		}
		if raw[length-1] != 0 {
			return errors.New("unterminated CPIO name")
		}
		name := strings.TrimPrefix(string(raw[:length-1]), "./")
		if name == "TRAILER!!!" {
			return nil
		}
		if _, e := io.CopyN(io.Discard, r, (-(110 + length))&3); e != nil {
			return e
		}
		data := &io.LimitedReader{R: r, N: size}
		if selected(name) && mode&0170000 != 0040000 {
			if path.Clean(name) != name || !filepath.IsLocal(name) || seen[name] {
				return fmt.Errorf("unsafe or repeated RPM path: %s", name)
			}
			entry := &tar.Header{Name: name, Size: size, Mode: int64(mode & 0777), Typeflag: tar.TypeReg}
			switch mode & 0170000 {
			case 0100000:
			case 0120000:
				if size > 4096 {
					return errors.New("oversize link")
				}
				dest, e := io.ReadAll(data)
				if e != nil {
					return e
				}
				if !filepath.IsLocal(string(dest)) {
					return errors.New("unsafe link target")
				}
				entry.Typeflag = tar.TypeSymlink
				entry.Mode = 0755
				entry.Linkname = string(dest)
				entry.Size = 0
			default:
				return errors.New("unsupported RPM file type")
			}
			if e := tw.WriteHeader(entry); e != nil {
				return e
			}
			if _, e := io.Copy(tw, data); e != nil {
				return e
			}
			seen[name] = true
		}
		if _, e := io.CopyN(io.Discard, r, data.N+((-size)&3)); e != nil {
			return e
		}
	}
}
