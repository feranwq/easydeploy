package component

import (
	"easydeploy/internal/artifact"
	"easydeploy/internal/config"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixture(t *testing.T) (config.Deployment, map[string]config.Node, artifact.Bundle) {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join(dir, "input")
	if e := os.Mkdir(src, 0700); e != nil {
		t.Fatal(e)
	}
	write := func(file string, b []byte) {
		t.Helper()
		if e := os.WriteFile(file, b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	for _, component := range []string{"../../components/valkey", "../../tests/fixtures/echo"} {
		entries, e := os.ReadDir(component)
		if e != nil {
			t.Fatal(e)
		}
		for _, f := range entries {
			raw, e := os.ReadFile(filepath.Join(component, f.Name()))
			if e != nil {
				t.Fatal(e)
			}
			write(filepath.Join(src, f.Name()), raw)
		}
	}
	for _, arch := range []string{"amd64", "arm64"} {
		for _, base := range []string{"valkey-server-9.2.2-", "ed-proxy-"} {
			write(filepath.Join(src, base+arch), []byte(base+arch))
		}
	}
	write(dir+"/pw", []byte(strings.Repeat("x", 32)))
	if e := artifact.Keygen(dir + "/sign"); e != nil {
		t.Fatal(e)
	}
	if e := artifact.Build(src, dir+"/bundle", dir+"/sign"); e != nil {
		t.Fatal(e)
	}
	b, e := artifact.Verify(dir+"/bundle", dir+"/sign.pub", dir+"/cache")
	if e != nil {
		t.Fatal(e)
	}
	nodes := map[string]config.Node{"a": {Address: "192.0.2.1", Arch: "amd64"}, "b": {Address: "192.0.2.2", Arch: "arm64"}, "c": {Address: "192.0.2.3", Arch: "amd64"}}
	return config.Deployment{Name: "demo", Components: []config.Component{{Name: "cache", Type: "valkey", Mode: "sentinel", Nodes: []string{"a", "b", "c"}, Config: map[string]any{"passwordRef": "file:" + dir + "/pw", "proxyPort": float64(16000)}}}}, nodes, b
}
func TestSignedExpansion(t *testing.T) {
	d, n, b := fixture(t)
	x, e := Expand(d, n, b, false)
	if e != nil {
		t.Fatal(e)
	}
	if len(x.Specs) != 13 || x.Specs[1].Artifact != "valkey-server-9.2.2-arm64" || !strings.Contains(x.Definitions["cache.server.b"].Seed, "replicaof 192.0.2.1") || !strings.Contains(x.Definitions["cache.sentinel.a"].Seed, "cache 192.0.2.1 6379 2") {
		t.Fatal(x.Specs)
	}
	raw, _ := json.Marshal(x.Specs)
	if strings.Contains(string(raw), strings.Repeat("x", 24)) {
		t.Fatal("secret in plan")
	}
	x, e = Expand(d, n, b, true)
	if e != nil || len(x.Specs) != 9 || x.Specs[0].ID != "cache.proxy.a" {
		t.Fatal(x.Specs, e)
	}
	d.Components = []config.Component{{Name: "new", Type: "echo", Mode: "standalone", Nodes: []string{"a"}}}
	x, e = Expand(d, n, b, false)
	if e != nil || len(x.Specs) != 2 || x.Specs[1].Type != "health" {
		t.Fatal(e)
	}
}
func TestInvalidComponent(t *testing.T) {
	for _, tc := range []string{"topology", "conflict", "secret", "unknown", "version", "missing", "primary"} {
		t.Run(tc, func(t *testing.T) {
			d, n, b := fixture(t)
			c := &d.Components[0]
			switch tc {
			case "topology":
				c.Nodes = c.Nodes[:2]
			case "conflict":
				c.Config["port"] = float64(26379)
			case "secret":
				delete(c.Config, "passwordRef")
			case "unknown":
				c.Config["password"] = "unsafe"
			case "version":
				c.Version = "missing"
			case "missing":
				delete(b.Files, "valkey-server-9.2.2-arm64")
			case "primary":
				c.Config["primary"] = "z"
			}
			if _, e := Expand(d, n, b, false); e == nil {
				t.Fatal("invalid input accepted")
			}
		})
	}
}
