package kubernetes

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"easydeploy/internal/artifact"
	"easydeploy/internal/config"
	"easydeploy/pkg/plugin"
	"golang.org/x/crypto/ssh"
)

const initial = "1.34.0"

// Versions returns the installation and optional same-minor upgrade artifacts.
func Versions(v string) ([]string, error) {
	switch v {
	case initial:
		return []string{initial, patch}, nil
	case "1.37.4", "1.38.0":
		return []string{v}, nil
	default:
		return nil, fmt.Errorf("unsupported Kubernetes version %q", v)
	}
}

const patch = "1.34.3"

var operations = []string{"install", "join", "leave", "drain", "uncordon", "backup", "upgrade", "renew", "kubeconfig", "status", "verify", "validate"}
var label = regexp.MustCompile("^[a-z]([a-z0-9-]{0,40}[a-z0-9])?$")

type options struct {
	ControlPlanes, Standby, Addons          []string
	Endpoint, PodCIDR, ServiceCIDR, Storage string
	NodeIPs                                 map[string]string
}
type member struct {
	Machine, Version, UID string
	Active, Drained       bool
}
type state struct {
	Binding, UID, CA, Version, Snapshot, Upgrade, SnapshotPath string
	Configured                                                 bool
	Members                                                    map[string]member
}
type observation struct {
	Machine, Owner, CA, Arch string
	Admin, Kubelet           bool
}
type cluster struct {
	versions     []string
	req          plugin.Request
	opts         options
	nodes        map[string]config.Node
	order, steps []string
	conn         config.Connection
	clients      map[string]*ssh.Client
	seen         map[string]observation
	st           state
	first, owner string
}

func (c *cluster) control(n string) bool { return slices.Contains(c.opts.ControlPlanes, n) }
func (c *cluster) ip(n string) string {
	if x := c.opts.NodeIPs[n]; x != "" {
		return x
	}
	return c.nodes[n].Address
}
func ipv4(s string) bool {
	a, e := netip.ParseAddr(s)
	return e == nil && a.Is4() && a.IsGlobalUnicast()
}
func (c *cluster) validate(p plugin.Request) error {
	d, e := config.Parse(strings.NewReader(string(p.Deployment)))
	if e != nil {
		return e
	}
	if len(d.Components) != 1 || d.Connection.User != "root" {
		return errors.New("one Kubernetes instance with root SSH required")
	}
	x := d.Components[0]
	if x.Type != "kubernetes" || x.Method != "" && x.Method != "kubeadm" || len(x.DependsOn) != 0 || x.LimitNOFILE != 0 || x.LogRateBurst != 0 || !slices.Contains(operations, p.Operation) {
		return errors.New("unsupported Kubernetes operation, version or method")
	}
	c.versions, e = Versions(x.Version)
	if e != nil {
		return e
	}
	c.req = p
	c.conn = d.Connection
	c.clients = map[string]*ssh.Client{}
	c.nodes = map[string]config.Node{}
	c.seen = map[string]observation{}
	c.opts = options{PodCIDR: "10.244.0.0/16", ServiceCIDR: "10.96.0.0/16", Storage: "none"}
	raw, _ := json.Marshal(x.Config)
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if e = dec.Decode(&c.opts); e != nil {
		return e
	}
	o := &c.opts
	if o.Storage != "none" && o.Storage != "local" {
		return errors.New("storage must be none or local")
	}
	for _, a := range o.Addons {
		if !label.MatchString(a) || p.Assets["addon-"+a+".yaml"] == "" {
			return errors.New("missing signed addon")
		}
	}
	count := len(o.ControlPlanes)
	if !(x.Mode == "single" && count == 1 && len(x.Nodes) == 1 || x.Mode == "multi" && count == 1 && len(x.Nodes) > 1 || x.Mode == "ha" && count == 3) {
		return errors.New("expected single, multi or three-control-plane ha")
	}
	for _, n := range d.Nodes {
		if slices.Contains(x.Nodes, n.Name) {
			c.nodes[n.Name] = n
		}
	}
	if len(c.nodes) != len(x.Nodes) {
		return errors.New("invalid node set")
	}
	c.order = slices.Clone(o.ControlPlanes)
	for _, n := range x.Nodes {
		if !c.control(n) {
			c.order = append(c.order, n)
		}
	}
	if len(c.order) != len(x.Nodes) {
		return errors.New("duplicate or unknown control plane")
	}
	for _, n := range o.Standby {
		if c.control(n) || c.nodes[n].Name == "" {
			return errors.New("only workers may be standby")
		}
	}
	for n := range o.NodeIPs {
		if c.nodes[n].Name == "" {
			return errors.New("unknown nodeIP")
		}
	}
	pod, a := netip.ParsePrefix(o.PodCIDR)
	svc, b := netip.ParsePrefix(o.ServiceCIDR)
	if a != nil || b != nil || !pod.Addr().Is4() || !svc.Addr().Is4() || pod != pod.Masked() || svc != svc.Masked() || pod.Overlaps(svc) || pod.Bits() > 23 || pod.Bits() < 12 || svc.Bits() > 24 || svc.Bits() < 12 {
		return errors.New("invalid or overlapping IPv4 CIDRs")
	}
	ips := map[string]bool{}
	for _, name := range c.order {
		n := c.nodes[name]
		ip := c.ip(name)
		if !label.MatchString(name) || n.Transport != "ssh" || !ipv4(n.Address) || !ipv4(ip) || ips[ip] || pod.Contains(netip.MustParseAddr(ip)) || svc.Contains(netip.MustParseAddr(ip)) || n.Arch != "arm64" && n.Arch != "amd64" {
			return fmt.Errorf("invalid node, architecture or network for %s", name)
		}
		ips[ip] = true
	}
	c.first = c.order[0]
	if o.Endpoint == "" && count == 1 {
		o.Endpoint = c.ip(c.first) + ":6443"
	}
	host, port, err := net.SplitHostPort(o.Endpoint)
	v, pe := strconv.Atoi(port)
	if err != nil || pe != nil || v < 1 || v > 65535 || !ipv4(host) || pod.Contains(netip.MustParseAddr(host)) || svc.Contains(netip.MustParseAddr(host)) || count == 3 && ips[host] {
		return errors.New("supply a separate IPv4:port load balancer for HA")
	}
	binding, _ := json.Marshal([]any{p.EnvironmentID, d.Name, x.Name, o, c.nodes})
	if x.Version != initial {
		binding = append(binding, []byte(x.Version)...)
	}
	c.owner = artifact.Sum(binding)
	c.st = state{Binding: c.owner, Version: x.Version, Members: map[string]member{}}
	if len(p.State) > 0 {
		if json.Unmarshal(p.State, &c.st) != nil || c.st.Binding != c.owner || c.st.Members == nil {
			return errors.New("cluster binding changed")
		}
	}
	if !slices.Contains(c.versions, c.st.Version) {
		return errors.New("state version does not match the selected Kubernetes release")
	}
	if p.Assets != nil {
		for _, n := range c.order {
			arch := c.nodes[n].Arch
			keys := []string{"runtime-" + arch + ".tgz", "kindnet.yaml"}
			if o.Storage == "local" {
				keys = append(keys, "storage.yaml")
			}
			for _, version := range c.versions {
				for _, prefix := range []string{"kube-", "images-"} {
					keys = append(keys, prefix+version+"-"+arch+".tgz")
				}
			}
			for _, key := range keys {
				if p.Assets[key] == "" {
					return fmt.Errorf("%s: missing signed asset %s", n, key)
				}
			}
		}
	}
	if !slices.Contains([]string{"validate", "install", "status", "verify"}, p.Operation) && c.st.UID == "" {
		return errors.New("install cluster first")
	}
	if !c.st.Configured && !slices.Contains([]string{"validate", "install", "status", "verify"}, p.Operation) {
		return errors.New("finish cluster installation first")
	}
	if c.st.Upgrade != "" && !slices.Contains([]string{"upgrade", "status", "verify", "validate"}, p.Operation) {
		return errors.New("finish the pending upgrade first")
	}
	switch p.Operation {
	case "join", "leave", "drain", "uncordon":
		if c.nodes[p.Member].Name == "" || c.control(p.Member) {
			return errors.New("select a registered worker")
		}
	case "backup", "kubeconfig":
		if p.Backup == "" {
			return errors.New("supply new --backup output path")
		}
		if _, e := os.Lstat(p.Backup); !os.IsNotExist(e) {
			return errors.New("output already exists")
		}
	case "upgrade":
		if len(c.versions) != 2 || p.Version != c.versions[1] {
			return errors.New("only 1.34.0 to 1.34.3 is supported")
		}
	}
	return nil
}
func (c *cluster) plan() ([]string, error) {
	var steps []string
	add := func(op, n string) { steps = append(steps, op+"/"+n) }
	p := c.req
	n := p.Member
	m := c.st.Members[n]
	switch p.Operation {
	case "install":
		for _, id := range c.order {
			r, known := c.st.Members[id]
			if known && !r.Active || !known && slices.Contains(c.opts.Standby, id) {
				continue
			}
			if !known {
				add("prepare", id)
			}
			if r.UID == "" {
				if id == c.first {
					add("init", id)
				} else {
					add("join", id)
				}
			}
		}
		if len(steps) > 0 || !c.st.Configured {
			add("addons", c.first)
		}
	case "join":
		if !m.Active {
			add("prepare", n)
		}
		if m.UID == "" || !m.Active {
			add("join", n)
		}
	case "leave":
		if m.Active {
			if e := c.checkVolumes(n); e != nil {
				return nil, e
			}
			if !m.Drained {
				add("drain", n)
			}
			add("leave", n)
		}
	case "drain", "uncordon":
		if !m.Active || m.UID == "" {
			return nil, errors.New("worker not joined")
		}
		if m.Drained != (p.Operation == "drain") {
			add(p.Operation, n)
		}
	case "upgrade":
		if c.st.Version == patch {
			break
		}
		if c.st.Snapshot == "" || c.backupValid() != nil {
			return nil, errors.New("take an etcd backup first")
		}
		for _, id := range c.order {
			r := c.st.Members[id]
			if r.Active && r.Version != patch {
				add("upgrade", id)
			}
		}
	case "renew":
		if c.st.Snapshot == "" || c.backupValid() != nil {
			return nil, errors.New("take an etcd backup first")
		}
		for _, id := range c.opts.ControlPlanes {
			add("renew", id)
		}
	case "backup", "kubeconfig":
		add(p.Operation, c.first)
	}
	return steps, nil
}
func New() plugin.Handler {
	c := new(cluster)
	return func(method string, p plugin.Request) (plugin.Result, error) {
		r := plugin.Result{Name: "kubernetes"}
		var e error
		switch method {
		case "Describe":
			r.Actions = operations
		case "Validate":
			e = c.validate(p)
		case "Observe":
			e = c.observe()
			r.Report = c.seen
		case "Plan":
			c.steps, e = c.plan()
			r.Actions = c.steps
			r.Report = c.seen
		case "Action":
			if len(c.steps) == 0 || c.steps[0] != p.Step {
				return r, errors.New("unexpected step")
			}
			op, id, _ := strings.Cut(p.Step, "/")
			e = c.action(op, id)
			if e == nil {
				c.steps = c.steps[1:]
				r.State, _ = json.Marshal(c.st)
			}
		case "Verify":
			r.Report, e = c.verify()
			if e == nil {
				r.State, _ = json.Marshal(c.st)
			}
		default:
			e = errors.New("unknown method")
		}
		return r, e
	}
}
