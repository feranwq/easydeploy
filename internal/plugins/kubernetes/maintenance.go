package kubernetes

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

func (c *cluster) backupValid() error {
	f, e := os.Open(c.st.SnapshotPath)
	if e != nil {
		return errors.New("missing snapshot; run backup")
	}
	defer f.Close()
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil || fmt.Sprintf("%x", h.Sum(nil)) != c.st.Snapshot {
		return errors.New("snapshot digest mismatch")
	}
	return nil
}

// Each approved maintenance step touches one member only. Do not proceed
// to another control plane until all etcd endpoints answer again.
func (c *cluster) maintain(op, n string) error {
	if e := c.backupValid(); e != nil {
		return e
	}
	if e := c.checkMember(n); e != nil {
		return e
	}
	if e := c.quorum(); e != nil {
		return e
	}
	if e := c.exec(c.first, kubectl+"wait --for=condition=Ready node --all --timeout=12s"); e != nil {
		return e
	}
	if op == "renew" {
		if e := c.exec(n, "kubeadm certs renew all >"+base+"/renew.log 2>&1"); e != nil {
			return e
		}
		for _, part := range []string{"etcd", "kube-apiserver", "kube-controller-manager", "kube-scheduler"} {
			cmd := "crictl --runtime-endpoint unix:///run/containerd/containerd.sock "
			if e := c.exec(n, "old=$("+cmd+"ps --name '^"+part+"$' -q);test -n \"$old\";"+cmd+"stop \"$old\""); e != nil {
				return e
			}
			if e := wait(2*time.Minute, func() error {
				return c.exec(n, "test -n \"$("+cmd+"ps --name '^"+part+"$' -q)\"; "+kubectl+"--server=https://"+c.ip(n)+":6443 get --raw=/readyz")
			}); e != nil {
				return e
			}
		}
		return wait(2*time.Minute, c.quorum)
	}
	if e := c.stage(n, patch); e != nil {
		return fmt.Errorf("upgrade staging: %w", e)
	}
	sub := "node"
	if n == c.first {
		sub = "apply v" + patch + " --yes"
	}
	bin := base + "/" + patch + "/usr/bin/"
	if e := c.exec(n, "install -m755 "+bin+"kubeadm /usr/bin/; kubeadm upgrade "+sub+" >"+base+"/upgrade.log 2>&1"); e != nil {
		return fmt.Errorf("check private upgrade.log: %w", e)
	}
	m := c.st.Members[n]
	if !m.Drained {
		if e := c.drain(n); e != nil {
			return fmt.Errorf("drain (check unmanaged pods, PDB or emptyDir): %w", e)
		}
	}
	if e := c.exec(n, "install -m755 "+bin+"kubectl "+bin+"kubelet /usr/bin/; systemctl restart kubelet"); e != nil {
		return e
	}
	if e := wait(3*time.Minute, func() error {
		out, e := c.read(c.first, kubectl+"get node "+n+" -o jsonpath='{.status.nodeInfo.kubeletVersion}'")
		if e != nil || out != "v"+patch {
			return errors.New("kubelet version not converged")
		}
		if c.control(n) {
			out, e = c.read(n, kubectl+"--server=https://"+c.ip(n)+":6443 get --raw=/version")
			if e != nil || !strings.Contains(out, "v"+patch) {
				return errors.New("apiserver version not converged")
			}
		}
		return c.quorum()
	}); e != nil {
		return e
	}
	if !m.Drained {
		if e := c.exec(c.first, kubectl+"uncordon "+n); e != nil {
			return e
		}
	}
	m.Version = patch
	c.st.Members[n] = m
	c.st.Upgrade = patch
	for _, r := range c.st.Members {
		if r.Active && r.Version != patch {
			return nil
		}
	}
	c.st.Version = patch
	c.st.Upgrade = ""
	return nil
}
