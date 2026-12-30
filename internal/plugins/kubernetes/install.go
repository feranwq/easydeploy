package kubernetes

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
)

const runtimeConfig = `
mkdir -p /etc/containerd /etc/cni/net.d
cat >/etc/containerd/config.toml <<'EOF'
version = 2
[plugins."io.containerd.grpc.v1.cri"]
  sandbox_image = "registry.k8s.io/pause:3.10.1"
  tolerate_missing_hugepages_controller = true
[plugins."io.containerd.grpc.v1.cri".containerd.runtimes.runc]
  runtime_type = "io.containerd.runc.v2"
[plugins."io.containerd.grpc.v1.cri".containerd.runtimes.runc.options]
  SystemdCgroup = true
EOF
cat >/etc/systemd/system/containerd.service <<'EOF'
[Unit]
After=network.target local-fs.target
[Service]
Type=notify
ExecStart=/usr/local/bin/containerd
Delegate=yes
KillMode=process
Restart=always
TasksMax=infinity
LimitNOFILE=1048576
[Install]
WantedBy=multi-user.target
EOF
cat >/etc/systemd/system/kubelet.service <<'EOF'
[Unit]
After=network-online.target containerd.service
Wants=network-online.target containerd.service
[Service]
EnvironmentFile=-/var/lib/kubelet/kubeadm-flags.env
ExecStart=/usr/bin/kubelet --bootstrap-kubeconfig=/etc/kubernetes/bootstrap-kubelet.conf --kubeconfig=/etc/kubernetes/kubelet.conf --config=/var/lib/kubelet/config.yaml $KUBELET_KUBEADM_ARGS
Restart=always
RestartSec=5
[Install]
WantedBy=multi-user.target
EOF
systemctl daemon-reload
systemctl enable kubelet containerd
systemctl start containerd
ctr version
`

func (c *cluster) stage(n, v string) error {
	suffix := v + "-" + c.nodes[n].Arch + ".tgz"
	for _, k := range []string{"kube-", "images-"} {
		if k == "kube-" && v == c.versions[0] && v != initial {
			continue
		}
		if e := c.upload(n, k+suffix); e != nil {
			return e
		}
	}
	return c.exec(n, "cd "+base+"; mkdir -p "+v+"; tar xzf kube-"+suffix+" -C "+v+"; gzip -dc images-"+suffix+" | ctr -n k8s.io images import --no-unpack -; test $("+v+"/usr/bin/kubeadm version -o short) = v"+v+"; "+v+"/usr/bin/kubeadm config images list --kubernetes-version v"+v+" > required; ctr -n k8s.io images ls -q > imported; while read -r image;do grep -Fxq \"$image\" imported;done <required")
}
func (c *cluster) prepare(n string, o observation) error {
	if o.Owner == "-" {
		if e := c.exec(n, "mkdir -m 700 "+base+"; echo "+c.owner+" >"+base+"/owner"); e != nil {
			return e
		}
	}
	runtime := "runtime-" + o.Arch + ".tgz"
	if e := c.upload(n, runtime); e != nil {
		return e
	}
	config := runtimeConfig
	if c.versions[0] != initial {
		key := "kube-" + c.versions[0] + "-" + o.Arch + ".tgz"
		if e := c.upload(n, key); e != nil {
			return e
		}
		dir := base + "/" + c.versions[0]
		if e := c.exec(n, "mkdir -p "+dir+"; tar xzf "+base+"/"+key+" -C "+dir); e != nil {
			return e
		}
		bin := dir + "/usr/bin/"
		version := "v" + c.versions[0]
		if e := c.exec(n, "test $("+bin+"kubeadm version -o short) = "+version+"; test \"$("+bin+"kubelet --version)\" = 'Kubernetes "+version+"';test $("+bin+"kubectl version --client -o json | awk -F'\"' '/gitVersion/{print $4;exit}') = "+version); e != nil {
			return fmt.Errorf("check signed Kubernetes binaries: %w", e)
		}
		pause, e := c.read(n, bin+"kubeadm config images list --kubernetes-version "+version+" | grep '^registry.k8s.io/pause:'")
		if e != nil || !regexp.MustCompile(`^registry\.k8s\.io/pause:[0-9.]+$`).MatchString(pause) {
			return errors.New("unexpected kubeadm pause image")
		}
		config = strings.Replace(config, "registry.k8s.io/pause:3.10.1", pause, 1)
	}
	if e := c.exec(n, "tar xzf "+base+"/"+runtime+" -C /\n"+config); e != nil {
		return fmt.Errorf("containerd: %w", e)
	}
	if e := c.stage(n, c.versions[0]); e != nil {
		return fmt.Errorf("base image import: %w", e)
	}
	if c.st.Version != c.versions[0] {
		if e := c.stage(n, c.st.Version); e != nil {
			return e
		}
	}
	if e := c.exec(n, "install -m755 "+base+"/"+c.st.Version+"/usr/bin/kube* /usr/bin/"); e != nil {
		return e
	}
	c.st.Members[n] = member{Machine: o.Machine, Active: true, Version: c.st.Version}
	return nil
}
func (c *cluster) registration(n string) string {
	return fmt.Sprintf(`nodeRegistration:
  name: %s
  criSocket: unix:///run/containerd/containerd.sock
  imagePullPolicy: IfNotPresent
  kubeletExtraArgs:
    - name: node-ip
      value: "%s"
`, n, c.ip(n))
}
func (c *cluster) initConfig() string {
	return fmt.Sprintf(`apiVersion: kubeadm.k8s.io/v1beta4
kind: InitConfiguration
localAPIEndpoint:
  advertiseAddress: %s
%s---
apiVersion: kubeadm.k8s.io/v1beta4
kind: ClusterConfiguration
kubernetesVersion: v%s
controlPlaneEndpoint: "%s"
networking:
  podSubnet: %s
  serviceSubnet: %s
---
apiVersion: kubelet.config.k8s.io/v1beta1
kind: KubeletConfiguration
cgroupDriver: systemd
failSwapOn: false
rotateCertificates: true
---
apiVersion: kubeproxy.config.k8s.io/v1alpha1
kind: KubeProxyConfiguration
conntrack:
  maxPerCore: 0
  tcpCloseWaitTimeout: 0s
  tcpEstablishedTimeout: 0s
`, c.ip(c.first), c.registration(c.first), c.versions[0], c.opts.Endpoint, c.opts.PodCIDR, c.opts.ServiceCIDR)
}
func (c *cluster) initialize(o observation) error {
	n := c.first
	if !o.Admin {
		if o.CA != "-" || o.Kubelet {
			return errors.New("partial control plane, manual inspection required")
		}
		if e := c.write(n, `cd /opt/easydeploy-k8s; test ! -e init.started; touch init.started; cat >init.yaml
token=$(kubeadm token generate)
echo "${token%%.*}" > token.id
trap 'rm -f /run/ed-kube-init.yaml' EXIT
sed "/^kind: InitConfiguration/a bootstrapTokens:\n  - token: $token\n    ttl: 10m0s" init.yaml >/run/ed-kube-init.yaml
kubeadm init --config /run/ed-kube-init.yaml --skip-token-print >init.log 2>&1`, c.initConfig()); e != nil {
			return fmt.Errorf("check private init.log: %w", e)
		}
	}
	uid, e := c.read(n, kubectl+"get ns kube-system -o jsonpath='{.metadata.uid}'")
	if e != nil || uid == "" {
		return errors.New("could not confirm initialized cluster")
	}
	o, e = c.inspect(n)
	if e != nil || o.CA == "-" {
		return errors.New("missing initialized CA")
	}
	c.st.UID = uid
	c.st.CA = o.CA
	// Revoke only our bootstrap token, including on a controller retry.
	if e = c.exec(n, `cd /opt/easydeploy-k8s
 if [ -e token.id ];then
 id=$(cat token.id)
 kubeadm token list >tokens.tmp
 if grep -q "^$id[.]" tokens.tmp;then kubeadm token delete "$id";fi
 rm -f tokens.tmp token.id
 fi`); e != nil {
		return e
	}
	if e = c.configureDNS(); e != nil {
		return e
	}
	if e = c.manifest("kindnet.yaml"); e != nil {
		return e
	}
	if len(c.order) == 1 {
		if e = c.exec(n, "if "+kubectl+"get node "+n+" -o jsonpath='{.spec.taints}'|grep -q control-plane;then "+kubectl+"taint nodes "+n+" node-role.kubernetes.io/control-plane-;fi"); e != nil {
			return e
		}
	}
	return c.record(n)
}
func (c *cluster) manifest(key string) error {
	data, e := os.ReadFile(c.req.Assets[key])
	if e != nil {
		return e
	}
	return c.write(c.first, kubectl+"apply -f -", strings.ReplaceAll(string(data), "{{ .PodSubnet }}", c.opts.PodCIDR))
}
func (c *cluster) join(n string, o observation) (err error) {
	if o.Kubelet {
		return c.record(n)
	}
	if o.Admin || o.CA != "-" && c.control(n) {
		return errors.New("partial control-plane join; inspect before retry")
	}
	first := c.first
	token, e := c.read(first, "kubeadm token create --ttl 10m")
	if e != nil || !regexp.MustCompile("^[a-z0-9]{6}[.][a-z0-9]{16}$").MatchString(token) {
		return errors.New("token creation failed")
	}
	defer func() { err = errors.Join(err, c.exec(first, "kubeadm token delete "+token[:6])) }()
	hash, e := c.read(first, "openssl x509 -in /etc/kubernetes/pki/ca.crt -pubkey -noout|openssl pkey -pubin -outform DER|sha256sum|cut -d' ' -f1")
	if e != nil || len(hash) != 64 {
		return errors.New("CA key digest failed")
	}
	cfg := fmt.Sprintf(`apiVersion: kubeadm.k8s.io/v1beta4
kind: JoinConfiguration
%sdiscovery:
  bootstrapToken:
    apiServerEndpoint: "%s"
    token: "%s"
    caCertHashes: ["sha256:%s"]
`, c.registration(n), c.opts.Endpoint, token, hash)
	if c.control(n) {
		key, e := c.read(first, "kubeadm init phase upload-certs --upload-certs --config "+base+"/init.yaml |tail -1")
		if e != nil || !regexp.MustCompile("^[0-9a-f]{64}$").MatchString(key) {
			return errors.New("certificate upload failed")
		}
		defer func() {
			// upload-certs creates a separate TTL-only owner Secret.
			name, readErr := c.read(first, kubectl+"-n kube-system get secret kubeadm-certs -o jsonpath='{.metadata.ownerReferences[0].name}'")
			err = errors.Join(err, readErr, c.exec(first, kubectl+"-n kube-system delete secret kubeadm-certs --ignore-not-found"))
			if regexp.MustCompile("^bootstrap-token-[a-z0-9]{6}$").MatchString(name) {
				err = errors.Join(err, c.exec(first, kubectl+"-n kube-system delete secret "+name+" --ignore-not-found"))
			}
		}()
		cfg += "controlPlane:\n  localAPIEndpoint:\n    advertiseAddress: " + c.ip(n) + "\n  certificateKey: " + key + "\n"
	}
	if e = c.write(n, `cd /opt/easydeploy-k8s; trap 'rm -f /run/ed-kube-join.yaml' EXIT; cat >/run/ed-kube-join.yaml
kubeadm join --config /run/ed-kube-join.yaml >join.log 2>&1`, cfg); e != nil {
		return fmt.Errorf("check private join.log: %w", e)
	}
	return c.record(n)
}
func (c *cluster) record(n string) error {
	if e := wait(3*time.Minute, func() error { return c.exec(c.first, kubectl+"wait --for=condition=Ready node/"+n+" --timeout=10s") }); e != nil {
		return fmt.Errorf("%s not Ready: %w", n, e)
	}
	o, e := c.inspect(n)
	if e != nil || o.CA != c.st.CA || !o.Kubelet {
		return fmt.Errorf("unconfirmed member %s", n)
	}
	uid, e := c.read(c.first, kubectl+"get node "+n+" -o jsonpath='{.metadata.uid}'")
	if e != nil || uid == "" {
		return errors.New("node UID missing")
	}
	m := c.st.Members[n]
	m.UID = uid
	c.st.Members[n] = m
	if c.control(n) {
		count := 0
		for _, id := range c.opts.ControlPlanes {
			if c.st.Members[id].UID != "" {
				count++
			}
		}
		return wait(90*time.Second, func() error {
			if e := c.exec(n, kubectl+"--server=https://"+c.ip(n)+":6443 get --raw=/readyz"); e != nil {
				return e
			}
			return c.healthyPeers(count)
		})
	}
	return nil
}

// An isolated cluster has no upstream resolver. Never forward to a host stub
// that would resolve to CoreDNS itself in the pod network namespace.
func (c *cluster) configureDNS() error {
	core, e := c.read(c.first, kubectl+"-n kube-system get cm coredns -o jsonpath='{.data.Corefile}'")
	if e != nil {
		return e
	}
	if !strings.Contains(core, "forward . /etc/resolv.conf") {
		return nil
	}
	core, e = offlineCorefile(core)
	if e != nil {
		return e
	}
	patch, _ := json.Marshal(map[string]any{"data": map[string]string{"Corefile": core + "\n"}})
	return c.write(c.first, kubectl+"-n kube-system patch configmap coredns --type=merge --patch-file=/dev/stdin", string(patch))
}

// A search domain inherited from the host may be tried before the absolute
// service name. SERVFAIL stops some resolvers; NXDOMAIN allows the next try.
// Keep kubernetes authoritative for cluster and reverse records.
func offlineCorefile(core string) (string, error) {
	core = regexp.MustCompile("(?s)forward [.] /etc/resolv[.]conf [{][^}]*[}]").ReplaceAllString(core, "")
	if strings.Contains(core, "/etc/resolv.conf") || !strings.HasPrefix(strings.TrimSpace(core), ".:53 {") || !strings.Contains(core, "kubernetes cluster.local ") {
		return "", errors.New("unexpected CoreDNS template")
	}
	core = strings.Replace(core, ".:53 {", "cluster.local:53 in-addr.arpa:53 ip6.arpa:53 {", 1)
	return core + `
.:53 {
    errors
    template ANY ANY {
        rcode NXDOMAIN
    }
}
`, nil
}
