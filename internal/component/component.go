// Package component expands signed, data-only service descriptors into P2 resources.
package component

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"regexp"
	"slices"
	"strings"
	"text/template"

	"easydeploy/internal/artifact"
	"easydeploy/internal/config"
	"easydeploy/internal/resource"
	"easydeploy/internal/resp"
	"easydeploy/internal/transport"

	"github.com/santhosh-tekuri/jsonschema/v5"
	"gopkg.in/yaml.v3"
)

type Service struct {
	Name, Mode, Binary, Port, Seed, Args, Check string
	Optional                                    bool
}
type manifest struct {
	API                string `yaml:"apiVersion"`
	Kind, Name, Schema string
	Package            string `yaml:"packageVersion"`
	Versions           []string
	Defaults           map[string]any
	Topologies         map[string]struct{ Min, Max int }
	Services           []Service
}
type Expansion struct {
	Specs       []resource.Spec
	Definitions map[string]*resource.Definition
}
type params struct {
	Name, Version, Arch, Primary, Address, Bind, Password string
	Quorum                                                int
	Config                                                map[string]any
}

var label = regexp.MustCompile("^[a-z][a-z0-9-]{0,30}$")
var password = regexp.MustCompile("^[A-Za-z0-9_-]{24,128}$")

func read(b artifact.Bundle, name string) (string, error) {
	h := b.Files[name]
	if h == "" {
		return "", fmt.Errorf("missing component asset %s", name)
	}
	f, e := b.Open(h)
	if e != nil {
		return "", e
	}
	defer f.Close()
	raw, e := io.ReadAll(io.LimitReader(f, 1<<20))
	if e != nil || len(raw) >= 1<<20 {
		return "", errors.New("invalid component asset")
	}
	return string(raw), nil
}
func render(src string, p params) (string, error) {
	t, e := template.New("asset").Option("missingkey=error").Parse(src)
	if e != nil {
		return "", errors.New("invalid component template")
	}
	var buf bytes.Buffer
	if t.Execute(&buf, p) != nil {
		return "", errors.New("template failed")
	}
	return buf.String(), nil
}
func load(b artifact.Bundle, c config.Component) (manifest, params, error) {
	var m manifest
	p := params{Name: c.Name, Version: c.Version, Quorum: len(c.Nodes)/2 + 1}
	bad := errors.New("invalid component descriptor or topology")
	raw, e := read(b, c.Type+".component.yaml")
	if e != nil {
		return m, p, e
	}
	dec := yaml.NewDecoder(strings.NewReader(raw))
	dec.KnownFields(true)
	if dec.Decode(&m) != nil || m.API != "easydeploy.io/v1alpha1" || m.Kind != "Component" || m.Name != c.Type || m.Package == "" || len(m.Versions) == 0 || len(m.Services) == 0 {
		return m, p, bad
	}
	topo, ok := m.Topologies[c.Mode]
	if !ok || topo.Min < 1 || len(c.Nodes) < topo.Min || topo.Max != 0 && len(c.Nodes) > topo.Max || c.Method != "" && c.Method != "binary" {
		return m, p, bad
	}
	if p.Version == "" {
		p.Version = m.Versions[0]
	}
	if !slices.Contains(m.Versions, p.Version) {
		return m, p, errors.New("unsupported software version")
	}
	p.Config = m.Defaults
	if p.Config == nil {
		p.Config = map[string]any{}
	}
	for k, v := range c.Config {
		p.Config[k] = v
	}
	schema, e := read(b, m.Schema)
	if e != nil {
		return m, p, e
	}
	compiler := jsonschema.NewCompiler()
	compiler.LoadURL = func(string) (io.ReadCloser, error) { return nil, errors.New("external schemas disabled") }
	if e = compiler.AddResource("config.json", strings.NewReader(schema)); e != nil {
		return m, p, errors.New("invalid schema")
	}
	validator, e := compiler.Compile("config.json")
	if e != nil || validator.Validate(p.Config) != nil {
		return m, p, fmt.Errorf("invalid %s config, check %s", m.Name, m.Schema)
	}
	if ref, ok := p.Config["passwordRef"].(string); ok {
		path := strings.TrimPrefix(ref, "file:")
		info, e := os.Lstat(path)
		if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 256 {
			return m, p, errors.New("use a private 0600 password file")
		}
		data, e := os.ReadFile(path)
		p.Password = strings.TrimSpace(string(data))
		if e != nil || !password.MatchString(p.Password) {
			return m, p, errors.New("password requires 24-128 URL-safe characters")
		}
	}
	return m, p, nil
}

func port(p params, k string) int {
	switch n := p.Config[k].(type) {
	case float64:
		return int(n)
	case int:
		return n
	}
	return 0
}
func addr(ip string, n int) string { return fmt.Sprintf("%s:%d", ip, n) }
func Expand(d config.Deployment, nodes map[string]config.Node, b artifact.Bundle, remove bool) (Expansion, error) {
	x := Expansion{Definitions: map[string]*resource.Definition{}}
	ports := map[string]bool{}
	for _, c := range d.Components {
		if !label.MatchString(c.Name) || !label.MatchString(d.Name) || len(c.DependsOn) > 0 {
			return x, errors.New("use short lowercase instance/environment names and independent components")
		}
		m, p, e := load(b, c)
		if e != nil {
			return x, fmt.Errorf("%s: %w", c.Name, e)
		}
		leader := c.Nodes[0]
		if v, ok := p.Config["primary"].(string); ok {
			leader = v
		}
		if !slices.Contains(c.Nodes, leader) {
			return x, errors.New("primary must be a member")
		}
		ips := map[string]string{}
		for _, id := range c.Nodes {
			n := nodes[id]
			ip := n.Address
			if n.Transport == "local" {
				ip = "127.0.0.1"
			}
			if net.ParseIP(ip).To4() == nil || len(c.Nodes) > 1 && net.ParseIP(ip).IsLoopback() {
				return x, errors.New("components require reachable IPv4 addresses")
			}
			ips[id] = ip
		}
		p.Primary = ips[leader]
		group := resp.Group{Name: c.Name, Version: p.Version, Password: p.Password}
		var services []Service
		for _, svc := range m.Services {
			if svc.Mode != "" && svc.Mode != c.Mode {
				continue
			}
			n := port(p, svc.Port)
			if n == 0 && svc.Optional {
				continue
			}
			if !label.MatchString(svc.Name) || n < 1 || n > 65535 {
				return x, errors.New("invalid service or port")
			}
			for _, id := range c.Nodes {
				ep := addr(ips[id], n)
				if ports[ep] {
					return x, fmt.Errorf("port conflict: %s", ep)
				}
				ports[ep] = true
				switch svc.Check {
				case "replication":
					group.Servers = append(group.Servers, ep)
				case "sentinel":
					group.Sentinels = append(group.Sentinels, ep)
				case "proxy", "tcp":
				default:
					return x, errors.New("unknown check")
				}
			}
			services = append(services, svc)
		}
		if len(services) == 0 {
			return x, errors.New("empty component")
		}
		if remove {
			slices.Reverse(services)
		}
		var previous []string
		for _, svc := range services {
			var current []string
			for _, id := range c.Nodes {
				p.Address = ips[id]
				p.Arch = nodes[id].Arch
				p.Bind = "127.0.0.1"
				if p.Address != p.Bind {
					p.Bind += " " + p.Address
				}
				bin, e := render(svc.Binary, p)
				if e != nil {
					return x, e
				}
				if svc.Check == "proxy" && bin == "ed-proxy-"+p.Arch && b.Files[bin] == "" {
					data, _, err := transport.Runner(p.Arch)
					if err != nil {
						return x, err
					}
					hash, err := b.CacheBuiltin(data)
					if err != nil {
						return x, err
					}
					b.Files[bin] = hash
				}
				if b.Files[bin] == "" {
					return x, fmt.Errorf("missing binary %s", bin)
				}
				seed := ""
				if svc.Seed != "" {
					src, e := read(b, svc.Seed)
					if e != nil {
						return x, e
					}
					seed, e = render(src, p)
					if e != nil {
						return x, e
					}
				}
				n := port(p, svc.Port)
				if svc.Check == "proxy" {
					raw, _ := json.Marshal(map[string]any{"Listen": addr("127.0.0.1", n), "Group": group})
					seed = string(raw)
				}
				name := "ed-" + d.Name + "-" + c.Name + "-" + svc.Name
				key := c.Name + "." + svc.Name + "." + id
				r := resource.Spec{ID: key, Node: id, Type: "daemon", Port: n, Unit: name + ".service", Artifact: bin, Depends: previous}
				x.Specs = append(x.Specs, r)
				x.Definitions[key] = &resource.Definition{Binary: b.Files[bin], Unit: unit(name, svc.Args, c), Seed: seed, Group: group, Address: addr(p.Address, n), Probe: svc.Check}
				current = append(current, key)
				if !remove && (svc.Check == "proxy" || svc.Check == "tcp") {
					check := resource.Spec{ID: key + ".check", Node: id, Port: n, Type: "health", Depends: []string{key}}
					if svc.Check == "proxy" {
						check.Type = "probe"
						x.Definitions[check.ID] = &resource.Definition{Group: group, Probe: "proxy", Address: addr("127.0.0.1", n)}
					}
					x.Specs = append(x.Specs, check)
				}
			}
			previous = current
		}
		if !remove && len(group.Servers) > 0 {
			check := resource.Spec{ID: c.Name + ".topology", Type: "probe", Node: leader, Depends: previous}
			x.Specs = append(x.Specs, check)
			x.Definitions[check.ID] = &resource.Definition{Group: group, Probe: "group"}
		}
	}
	return x, nil
}
func unit(name, args string, c config.Component) string {
	extra := ""
	if c.LimitNOFILE > 0 {
		extra += fmt.Sprintf("LimitNOFILE=%d\n", c.LimitNOFILE)
	}
	if c.LogRateBurst > 0 {
		extra += fmt.Sprintf("LogRateLimitIntervalSec=30s\nLogRateLimitBurst=%d\n", c.LogRateBurst)
	}
	return fmt.Sprintf(`[Unit]
Description=EasyDeploy %s
After=network-online.target
Wants=network-online.target

[Service]
DynamicUser=yes
StateDirectory=%s
StateDirectoryMode=0700
WorkingDirectory=/var/lib/%s
StandardInput=file:/opt/%s/seed
ExecStartPre=/bin/sh -ec 'if [ ! -e runtime.conf ]; then cat >seed.tmp && chmod 600 seed.tmp && mv seed.tmp runtime.conf; fi'
ExecStart=/opt/%s/bin runtime.conf %s
Restart=on-failure
RestartSec=2
UMask=0077
NoNewPrivileges=true
PrivateTmp=true
%s
[Install]
WantedBy=multi-user.target
`, name, name, name, name, name, args, extra)
}
