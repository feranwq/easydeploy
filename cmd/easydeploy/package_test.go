package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestPackageSelection(t *testing.T) {
	got, e := componentIDs([]string{"valkey,mysql", "k8s", "helm"})
	if e != nil || !slices.Equal(got, []string{"valkey-9.2.2", "mysql-8.4", "kubernetes", "helm"}) {
		t.Fatal(got, e)
	}
	for _, v := range []string{"", "mysql,mysql-8.4", "unknown", "../helm", "k8s,kubernetes"} {
		if _, e = componentIDs([]string{v}); e == nil {
			t.Fatal(v)
		}
	}
	p, e := platforms(nil, "linux-arm64")
	if e != nil || !slices.Equal(p, []string{"linux-arm64"}) {
		t.Fatal(p, e)
	}
	if _, e = platforms([]string{"all", "linux-arm64"}, "linux-arm64"); e == nil {
		t.Fatal("mixed all")
	}
}
func TestPackageKey(t *testing.T) {
	key := filepath.Join(t.TempDir(), "key")
	pub, e := signingKey(key)
	if e != nil {
		t.Fatal(e)
	}
	again, e := signingKey(key)
	if e != nil || !slices.Equal(pub, again) {
		t.Fatal(e)
	}
	if e = os.WriteFile(key+".pub", []byte("wrong"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = signingKey(key); e == nil {
		t.Fatal("accepted wrong public key")
	}
	if e = os.Remove(key); e != nil {
		t.Fatal(e)
	}
	if _, e = signingKey(key); e == nil {
		t.Fatal("regenerated missing private key")
	}
}
