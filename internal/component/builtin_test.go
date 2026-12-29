//go:build embedded

package component

import (
	"easydeploy/internal/transport"
	"testing"
)

func TestBuiltinProxy(t *testing.T) {
	d, n, b := fixture(t)
	for _, arch := range []string{"arm64", "amd64"} {
		delete(b.Files, "ed-proxy-"+arch)
	}
	x, err := Expand(d, n, b, false)
	if err != nil {
		t.Fatal(err)
	}
	hashes := transport.Digests()
	for id, node := range n {
		hash := x.Definitions["cache.proxy."+id].Binary
		if hash == "" || hash != hashes[node.Arch] {
			t.Fatal(id, hash)
		}
		f, err := b.Open(hash)
		if err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
}
