package prepare

import (
	"archive/tar"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"

	"easydeploy/internal/artifact"
)

func TestCacheIntegrity(t *testing.T) {
	b := Builder{Cache: t.TempDir()}
	data := []byte("expected")
	path := filepath.Join(b.Cache, "file")
	if e := os.WriteFile(path, data, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := b.fetch(t.Context(), "invalid", "file", artifact.Sum(data)); e != nil {
		t.Fatal(e)
	}
	if _, e := b.fetch(t.Context(), "invalid", "file", artifact.Sum(nil)); e == nil {
		t.Fatal("accepted corrupt file")
	}
}
func TestRejectMalformedCPIO(t *testing.T) {
	for _, v := range [][]byte{nil, make([]byte, 110), append([]byte("070701"), make([]byte, 104)...)} {
		if e := readCPIO(bytes.NewReader(v), tar.NewWriter(io.Discard), map[string]bool{}); e == nil {
			t.Fatal("bad header accepted")
		}
	}
}
