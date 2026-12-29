package kubernetes

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

func (c *cluster) action(op, n string) error {
	o, e := c.inspect(n)
	if e != nil {
		return e
	}
	if o.Machine != c.seen[n].Machine {
		return errors.New("machine changed after approval")
	}
	if c.st.UID != "" {
		if e = c.identity(); e != nil {
			return e
		}
	}
	if op != "prepare" && o.Owner != c.owner {
		return errors.New("not owned")
	}
	m := c.st.Members[n]
	switch op {
	case "prepare":
		return c.prepare(n, o)
	case "init":
		return c.initialize(o)
	case "join":
		return c.join(n, o)
	case "addons":
		if c.opts.Storage == "local" {
			if e = c.manifest("storage.yaml"); e != nil {
				return e
			}
		}
		for _, key := range c.opts.Addons {
			if e = c.manifest("addon-" + key + ".yaml"); e != nil {
				return e
			}
		}
		c.st.Configured = true
	case "drain", "uncordon":
		if e = c.checkMember(n); e != nil {
			return e
		}
		if op == "drain" {
			e = c.drain(n)
		} else {
			e = c.exec(c.first, kubectl+"uncordon "+n)
		}
		if e != nil {
			return e
		}
		m.Drained = op == "drain"
		c.st.Members[n] = m
	case "leave":
		if e = c.checkVolumes(n); e != nil {
			return e
		}
		if !m.Drained {
			return errors.New("drain first")
		}
		if e = c.checkMember(n); e != nil {
			return e
		}
		if e = c.drain(n); e != nil {
			return e
		}
		if e = c.exec(n, "kubeadm reset -f >"+base+"/reset.log 2>&1"); e != nil {
			return e
		}
		if e = c.exec(c.first, kubectl+"delete node "+n); e != nil {
			return e
		}
		m.Active = false
		m.UID = ""
		m.Drained = false
		c.st.Members[n] = m
	case "backup", "kubeconfig":
		return c.export(op)
	case "upgrade", "renew":
		return c.maintain(op, n)
	default:
		return errors.New("invalid operation")
	}
	return nil
}
func (c *cluster) drain(n string) error {
	return c.exec(c.first, kubectl+"drain "+n+" --ignore-daemonsets --timeout=120s")
}
func (c *cluster) checkMember(n string) error {
	uid, e := c.read(c.first, kubectl+"get node "+n+" -o jsonpath='{.metadata.uid}'")
	if e != nil || uid == "" || uid != c.st.Members[n].UID {
		return fmt.Errorf("%s: node UID mismatch", n)
	}
	return nil
}
func (c *cluster) etcd(n string) string {
	return kubectl + "-n kube-system exec etcd-" + n + " -- etcdctl --endpoints=https://127.0.0.1:2379 --cacert=/etc/kubernetes/pki/etcd/ca.crt --cert=/etc/kubernetes/pki/etcd/healthcheck-client.crt --key=/etc/kubernetes/pki/etcd/healthcheck-client.key "
}
func (c *cluster) quorum() error { return c.healthyPeers(len(c.opts.ControlPlanes)) }
func (c *cluster) healthyPeers(count int) error {
	data, e := c.read(c.first, c.etcd(c.first)+"endpoint health --cluster -w json")
	var peers []struct{ Health bool }
	if e != nil || json.Unmarshal([]byte(data), &peers) != nil || len(peers) != count {
		return errors.New("etcd membership or quorum check failed")
	}
	for _, p := range peers {
		if !p.Health {
			return errors.New("unhealthy etcd peer")
		}
	}
	return nil
}
func (c *cluster) verify() (any, error) {
	if e := c.identity(); e != nil {
		return nil, e
	}
	if !c.st.Configured {
		return nil, errors.New("finish install")
	}
	if e := wait(time.Minute, c.quorum); e != nil {
		return nil, e
	}
	for _, n := range c.order {
		m := c.st.Members[n]
		if !m.Active {
			continue
		}
		if e := c.nodeStatus(n); e != nil {
			return nil, e
		}
		if e := c.checkMember(n); e != nil {
			return nil, e
		}
		if e := c.exec(c.first, kubectl+"wait --for=condition=Ready node/"+n+" --timeout=12s"); e != nil {
			return nil, e
		}
		if c.control(n) {
			if e := c.exec(n, kubectl+"--server=https://"+c.ip(n)+":6443 get --raw=/readyz; openssl x509 -checkend 86400 -noout -in /etc/kubernetes/pki/apiserver.crt"); e != nil {
				return nil, e
			}
		}
	}
	checks := []string{"kube-system ds/kindnet", "kube-system ds/kube-proxy", "kube-system deployment/coredns"}
	if c.opts.Storage == "local" {
		checks = append(checks, "local-path-storage deployment/local-path-provisioner")
	}
	for _, check := range checks {
		if e := wait(2*time.Minute, func() error { return c.exec(c.first, kubectl+"rollout status -n "+check+" --timeout=12s") }); e != nil {
			return nil, fmt.Errorf("%s unavailable", check)
		}
	}
	return c.st, nil
}
func (c *cluster) export(op string) error {
	n := c.first
	src := "/etc/kubernetes/admin.conf"
	if op == "backup" {
		if e := c.quorum(); e != nil {
			return e
		}
		src = "/var/lib/etcd/ed-" + c.owner + ".db"
		if e := c.exec(n, "test ! -e "+src+"; "+c.etcd(n)+"snapshot save "+src); e != nil {
			return e
		}
		defer c.exec(n, "rm -f "+src)
	}
	f, e := os.OpenFile(c.req.Backup, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	h := sha256.New()
	e = c.run(n, "cat "+src, nil, io.MultiWriter(f, h))
	e = errors.Join(e, f.Sync(), f.Close())
	actual := fmt.Sprintf("%x", h.Sum(nil))
	expected, err := c.read(n, "sha256sum "+src)
	if e != nil || err != nil || !strings.HasPrefix(expected, actual+" ") {
		os.Remove(c.req.Backup)
		return errors.New("export integrity check failed")
	}
	if op == "backup" {
		if e := snapshotCheck(c.req.Backup); e != nil {
			os.Remove(c.req.Backup)
			return e
		}
		c.st.Snapshot = actual
		c.st.SnapshotPath = c.req.Backup
	}
	return nil
}

func (c *cluster) nodeStatus(n string) error {
	data, e := c.read(c.first, kubectl+"get node "+n+" -o json")
	if e != nil {
		return e
	}
	var node struct {
		Spec   struct{ Unschedulable bool }
		Status struct {
			Addresses []struct{ Type, Address string }
			NodeInfo  struct{ KubeletVersion string }
		}
	}
	m := c.st.Members[n]
	if json.Unmarshal([]byte(data), &node) != nil || node.Status.NodeInfo.KubeletVersion != "v"+m.Version || node.Spec.Unschedulable != m.Drained {
		return fmt.Errorf("%s: version or scheduling drift", n)
	}
	for _, a := range node.Status.Addresses {
		if a.Type == "InternalIP" && a.Address == c.ip(n) {
			return nil
		}
	}
	return fmt.Errorf("%s: InternalIP mismatch", n)
}

// A successful eviction does not make a node-local volume portable.
func (c *cluster) checkVolumes(n string) error {
	data, e := c.read(c.first, kubectl+"get pv -o jsonpath='{range .items[*]}{.spec.nodeAffinity.required.nodeSelectorTerms[*].matchExpressions[*].values[*]}{\" \"}{end}'")
	if e != nil {
		return e
	}
	for _, id := range strings.Fields(data) {
		if id == n {
			return fmt.Errorf("migrate node-bound PVs before removing %s", n)
		}
	}
	return nil
}

// etcdctl appends a SHA-256 of the snapshot body. Check it separately from
// the transfer checksum, so an incomplete source is rejected as well.
func snapshotCheck(path string) error {
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || st.Size() <= sha256.Size {
		return errors.New("short snapshot")
	}
	h := sha256.New()
	if _, e = io.CopyN(h, f, st.Size()-sha256.Size); e != nil {
		return e
	}
	trailer := make([]byte, sha256.Size)
	if _, e = io.ReadFull(f, trailer); e != nil || !bytes.Equal(h.Sum(nil), trailer) {
		return errors.New("invalid etcd snapshot checksum")
	}
	return nil
}
