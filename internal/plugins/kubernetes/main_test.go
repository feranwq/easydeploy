package kubernetes

import (
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"easydeploy/internal/artifact"
	"easydeploy/pkg/plugin"
)

func request(t *testing.T, mode string) plugin.Request {
	t.Helper()
	y, e := os.ReadFile("../../../examples/kubernetes-" + mode + ".yaml")
	if e != nil {
		t.Fatal(e)
	}
	return plugin.Request{Deployment: y, EnvironmentID: "test", Operation: "install"}
}
func TestTopologies(t *testing.T) {
	for _, mode := range []string{"single", "multi", "ha"} {
		t.Run(mode, func(t *testing.T) {
			c := new(cluster)
			p := request(t, mode)
			if e := c.validate(p); e != nil {
				t.Fatal(e)
			}
			steps, e := c.plan()
			if e != nil || len(steps) != 2*len(c.order)+1 || steps[1] != "init/k1" {
				t.Fatal(steps, e)
			}
			for _, n := range c.order {
				c.st.Members[n] = member{Active: true, UID: n}
			}
			c.st.UID = "cluster"
			c.st.Configured = true
			if steps, e = c.plan(); e != nil || len(steps) > 0 {
				t.Fatal(steps, e)
			}
			if mode == "ha" {
				c.st.Members["k2"] = member{Active: true}
				if steps, _ = c.plan(); !slices.Equal(steps, []string{"join/k2", "addons/k1"}) {
					t.Fatal(steps)
				}
			}
			p.State, _ = json.Marshal(c.st)
			p.EnvironmentID = "new"
			if new(cluster).validate(p) == nil {
				t.Fatal("adopted another environment")
			}
		})
	}
}
func TestReject(t *testing.T) {
	for _, bad := range [][2]string{
		{"192.0.2.10:6443", "192.0.2.11:6443"}, {"192.0.2.10:6443", "192.0.2.10:70000"}, {"192.0.2.10:6443", "abc;touch /tmp/path"}, {"10.96.0.0", "10.244.0.0"}, {"10.244.0.0", "192.0.0.0"}, {"[k1, k2, k3]", "[k1, k2, k2]"}, {"storage: local", "storage: nfs"}, {"storage: local", "nodeIPs: {k4: 192.0.2.11}"}, {"storage: local", "standby: [k1]"}, {"storage: local", "addons: [../../evil]"}, {"storage: local", "unexpected: true"}, {"1.34.0", "1.35.0"},
	} {
		p := request(t, "ha")
		p.Deployment = []byte(strings.Replace(string(p.Deployment), bad[0], bad[1], 1))
		if new(cluster).validate(p) == nil {
			t.Errorf("accepted %v", bad)
		}
	}
}
func TestStandbyAndUpgrade(t *testing.T) {
	p := request(t, "ha")
	p.Deployment = append(p.Deployment, []byte("        standby: [k4]\n        nodeIPs: {k1: 172.29.66.17}\n")...)
	c := new(cluster)
	if e := c.validate(p); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(c.initConfig(), "advertiseAddress: 172.29.66.17") {
		t.Fatal("wrong NIC")
	}
	steps, _ := c.plan()
	if slices.Contains(steps, "join/k4") {
		t.Fatal(steps)
	}
	c.st.Configured = true
	c.st.UID = "uid"
	for _, n := range c.order[:3] {
		c.st.Members[n] = member{Active: true, Version: initial, UID: n}
	}
	c.req.Member = "k4"
	c.req.Operation = "join"
	steps, _ = c.plan()
	if !slices.Equal(steps, []string{"prepare/k4", "join/k4"}) {
		t.Fatal(steps)
	}
	c.req.Operation = "upgrade"
	if _, e := c.plan(); e == nil {
		t.Fatal("upgrade without backup")
	}
	path := filepath.Join(t.TempDir(), "etcd.db")
	b := []byte("snapshot")
	h := sha256.Sum256(b)
	b = append(b, h[:]...)
	if e := os.WriteFile(path, b, 0600); e != nil {
		t.Fatal(e)
	}
	if e := snapshotCheck(path); e != nil {
		t.Fatal(e)
	}
	c.st.SnapshotPath = path
	c.st.Snapshot = artifact.Sum(b)
	c.st.Members["k1"] = member{Active: true, Version: patch, UID: "k1"}
	if steps, e := c.plan(); e != nil || !slices.Equal(steps, []string{"upgrade/k2", "upgrade/k3"}) {
		t.Fatal(steps, e)
	}
	b[1] ^= 1
	if e := os.WriteFile(path, b, 0600); e != nil {
		t.Fatal(e)
	}
	if snapshotCheck(path) == nil || c.backupValid() == nil {
		t.Fatal("accepted corrupt snapshot")
	}
}

func TestVersionMatrix(t *testing.T) {
	for _, v := range []string{"1.37.4", "1.38.0"} {
		for _, arch := range []string{"amd64", "arm64"} {
			for _, mode := range []string{"single", "multi", "ha"} {
				t.Run(v+"/"+arch+"/"+mode, func(t *testing.T) {
					p := request(t, mode)
					p.Deployment = []byte(strings.NewReplacer(initial, v, "arm64", arch).Replace(string(p.Deployment)))
					p.Assets = map[string]string{
						"kube-" + v + "-" + arch + ".tgz":   "kube",
						"runtime-" + arch + ".tgz":          "runtime",
						"images-" + v + "-" + arch + ".tgz": "images",
						"kindnet.yaml":                      "cni", "storage.yaml": "storage",
					}
					c := new(cluster)
					if err := c.validate(p); err != nil {
						t.Fatal(err)
					}
					if !strings.Contains(c.initConfig(), "kubernetesVersion: v"+v+"\n") || c.st.Version != v {
						t.Fatal(c.initConfig())
					}
					c.st.UID = "bound"
					c.st.Configured = true
					p.State, _ = json.Marshal(c.st)
					p.Operation = "upgrade"
					p.Version = patch
					if new(cluster).validate(p) == nil {
						t.Fatal("accepted downgrade")
					}
					p.Operation = "install"
					other := p
					other.Deployment = []byte(strings.Replace(string(p.Deployment), v, initial, 1))
					other.Assets = nil
					if new(cluster).validate(other) == nil {
						t.Fatal("adopted incompatible state")
					}
					for _, key := range []string{"kube-" + v + "-" + arch + ".tgz", "images-" + v + "-" + arch + ".tgz", "runtime-" + arch + ".tgz", "kindnet.yaml"} {
						value := p.Assets[key]
						delete(p.Assets, key)
						if err := new(cluster).validate(p); err == nil || !strings.Contains(err.Error(), key) {
							t.Fatal(key, err)
						}
						p.Assets[key] = value
					}
				})
			}
		}
	}
}

func TestOfflineCorefile(t *testing.T) {
	core, err := offlineCorefile(`.:53 {
 kubernetes cluster.local in-addr.arpa ip6.arpa {
   fallthrough in-addr.arpa ip6.arpa
 }
 forward . /etc/resolv.conf {
    max_concurrent 1000
 }
 cache 30
}`)
	if err != nil || strings.Contains(core, "forward") || !strings.Contains(core, "rcode NXDOMAIN") || !strings.HasPrefix(core, "cluster.local:53 in-addr.arpa:53 ip6.arpa:53 {") {
		t.Fatal(core, err)
	}
	if _, err := offlineCorefile("unexpected"); err == nil {
		t.Fatal("modified unknown zone")
	}
}
