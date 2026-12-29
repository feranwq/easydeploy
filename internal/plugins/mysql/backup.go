package mysql

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
)

func checkFile(b backup) error {
	info, e := os.Lstat(b.Path)
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() == 0 {
		return errors.New("missing, unsafe or empty backup")
	}
	f, e := os.Open(b.Path)
	if e != nil {
		return e
	}
	defer f.Close()
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil || fmt.Sprintf("%x", h.Sum(nil)) != b.SHA {
		return errors.New("backup digest mismatch")
	}
	return nil
}
func (c *cluster) dump(n, base string, w io.Writer) error {
	return c.stream(n, c.cli(base, "mysqldump")+" --no-tablespaces --single-transaction --quick --skip-comments --order-by-primary --hex-blob --set-gtid-purged=OFF --triggers --events --routines --databases "+c.opts.Database, nil, w)
}
func (c *cluster) backup(n string) error {
	o := c.obs[n]
	path := c.req.Backup
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	h := sha256.New()
	e = c.dump(n, c.base, io.MultiWriter(f, h))
	if e = errors.Join(e, f.Sync(), f.Close()); e != nil {
		os.Remove(path)
		return e
	}
	v, e := c.inspect(n)
	if e != nil || v.GTID != o.GTID || v.Role != "primary" || v.ReadOnly {
		os.Remove(path)
		return errors.New("data or primary changed during dump; retry during write freeze")
	}
	c.state.Backup = backup{Path: path, SHA: fmt.Sprintf("%x", h.Sum(nil)), GTID: o.GTID, Version: o.Version, Created: time.Now().Unix()}
	return checkFile(c.state.Backup)
}
func (c *cluster) restore(n string) error {
	b := c.state.Backup
	if e := checkFile(b); e != nil {
		return e
	}
	f, e := os.Open(b.Path)
	if e != nil {
		return e
	}
	defer f.Close()
	// Restore the exact bytes verified here, even if the source path changes
	// while the isolated instance is being initialized.
	tmp, e := os.CreateTemp("", "ed-restore-*")
	if e != nil {
		return e
	}
	defer tmp.Close()
	if e = os.Remove(tmp.Name()); e != nil {
		return e
	}
	digest := sha256.New()
	if _, e = io.Copy(io.MultiWriter(tmp, digest), f); e != nil {
		return e
	}
	if fmt.Sprintf("%x", digest.Sum(nil)) != b.SHA {
		return errors.New("backup changed during restore")
	}
	if _, e = tmp.Seek(0, io.SeekStart); e != nil {
		return e
	}
	if _, e = c.prepare(n, true); e != nil {
		return e
	}
	base := c.base + "-restore"
	if e = c.stream(n, c.cli(base, "mysql")+" --binary-mode", tmp, io.Discard); e != nil {
		return e
	}
	h := sha256.New()
	if e = c.dump(n, base, h); e != nil {
		return e
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != b.SHA {
		return errors.New("isolated logical comparison failed")
	}
	c.state.Restored = n + ":" + base + " sha256=" + b.SHA
	return nil
}
