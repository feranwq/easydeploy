package config

import (
	"bytes"
	"crypto/sha256"
	"easydeploy/internal/resource"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v5"
	"gopkg.in/yaml.v3"
)

//go:embed deployment.schema.json
var schema string
var contract = jsonschema.MustCompileString("deployment.json", schema)

type Connection struct {
	User          string `json:"user"`
	Port          int    `json:"port"`
	CredentialRef string `json:"credentialRef"`
	Become        string `json:"become"`
	WorkDir       string `json:"workDir"`
}

type Node struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Address     string `json:"address"`
	Zone        string `json:"zone,omitempty"`
	Arch        string `json:"arch,omitempty"`
	Transport   string `json:"transport"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

type Selector struct{ Node, OS, Arch string }
type Rule struct {
	Selector
	Key string
	resource.Claim
}
type Requirement struct {
	Selector
	ID string
	resource.Platform
}
type Component struct {
	LimitNOFILE  int            `json:"limitNOFILE,omitempty"`
	LogRateBurst int            `json:"logRateBurst,omitempty"`
	Name         string         `json:"name"`
	Type         string         `json:"type"`
	Version      string         `json:"version,omitempty"`
	Method       string         `json:"method,omitempty"`
	Mode         string         `json:"mode,omitempty"`
	Nodes        []string       `json:"nodes"`
	DependsOn    []string       `json:"dependsOn,omitempty"`
	Config       map[string]any `json:"-"`
}

type Deployment struct {
	Tuning     []Rule          `json:"tuning,omitempty"`
	Platform   []Requirement   `json:"platform,omitempty"`
	Resources  []resource.Spec `json:"resources,omitempty"`
	Name       string          `json:"name"`
	Connection Connection      `json:"connection"`
	Nodes      []Node          `json:"nodes"`
	Components []Component     `json:"components,omitempty"`
}

func Load(path string) (Deployment, error) {
	f, e := os.Open(path)
	if e != nil {
		return Deployment{}, errors.New("cannot open configuration")
	}
	defer f.Close()
	return Parse(f)
}

func Parse(r io.Reader) (Deployment, error) {
	var d Deployment
	data, e := io.ReadAll(io.LimitReader(r, (2<<20)+1))
	if e != nil || len(data) > 2<<20 {
		return d, errors.New("invalid or oversized configuration")
	}
	var raw map[string]any
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if dec.Decode(&raw) != nil || dec.Decode(new(any)) != io.EOF {
		return d, errors.New("expected one valid YAML document without duplicate keys")
	}
	b, e := json.Marshal(raw)
	if e != nil {
		return d, errors.New("configuration must use JSON-compatible values")
	}
	var obj any
	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.UseNumber()
	if decoder.Decode(&obj) != nil {
		return d, errors.New("invalid document")
	}
	if err := contract.Validate(obj); err != nil {
		var v *jsonschema.ValidationError
		if errors.As(err, &v) {
			for len(v.Causes) > 0 {
				v = v.Causes[0]
			}
			// Never echo input values, including secrets passed under invalid fields.
			msg := v.KeywordLocation
			if strings.HasSuffix(msg, "additionalProperties") {
				msg = v.Message
			}
			return d, fmt.Errorf("invalid configuration at %s (%s)", v.InstanceLocation, msg)
		}
		return d, errors.New("schema validation failed")
	}
	raw = obj.(map[string]any)
	d.Name = raw["metadata"].(map[string]any)["name"].(string)
	spec := raw["spec"].(map[string]any)
	var s struct {
		Tuning     []Rule
		Platform   []Requirement
		Resources  []resource.Spec
		Connection Connection
		Nodes      []Node
		Groups     map[string][]string
		Components []json.RawMessage
	}
	b, _ = json.Marshal(spec)
	if json.Unmarshal(b, &s) != nil {
		return d, errors.New("invalid spec")
	}
	c := s.Connection
	if c.User == "" {
		c.User = "root"
	}
	if c.Port == 0 {
		c.Port = 22
	}
	if c.CredentialRef == "" {
		c.CredentialRef = "agent"
	}
	if c.Become == "" {
		c.Become = "none"
	}
	if c.WorkDir == "" {
		c.WorkDir = "/tmp"
	}
	d.Tuning = s.Tuning
	d.Platform = s.Platform
	d.Resources = s.Resources
	d.Connection = c
	d.Nodes = s.Nodes
	names, addresses := map[string]bool{}, map[string]bool{}
	for i := range d.Nodes {
		n := &d.Nodes[i]
		if n.Transport == "" {
			n.Transport = "ssh"
		}
		if n.Transport == "local" && n.Address != "localhost" {
			return d, errors.New("local transport requires localhost")
		}
		if names[n.Name] || addresses[n.Address] {
			return d, fmt.Errorf("duplicate node name or address: %s", n.Name)
		}
		names[n.Name] = true
		addresses[n.Address] = true
		id := sha256.Sum256([]byte(d.Name + "/" + n.Name))
		n.ID = fmt.Sprintf("%x", id[:16])
	}
	sort.Slice(d.Nodes, func(i, j int) bool { return d.Nodes[i].Name < d.Nodes[j].Name })
	check := func(list []string) error {
		for _, n := range list {
			if !names[n] {
				return fmt.Errorf("unknown node %s", n)
			}
		}
		return nil
	}
	for _, g := range s.Groups {
		if e := check(g); e != nil {
			return d, e
		}
	}
	instances := map[string]bool{}
	for _, rec := range s.Components {
		var item struct {
			Component
			Selector any            `json:"nodes"`
			Settings map[string]any `json:"config"`
		}
		if json.Unmarshal(rec, &item) != nil {
			return d, errors.New("invalid component")
		}
		x := item.Component
		x.Config = item.Settings
		if instances[x.Name] {
			return d, fmt.Errorf("duplicate component %s", x.Name)
		}
		instances[x.Name] = true
		switch sel := item.Selector.(type) {
		case string:
			x.Nodes = s.Groups[sel[1:]]
			if len(x.Nodes) == 0 {
				return d, fmt.Errorf("unknown group %s", sel)
			}
		case []any:
			for _, v := range sel {
				x.Nodes = append(x.Nodes, v.(string))
			}
		}
		if err := check(x.Nodes); err != nil {
			return d, err
		}
		sort.Strings(x.Nodes)
		sort.Strings(x.DependsOn)
		d.Components = append(d.Components, x)
	}
	for _, x := range d.Components {
		for _, dep := range x.DependsOn {
			if !instances[dep] || dep == x.Name {
				return d, fmt.Errorf("invalid component reference %s", dep)
			}
		}
	}
	if len(d.Resources) > 0 && len(d.Tuning)+len(d.Platform) > 0 {
		return d, errors.New("use a separate deployment for raw resources and policies")
	}
	ids := map[string]bool{}
	validate := func(id, node string) error {
		if ids[id] || node != "" && !names[node] {
			return fmt.Errorf("duplicate policy or unknown node: %s", id)
		}
		ids[id] = true
		return nil
	}
	for i := range d.Tuning {
		r := &d.Tuning[i]
		if e := validate(r.ID, r.Node); e != nil {
			return d, e
		}
		if r.Source == "" {
			r.Source = "customer"
		}
		if r.Component != "" && !instances[r.Component] {
			return d, fmt.Errorf("unknown tuning instance %s", r.Component)
		}
		if e := (resource.Tuning{Owner: d.Name, Key: r.Key, Claims: []resource.Claim{r.Claim}}).Validate(); e != nil {
			return d, e
		}
	}
	for _, p := range d.Platform {
		if e := validate(p.ID, p.Node); e != nil {
			return d, e
		}
		if e := p.Validate(); e != nil {
			return d, e
		}
	}
	sort.Slice(d.Components, func(i, j int) bool { return d.Components[i].Name < d.Components[j].Name })
	return d, nil
}
