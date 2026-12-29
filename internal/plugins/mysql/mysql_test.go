package mysql

import (
	"easydeploy/internal/config"
	"easydeploy/pkg/plugin"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T) *cluster {
	t.Helper()
	path := filepath.Join(t.TempDir(), "proof.sql")
	if e := os.WriteFile(path, []byte("sql"), 0600); e != nil {
		t.Fatal(e)
	}
	c := &cluster{item: config.Component{Mode: "mgr", Version: "8.4.8"}, names: []string{"one", "two", "three"}, nodes: map[string]config.Node{}, obs: map[string]observation{}, primary: "one", group: "uuid"}
	c.req = plugin.Request{Operation: "upgrade", Version: "8.4.9", Assets: map[string]string{"mysql-8.4.9-arm64.tgz": "hash"}}
	c.state = state{Formed: true, Members: map[string]binding{}, Backup: backup{Created: time.Now().Unix(), Path: path, GTID: "uuid:1", Version: "8.4.8", SHA: sum("sql")}}
	for i, n := range c.names {
		c.nodes[n] = config.Node{Arch: "arm64"}
		c.state.Members[n] = binding{UUID: n, ID: uint32(i + 1)}
		role := "secondary"
		if i == 0 {
			role = "primary"
		}
		c.obs[n] = observation{Role: role, ReadOnly: i != 0, Online: 3, Version: "8.4.8", Group: c.group, State: "ONLINE", GTID: "uuid:1"}
	}
	return c
}
func TestRollingUpgrade(t *testing.T) {
	c := fixture(t)
	if e := c.plan(); e != nil || !slices.Equal(c.actions, []string{"upgrade:two", "upgrade:three", "upgrade-writer:one"}) {
		t.Fatal(e, c.actions)
	}
	c.actions = nil
	for _, n := range c.names[1:] {
		o := c.obs[n]
		o.Version = "8.4.9"
		c.obs[n] = o
	}
	if e := c.plan(); e != nil || !slices.Equal(c.actions, []string{"upgrade-writer:one"}) {
		t.Fatal(e, c.actions)
	}
}
func TestRejectUnsafePlan(t *testing.T) {
	for _, test := range []string{"writer", "degraded", "wrong-group", "double-write", "missing", "corrupt", "expired", "stale", "wrong-version", "no-artifact", "remove-writer", "unplanned"} {
		t.Run(test, func(t *testing.T) {
			c := fixture(t)
			v := c.obs["two"]
			switch test {
			case "writer":
				c.primary = ""
			case "degraded":
				v.Online = 1
			case "wrong-group":
				v.Group = "other"
			case "double-write":
				v.ReadOnly = false
			case "missing":
				os.Remove(c.state.Backup.Path)
			case "corrupt":
				c.state.Backup.SHA = "other"
			case "expired":
				c.state.Backup.Created -= 90000
			case "stale":
				c.state.Backup.GTID = "old"
			case "wrong-version":
				c.req.Version = "9.0"
			case "no-artifact":
				c.req.Assets = nil
			case "remove-writer":
				c.req.Operation = "leave"
				c.req.Member = c.primary
			case "unplanned":
				if _, e := c.handle("Action", plugin.Request{Step: "initialize:one"}); e == nil {
					t.Fatal("unplanned")
				}
				return
			}
			c.obs["two"] = v
			if e := c.plan(); e == nil {
				t.Fatal(c.actions)
			}
		})
	}
}
func TestIdentityAndSecrets(t *testing.T) {
	dir := t.TempDir()
	for _, s := range []string{"admin", "user"} {
		if e := os.WriteFile(filepath.Join(dir, s), []byte(strings.Repeat(s, 8)), 0600); e != nil {
			t.Fatal(e)
		}
	}
	yaml := fmt.Sprintf(`apiVersion: easydeploy.io/v1alpha1
kind: Deployment
metadata: {name: qa}
spec:
 nodes:
   - {name: a, address: 192.0.2.1, arch: arm64}
   - {name: b, address: 192.0.2.2, arch: arm64}
 components:
   - name: data
     mode: replication
     type: mysql
     version: "8.4.8"
     nodes: [b, a]
     config:
       serverIDs: {a: 1, b: 2}
       passwordRef: file:%[1]s/admin
       appPasswordRef: file:%[1]s/user
`, dir)
	c := &cluster{}
	p := plugin.Request{EnvironmentID: "id", Deployment: []byte(yaml)}
	if e := c.validate(p); e != nil {
		t.Fatal(e)
	}
	if len(c.repl) != 32 || c.repl == c.monitor {
		t.Fatal("replication credential")
	}
	if c.budget("a") == nil {
		t.Fatal("unknown budget accepted")
	}
	cfg := c.config("a", "/tmp/test", true)
	if !strings.Contains(cfg, "skip-networking") || strings.Contains(cfg, "group-replication") || strings.Contains(cfg, c.admin) {
		t.Fatal("restore unsafe")
	}
	for _, bad := range []string{"b: 1", "b: 0"} {
		p.Deployment = []byte(strings.Replace(yaml, "b: 2", bad, 1))
		if e := c.validate(p); e == nil {
			t.Fatal("ID accepted")
		}
	}
	p.Deployment = []byte(yaml)
	c.state.Members["a"] = binding{ID: 9}
	if e := c.validate(p); e == nil {
		t.Fatal("binding replaced")
	}
}
