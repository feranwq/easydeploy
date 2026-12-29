// Package artifact signs flat local bundles. Trust is supplied separately.
package artifact

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
)

func Sum(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

var name = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.-]*$")

type Bundle struct {
	Digest string
	Files  map[string]string
	cache  string
}

func WriteNew(path string, b []byte) error {
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(b)
	return errors.Join(e, f.Close())
}
func Keygen(file string) error {
	pub, key, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		return e
	}
	if e = WriteNew(file, key.Seed()); e != nil {
		return e
	}
	return WriteNew(file+".pub", pub)
}
func digest(file string) (string, error) {
	info, e := os.Lstat(file)
	if e != nil || !info.Mode().IsRegular() {
		return "", errors.New("missing or non-regular artifact")
	}
	f, e := os.Open(file)
	if e != nil {
		return "", e
	}
	defer f.Close()
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil {
		return "", e
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func Build(src, out, keyfile string) error {
	seed, e := os.ReadFile(keyfile)
	if e != nil || len(seed) != ed25519.SeedSize {
		return errors.New("invalid signing key")
	}
	entries, e := os.ReadDir(src)
	if e != nil {
		return e
	}
	if len(entries) == 0 {
		return errors.New("empty bundle")
	}
	if e = os.Mkdir(out, 0700); e != nil {
		return e
	}
	files := map[string]string{}
	for _, ent := range entries {
		n := ent.Name()
		if !name.MatchString(n) {
			return fmt.Errorf("invalid artifact name %q", n)
		}
		input := filepath.Join(src, n)
		hash, e := digest(input)
		if e != nil {
			return fmt.Errorf("%s: %w", n, e)
		}
		if hash == Sum(seed) {
			return errors.New("signing key in bundle input")
		}
		if e = cacheFile(input, out, hash); e != nil {
			return e
		}
		files[n] = hash
	}
	raw, _ := json.Marshal(files)
	if e = WriteNew(filepath.Join(out, "manifest.json"), raw); e != nil {
		return e
	}
	return WriteNew(filepath.Join(out, "manifest.sig"), ed25519.Sign(ed25519.NewKeyFromSeed(seed), raw))
}
func cacheFile(src, dir, hash string) error {
	target := filepath.Join(dir, hash)
	if current, e := digest(target); e == nil && current == hash {
		return nil
	}
	f, e := os.Open(src)
	if e != nil {
		return e
	}
	defer f.Close()
	tmp, e := os.CreateTemp(dir, ".blob-")
	if e != nil {
		return e
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	_, e = io.Copy(io.MultiWriter(tmp, h), f)
	if e = errors.Join(e, tmp.Close()); e != nil {
		return e
	}
	if hex.EncodeToString(h.Sum(nil)) != hash {
		return errors.New("artifact changed during copy")
	}
	return os.Rename(tmp.Name(), target)
}
func Verify(dir, pub, cache string) (Bundle, error) {
	b := Bundle{cache: cache}
	key, e := os.ReadFile(pub)
	if e != nil || len(key) != ed25519.PublicKeySize {
		return b, errors.New("invalid trust key")
	}
	raw, e := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if e != nil {
		return b, e
	}
	sig, e := os.ReadFile(filepath.Join(dir, "manifest.sig"))
	if e != nil || !ed25519.Verify(key, raw, sig) {
		return b, errors.New("invalid bundle signature")
	}
	if json.Unmarshal(raw, &b.Files) != nil || len(b.Files) == 0 {
		return b, errors.New("bad manifest")
	}
	b.Digest = Sum(raw)
	if cache != "" {
		if e = os.MkdirAll(cache, 0700); e != nil {
			return b, e
		}
	}
	for n, h := range b.Files {
		if !name.MatchString(n) || len(h) != 64 || !name.MatchString(h) {
			return b, errors.New("invalid manifest entry")
		}
		src := filepath.Join(dir, h)
		if got, e := digest(src); e != nil || got != h {
			return b, fmt.Errorf("missing or corrupt artifact %s", n)
		}
		if cache != "" {
			if e = cacheFile(src, cache, h); e != nil {
				return b, e
			}
		}
	}
	return b, nil
}
func (b Bundle) Open(hash string) (*os.File, error) {
	path := filepath.Join(b.cache, hash)
	if got, e := digest(path); e != nil || got != hash {
		return nil, errors.New("cache verification failed")
	}
	return os.Open(path)
}

// CacheBuiltin stages controller-owned resources outside the signed input manifest.
func (b Bundle) CacheBuiltin(data []byte) (string, error) {
	if b.cache == "" {
		return "", errors.New("missing asset cache")
	}
	h := Sum(data)
	path := filepath.Join(b.cache, h)
	if e := WriteNew(path, data); e != nil && !os.IsExist(e) {
		return "", e
	}
	if got, e := digest(path); e != nil || got != h {
		return "", errors.New("corrupt built-in asset")
	}
	return h, nil
}
