package kubernetes

import (
	"bytes"
	"context"
	"easydeploy/internal/transport"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const base = "/opt/easydeploy-k8s"
const kubectl = "kubectl --kubeconfig=/etc/kubernetes/admin.conf --request-timeout=15s "
const prefix = "set -eu; export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin; umask 077; "

func (c *cluster) run(n, cmd string, stdin io.Reader, stdout io.Writer) error {
	if c.clients[n] == nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
		defer cancel()
		client, e := (transport.SSH{}).Dial(ctx, c.conn, c.nodes[n])
		if e != nil {
			return fmt.Errorf("%s: %w", n, e)
		}
		c.clients[n] = client
	}
	s, e := c.clients[n].NewSession()
	if e != nil {
		return e
	}
	defer s.Close()
	s.Stdin = stdin
	s.Stdout = stdout
	if e = s.Run(prefix + cmd); e != nil {
		return fmt.Errorf("%s command failed: %w", n, e)
	}
	return nil
}
func (c *cluster) read(n, cmd string) (string, error) {
	var out bytes.Buffer
	e := c.run(n, cmd, nil, &out)
	return strings.TrimSpace(out.String()), e
}
func (c *cluster) exec(n, cmd string) error { return c.run(n, cmd, nil, io.Discard) }
func (c *cluster) write(n, cmd, data string) error {
	return c.run(n, cmd, strings.NewReader(data), io.Discard)
}
func (c *cluster) upload(n, key string) error {
	path := c.req.Assets[key]
	f, e := os.Open(path)
	if e != nil {
		return fmt.Errorf("missing signed asset %s", key)
	}
	defer f.Close()
	hash := filepath.Base(path)
	if len(hash) != 64 {
		return errors.New("invalid cache path")
	}
	dst := base + "/" + key
	return c.run(n, "cat >"+dst+".part; echo '"+hash+"  "+dst+".part' | sha256sum -c -; mv "+dst+".part "+dst, f, io.Discard)
}
func (c *cluster) inspect(n string) (observation, error) {
	var o observation
	out, e := c.read(n, `test "$(id -u)" = 0
test -d /run/systemd/system
test -f /sys/fs/cgroup/cgroup.controllers
test "$(cat /proc/sys/net/ipv4/ip_forward)" = 1
ip -4 -o addr | awk '{print $4}' |cut -d/ -f1|grep -Fxq `+c.ip(n)+`
cat /etc/machine-id; uname -m
if [ -f /opt/easydeploy-k8s/owner ];then cat /opt/easydeploy-k8s/owner;else echo -;fi
if [ -f /etc/kubernetes/pki/ca.crt ];then sha256sum /etc/kubernetes/pki/ca.crt|cut -d' ' -f1;else echo -;fi
if [ -f /etc/kubernetes/admin.conf ];then echo yes;else echo no;fi
if [ -f /etc/kubernetes/kubelet.conf ];then echo yes;else echo no;fi`)
	fields := strings.Fields(out)
	if e != nil || len(fields) != 6 || len(fields[0]) != 32 {
		return o, fmt.Errorf("%s: check SSH, machine-id, systemd, cgroup v2, IPv4 forwarding and nodeIP (%v)", n, e)
	}
	o = observation{fields[0], fields[2], fields[3], map[string]string{"aarch64": "arm64", "x86_64": "amd64"}[fields[1]], fields[4] == "yes", fields[5] == "yes"}
	m := c.st.Members[n]
	if o.Arch != c.nodes[n].Arch || m.Machine != "" && m.Machine != o.Machine || o.Owner != "-" && o.Owner != c.owner || m.Active && o.Owner != c.owner || o.CA != "-" && c.st.CA != "" && o.CA != c.st.CA {
		return o, fmt.Errorf("%s: node identity, CA or ownership mismatch", n)
	}
	if m.UID != "" && (!o.Kubelet || o.CA != c.st.CA || c.control(n) != o.Admin) {
		return o, errors.New("bound node no longer has expected role or CA")
	}
	if o.Owner == "-" {
		if e = c.exec(n, `test ! -e /etc/containerd/config.toml;test ! -e /opt/easydeploy-k8s
for d in /etc/kubernetes /var/lib/etcd /var/lib/kubelet /var/lib/containerd /etc/cni/net.d /opt/cni/bin;do
 test -z "$(find "$d" -mindepth 1 ! -type d -print -quit 2>/dev/null)"
done
for f in /etc/systemd/system/containerd.service /etc/systemd/system/kubelet.service;do test ! -e "$f";done
for tool in kubeadm kubelet kubectl containerd runc ctr crictl;do ! command -v "$tool" >/dev/null || exit 1;done
test ! -S /run/containerd/containerd.sock`); e != nil {
			return o, fmt.Errorf("%s: refusing unmanaged Kubernetes, containerd or CNI files", n)
		}
	}
	return o, nil
}
func (c *cluster) observe() error {
	machines := map[string]bool{}
	for _, n := range c.order {
		o, e := c.inspect(n)
		if e != nil {
			return e
		}
		if machines[o.Machine] {
			return errors.New("duplicate machine identity")
		}
		machines[o.Machine] = true
		c.seen[n] = o
		for _, key := range []string{"kube-" + patch + "-" + o.Arch + ".tgz", "images-" + patch + "-" + o.Arch + ".tgz", "runtime-" + o.Arch + ".tgz", "kube-" + initial + "-" + o.Arch + ".tgz", "images-" + initial + "-" + o.Arch + ".tgz", "kindnet.yaml", "storage.yaml"} {
			if c.req.Assets[key] == "" {
				return fmt.Errorf("missing %s", key)
			}
		}
	}
	if c.st.UID != "" {
		return c.identity()
	}
	return nil
}
func (c *cluster) identity() error {
	uid, e := c.read(c.first, kubectl+"get ns kube-system -o jsonpath='{.metadata.uid}'")
	if e != nil || uid == "" || uid != c.st.UID {
		return errors.New("API unavailable or cluster UID mismatch")
	}
	return nil
}
func wait(d time.Duration, f func() error) error {
	end := time.Now().Add(d)
	for {
		e := f()
		if e == nil || time.Now().After(end) {
			return e
		}
		time.Sleep(2 * time.Second)
	}
}
