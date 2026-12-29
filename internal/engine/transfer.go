package engine

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"easydeploy/internal/artifact"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

func existing(root, env string) (*Store, error) {
	if !validName.MatchString(env) {
		return nil, errors.New("invalid environment")
	}
	st, e := os.Lstat(filepath.Join(root, env, "state.db"))
	if e != nil || !st.Mode().IsRegular() || st.Size() == 0 {
		return nil, errors.New("missing state")
	}
	return Open(root, env)
}

// Diagnostics deliberately exclude raw events, paths, names, credentials and plugin JSON.
type Diagnostics struct {
	Generation, Owners, Bindings, Retained, Events int
	Active, Plugin                                 bool
	LastStatus                                     string
}

func Diagnose(root, env string) (Diagnostics, error) {
	s, e := existing(root, env)
	if e != nil {
		return Diagnostics{}, e
	}
	defer s.Close()
	d := Diagnostics{Generation: s.Generation, Owners: len(s.Owners), Bindings: len(s.Bindings), Retained: len(s.Retained), Active: s.Active != "", Plugin: len(s.Plugin) > 0 && string(s.Plugin) != "null"}
	if e = s.db.QueryRow("SELECT count(*) FROM events").Scan(&d.Events); e != nil || d.Events == 0 {
		return d, e
	}
	var b []byte
	if e = s.db.QueryRow("SELECT data FROM events ORDER BY rowid DESC LIMIT 1").Scan(&b); e != nil {
		return d, e
	}
	var ev Event
	if e = json.Unmarshal(b, &ev); e != nil {
		return d, e
	}
	switch ev.Status {
	case "running", "failed", "succeeded", "approved", "abandoned", "skipped":
		d.LastStatus = ev.Status
	default:
		d.LastStatus = "other"
	}
	return d, nil
}

func transferCipher(path string) (cipher.AEAD, error) {
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() != 32 {
		return nil, errors.New("private 32-byte migration key required")
	}
	key, e := os.ReadFile(path)
	if e != nil {
		return nil, e
	}
	block, e := aes.NewCipher(key)
	if e != nil {
		return nil, e
	}
	return cipher.NewGCMWithRandomNonce(block)
}
func NewTransferKey(path string) error {
	k := make([]byte, 32)
	if _, e := rand.Read(k); e != nil {
		return e
	}
	return artifact.WriteNew(path, k)
}
func Transfer(root, env, path, key string, restore bool) error {
	if !validName.MatchString(env) {
		return errors.New("invalid environment")
	}
	a, e := transferCipher(key)
	if e != nil {
		return e
	}
	aad := []byte("easydeploy-state-v1/" + env)
	if !restore {
		s, e := existing(root, env)
		if e != nil {
			return e
		}
		defer s.Close()
		if s.Active != "" {
			return errors.New("resolve active run before export")
		}
		// Hold the environment lock and take a consistent SQLite snapshot.
		tmp, e := os.MkdirTemp(s.Dir, "snapshot-")
		if e != nil {
			return e
		}
		defer os.RemoveAll(tmp)
		db := filepath.Join(tmp, "state.db")
		if _, e = s.db.Exec("VACUUM INTO ?", db); e != nil {
			return e
		}
		b, e := os.ReadFile(db)
		if e != nil {
			return e
		}
		return artifact.WriteNew(path, a.Seal(nil, nil, b, aad))
	}
	raw, e := os.ReadFile(path)
	if e != nil {
		return e
	}
	data, e := a.Open(nil, nil, raw, aad)
	if e != nil {
		return errors.New("snapshot authentication failed")
	}
	if e = os.MkdirAll(root, 0700); e != nil {
		return e
	}
	dst := filepath.Join(root, env)
	if e = os.Mkdir(dst, 0700); e != nil {
		return errors.New("restore requires an unused environment directory")
	}
	tmp := filepath.Join(dst, ".incoming")
	if e = artifact.WriteNew(tmp, data); e != nil {
		return e
	}
	return os.Rename(tmp, filepath.Join(dst, "state.db"))
}
