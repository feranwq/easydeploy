// Package prepare assembles component inputs on the connected preparation host.
package prepare

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	media "easydeploy"
	"easydeploy/internal/artifact"
)

type Builder struct {
	K8sVersion, K8sArch                string
	HelmFile, ImageArch                string
	Cache, BaseNode, PatchNode, Assets string
	Log                                io.Writer
}

func Digest(path string) (string, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", fmt.Errorf("expected regular file: %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

var client = &http.Client{Timeout: 20 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme != "https" || len(via) > 8 {
		return errors.New("unsafe redirect")
	}
	return nil
}}

func get(ctx context.Context, url string, dst io.Writer, limit int64) error {
	req, e := http.NewRequestWithContext(ctx, "GET", url, nil)
	if e != nil {
		return e
	}
	if req.URL.Scheme != "https" {
		return errors.New("HTTPS required")
	}
	resp, e := client.Do(req)
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}
	n, e := io.Copy(dst, io.LimitReader(resp.Body, limit+1))
	if n > limit {
		return fmt.Errorf("oversize download %s", url)
	}
	return e
}

func (b Builder) fetch(ctx context.Context, url, name, sum string) (string, error) {
	dst := filepath.Join(b.Cache, name)
	if h, e := Digest(dst); !os.IsNotExist(e) {
		if e != nil {
			return "", e
		}
		if h != sum {
			return "", fmt.Errorf("corrupt cache, remove %s and retry", dst)
		}
		return dst, nil
	}
	if b.Log != nil {
		fmt.Fprintln(b.Log, "Downloading", name)
	}
	tmp, e := os.CreateTemp(b.Cache, ".download-*")
	if e != nil {
		return "", e
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	e = errors.Join(get(ctx, url, io.MultiWriter(tmp, h), 1<<30), tmp.Close())
	if e != nil {
		return "", e
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != sum {
		return "", fmt.Errorf("checksum mismatch: %s", name)
	}
	return dst, os.Rename(tmp.Name(), dst)
}

func (b Builder) Controllers(ctx context.Context, exe, version, dir string, platforms []string, current string) ([]string, error) {
	var names []string
	base := "https://github.com/feranwq/easydeploy/releases/download/v" + version + "/"
	var hashes map[string]string
	for _, platform := range platforms {
		file := "easydeploy-" + platform
		src := exe
		if platform != current {
			if hashes == nil {
				var list strings.Builder
				if err := get(ctx, base+"assets.sha256", &list, 16384); err != nil {
					return nil, err
				}
				hashes = map[string]string{}
				for _, line := range strings.Split(list.String(), "\n") {
					if f := strings.Fields(line); len(f) == 2 && len(f[0]) == 64 {
						hashes[f[1]] = f[0]
					}
				}
				own, e := Digest(exe)
				if e != nil || hashes["easydeploy-"+current] != own {
					return nil, errors.New("running controller does not match the published release")
				}
			}
			if hashes[file] == "" {
				return nil, fmt.Errorf("controller not published: %s", file)
			}
			var e error
			src, e = b.fetch(ctx, base+file, file, hashes[file])
			if e != nil {
				return nil, e
			}
		}
		if platform == "darwin-arm64" {
			file = "easydeploy"
		}
		if err := Copy(src, filepath.Join(dir, file), 0700); err != nil {
			return nil, err
		}
		names = append(names, file)
	}
	return names, nil
}

func Copy(src, dst string, mode os.FileMode) error {
	f, e := os.Open(src)
	if e != nil {
		return e
	}
	defer f.Close()
	return write(dst, f, mode)
}
func write(dst string, r io.Reader, mode os.FileMode) error {
	out, e := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if e != nil {
		return e
	}
	_, e = io.Copy(out, r)
	return errors.Join(e, out.Close())
}

func (b Builder) Component(ctx context.Context, id, root, key string) error {
	dir, e := os.MkdirTemp(root, ".component-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(dir)
	var err error
	switch id {
	case "valkey-9.2.2":
		err = b.valkey(ctx, dir)
	case "mysql-8.4":
		err = b.mysql(ctx, dir)
	case "helm":
		err = b.helm(ctx, dir)
	case "kubernetes":
		err = b.kubernetes(ctx, dir)
	default:
		return fmt.Errorf("unknown component %q", id)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", id, err)
	}
	if err = artifact.Build(dir, filepath.Join(root, id+".edbundle"), key); err != nil {
		return err
	}
	return Copy(key+".pub", filepath.Join(root, id+".pub"), 0600)
}

func fields(path string) [][]string {
	data, e := media.Media.ReadFile(path)
	if e != nil {
		panic(e)
	}
	var rows [][]string
	for _, line := range strings.Split(string(data), "\n") {
		if f := strings.Fields(line); len(f) > 0 {
			rows = append(rows, f)
		}
	}
	return rows
}
func (b Builder) valkey(ctx context.Context, dir string) error {
	files, e := media.Media.ReadDir("components/valkey")
	if e != nil {
		return e
	}
	for _, file := range files {
		data, e := media.Media.ReadFile("components/valkey/" + file.Name())
		if e != nil {
			return e
		}
		if e = artifact.WriteNew(filepath.Join(dir, file.Name()), data); e != nil {
			return e
		}
	}
	for _, row := range fields("components/valkey.sha256") {
		name := row[1]
		src, e := b.fetch(ctx, "https://download.valkey.io/releases/"+name, name, row[0])
		if e != nil {
			return e
		}
		if e = extractValkey(src, name, dir); e != nil {
			return e
		}
	}
	return nil
}

func extractValkey(src, name, dir string) error {
	f, e := os.Open(src)
	if e != nil {
		return e
	}
	defer f.Close()
	gz, e := gzip.NewReader(f)
	if e != nil {
		return e
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	arch := "arm64"
	if strings.Contains(name, "x86_64") {
		arch = "amd64"
	}
	prefix := strings.TrimSuffix(name, ".tar.gz") + "/"
	wanted := map[string]string{prefix + "bin/valkey-server": "valkey-server-9.2.2-" + arch}
	if arch == "amd64" {
		wanted[prefix+"share/LICENSE"] = "VALKEY-LICENSE"
	}
	for len(wanted) > 0 {
		h, e := tr.Next()
		if e != nil {
			return fmt.Errorf("incomplete Valkey archive: %w", e)
		}
		dst, ok := wanted[h.Name]
		if !ok {
			continue
		}
		if h.Typeflag != tar.TypeReg || h.Size <= 0 {
			return fmt.Errorf("invalid %s", h.Name)
		}
		if e = write(filepath.Join(dir, dst), tr, 0600); e != nil {
			return e
		}
		delete(wanted, h.Name)
	}
	return nil
}
