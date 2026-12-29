package engine

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
)

func TestStateTransfer(t *testing.T) {
	dir := t.TempDir()
	key, wrong, file := dir+"/key", dir+"/wrong", dir+"/snapshot"
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	reject := func(e error) {
		t.Helper()
		if e == nil {
			t.Fatal("expected rejection")
		}
	}
	must(NewTransferKey(key))
	must(NewTransferKey(wrong))
	reject(NewTransferKey(key))
	s, e := Open(dir, "source")
	must(e)
	s.Generation = 42
	s.Plugin = json.RawMessage(`{"name":"sensitive-token"}`)
	s.Active = "unfinished"
	must(s.save(nil, nil))
	s.Close()
	export := func() error { return Transfer(dir, "source", file, key, false) }
	reject(export())
	s, e = Open(dir, "source")
	must(e)
	s.Active = ""
	must(s.save(nil, &Event{Run: "sample", Status: "sensitive-token"}))
	s.Close()
	must(export())
	reject(export())
	raw, e := os.ReadFile(file)
	must(e)
	if bytes.Contains(raw, []byte("sensitive-token")) {
		t.Fatal("plaintext snapshot")
	}
	dest := dir + "/new"
	reject(Transfer(dest, "source", file, wrong, true))
	reject(Transfer(dest, "different", file, key, true))
	reject(Transfer(dir, "source", file, key, true))
	must(Transfer(dest, "source", file, key, true))
	d, e := Diagnose(dest, "source")
	must(e)
	if d.Generation != 42 || d.LastStatus != "other" || !d.Plugin || d.Events != 1 {
		t.Fatal(d)
	}
	must(os.Chmod(key, 0644))
	reject(Transfer(dir+"/unsafe", "source", file, key, true))
}
