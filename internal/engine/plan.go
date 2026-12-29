package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"easydeploy/internal/artifact"
	"easydeploy/internal/component"
	"easydeploy/internal/config"
	"easydeploy/internal/resource"
	"easydeploy/internal/transport"
	"easydeploy/pkg/api"
)

var Stale = errors.New("plan stale: replan required")
var Manual = errors.New("outcome uncertain: manual review required")

type Inputs struct {
	Config, Bundle, Trust string
	Remove                bool
}
type Step struct {
	resource.Spec
	Note           string `json:"note,omitempty"`
	Action         string `json:"action"`
	Before         string `json:"before"`
	Target         string `json:"target"`
	DefinitionHash string `json:"definitionHash,omitempty"`
	Drift          bool   `json:"drift,omitempty"`
}
type Plan struct {
	Environment, UUID, Version        string
	Generation                        int
	Inputs                            Inputs
	ConfigHash, BundleHash, TrustHash string
	Bindings                          map[string]string
	Steps                             []Step
	Orphans                           []string
}

func (p Plan) Digest() string { b, _ := json.Marshal(p); return artifact.Sum(b) }
func (p Plan) Changes() int {
	count := 0
	for _, st := range p.Steps {
		if st.Action != "noop" && st.Action != "verify" {
			count++
		}
	}
	return count
}
func (s *Store) Register(p Plan, path string) error {
	b, _ := json.MarshalIndent(p, "", "  ")
	if _, e := s.db.Exec("REPLACE INTO plans VALUES (?,?)", p.Digest(), b); e != nil {
		return e
	}
	if path == "" {
		return nil
	}
	return artifact.WriteNew(path, b)
}
func (s *Store) Validate(p Plan) error {
	var trusted Plan
	if e := s.load("plans", p.Digest(), &trusted); e != nil || trusted.Digest() != p.Digest() || p.UUID != s.UUID || p.Generation != s.Generation || p.Version != api.Version {
		return Stale
	}
	return nil
}

func Order(d config.Deployment) ([]resource.Spec, error) {
	if len(d.Components) > 0 {
		return nil, errors.New("expand components from signed bundle first")
	}
	if len(d.Resources) == 0 {
		return nil, errors.New("spec.resources required")
	}
	nodes := map[string]bool{}
	for _, n := range d.Nodes {
		nodes[n.Name] = true
	}
	keys := map[string]bool{}
	items := map[string]resource.Spec{}
	var ids []string
	for _, x := range d.Resources {
		if _, e := x.Resolve(); e != nil {
			return nil, fmt.Errorf("%s: %w", x.ID, e)
		}
		if !nodes[x.Node] || keys[x.Key()] || items[x.ID].ID != "" {
			return nil, fmt.Errorf("unknown node or resource conflict: %s", x.ID)
		}
		keys[x.Key()] = true
		items[x.ID] = x
		ids = append(ids, x.ID)
	}
	sort.Strings(ids)
	var out []resource.Spec
	seen := map[string]int{}
	var visit func(string, []string) error
	visit = func(id string, stack []string) error {
		if seen[id] == 2 {
			return nil
		}
		if seen[id] == 1 {
			return fmt.Errorf("dependency cycle: %s", strings.Join(append(stack, id), " -> "))
		}
		x, ok := items[id]
		if !ok {
			return fmt.Errorf("unknown dependency %s", id)
		}
		seen[id] = 1
		sort.Strings(x.Depends)
		for _, dep := range x.Depends {
			if e := visit(dep, append(stack, id)); e != nil {
				return e
			}
		}
		seen[id] = 2
		out = append(out, x)
		return nil
	}
	for _, id := range ids {
		if e := visit(id, nil); e != nil {
			return nil, e
		}
	}
	return out, nil
}

type Session struct {
	Definitions map[string]*resource.Definition
	Store       *Store
	Plan        Plan
	Timeout     time.Duration
	Parallel    int
	Bundle      artifact.Bundle
	Do          func(context.Context, resource.Task, io.Reader) (string, error)
}

func (ss *Session) Prepare(ctx context.Context, in Inputs) error {
	for _, p := range []*string{&in.Config, &in.Bundle, &in.Trust} {
		if *p != "" {
			a, e := filepath.Abs(*p)
			if e != nil {
				return e
			}
			*p = a
		}
	}
	raw, e := os.ReadFile(in.Config)
	if e != nil {
		return e
	}
	d, e := config.Parse(strings.NewReader(string(raw)))
	if e != nil {
		return e
	}
	if d.Name != filepath.Base(ss.Store.Dir) {
		return Stale
	}
	if in.Remove && (len(d.Resources) > 0 || len(d.Components)+len(d.Tuning)+len(d.Platform) == 0) {
		return errors.New("uninstall requires a component-only deployment")
	}
	p := Plan{Environment: d.Name, UUID: ss.Store.UUID, Generation: ss.Store.Generation, Version: api.Version, Inputs: in, ConfigHash: artifact.Sum(raw), Bindings: map[string]string{}}
	if in.Bundle != "" || in.Trust != "" {
		key, e := os.ReadFile(in.Trust)
		if e != nil {
			return e
		}
		p.TrustHash = artifact.Sum(key)
		ss.Bundle, e = artifact.Verify(in.Bundle, in.Trust, filepath.Join(ss.Store.Dir, "cache"))
		if e != nil {
			return e
		}
		p.BundleHash = ss.Bundle.Digest
	}
	facts := map[string]api.Facts{}
	nodes := map[string]config.Node{}
	seenHosts := map[string]string{}
	for _, n := range d.Nodes {
		var tr transport.Transport = transport.SSH{}
		if n.Transport == "local" {
			tr = transport.Local{}
		}
		child, cancel := context.WithTimeout(ctx, ss.Timeout)
		r := tr.Discover(child, d.Connection, n)
		cancel()
		if r.ErrorCode != "" {
			return fmt.Errorf("%s: %s", n.Name, r.ErrorCode)
		}
		if r.Facts.MachineHash != "" {
			if other := seenHosts[r.Facts.MachineHash]; other != "" {
				return fmt.Errorf("duplicate machine identity: %s and %s", other, n.Name)
			}
			seenHosts[r.Facts.MachineHash] = n.Name
		}
		facts[n.Name] = r.Facts
		n.Arch = r.Facts.Arch
		n.Fingerprint = r.HostKey
		nodes[n.Name] = n
		identity := r.Facts.MachineHash
		if identity == "" && r.HostKey == "" {
			identity, _ = os.Hostname()
			if identity == "" {
				return errors.New("missing machine identity")
			}
		}
		binding := artifact.Sum([]byte(identity + "/" + r.HostKey + "/" + n.Arch + "/" + r.Facts.OS + "/" + r.Facts.Version + "/" + r.Access))
		if old := ss.Store.Bindings[n.Name]; old != "" && old != binding {
			return fmt.Errorf("%w: identity changed on %s", Stale, n.Name)
		}
		p.Bindings[n.Name] = binding
	}
	if len(d.Components) > 0 && len(d.Resources) > 0 {
		return errors.New("use separate deployments for components and raw resources")
	}
	if len(d.Components) > 0 {
		x, err := component.Expand(d, nodes, ss.Bundle, in.Remove)
		if err != nil {
			return err
		}
		ss.Definitions = x.Definitions
		d.Resources = append(d.Resources, x.Specs...)
	}
	rules, e := policies(d, facts, ss.Store.UUID, ss.Bundle.Files, in.Remove)
	if e != nil {
		return e
	}
	d.Components = nil
	if !in.Remove {
		for i, r := range d.Resources {
			for _, policy := range rules {
				if policy.Node == r.Node {
					d.Resources[i].Depends = append(d.Resources[i].Depends, policy.ID)
				}
			}
		}
	}
	d.Resources = append(d.Resources, rules...)
	var ordered []resource.Spec
	if len(d.Resources) > 0 || !in.Remove {
		ordered, e = Order(d)
	}
	if e != nil {
		return e
	}
	for _, x := range ordered {
		if x.Type == "file" && ss.Bundle.Files[x.Artifact] == "" {
			return fmt.Errorf("missing artifact %s", x.Artifact)
		}
		st := Step{Spec: x}
		if def := ss.Definitions[x.ID]; def != nil {
			st.DefinitionHash = def.Digest()
			def.AllowState = ss.Store.Owners[x.Key()] != "" || ss.Store.Retained[x.Key()] == st.DefinitionHash
		}
		p.Steps = append(p.Steps, st)
	}
	ss.Plan = p
	ss.Do = func(c context.Context, t resource.Task, b io.Reader) (string, error) {
		return transport.Task(c, d.Connection, nodes[t.Spec.Node], t, b)
	}
	return nil
}
func (ss *Session) call(ctx context.Context, st Step, action string) (string, error) {
	child, cancel := context.WithTimeout(ctx, ss.Timeout)
	defer cancel()
	var body io.Reader = strings.NewReader("")
	if st.Type == "platform" && action == "ensure" && st.Platform.Hash != "" || st.Type == "file" && action != "observe" || st.Type == "daemon" && action == "install" {
		hash := st.Target
		if st.Type == "platform" {
			hash = st.Platform.Hash
		}
		if st.Type == "daemon" {
			hash = ss.Definitions[st.ID].Binary
		}
		f, e := ss.Bundle.Open(hash)
		if e != nil {
			return "", e
		}
		defer f.Close()
		body = f
	}
	return ss.invoke(child, resource.Task{Definition: ss.Definitions[st.ID], Spec: st.Spec, Before: st.Before, Target: st.Target, Action: action}, body)
}
func hasTuning(steps []Step) bool {
	for _, s := range steps {
		if s.Type == "sysctl" {
			return true
		}
	}
	return false
}
func (ss *Session) Diff(ctx context.Context) error {
	ss.Plan.Orphans = nil
	changed := map[string]bool{}
	wanted := map[string]bool{}
	for i := range ss.Plan.Steps {
		st := &ss.Plan.Steps[i]
		current, e := ss.call(ctx, *st, "observe")
		if e != nil {
			return fmt.Errorf("%s: %w", st.ID, e)
		}
		st.Before = current
		st.Action = "noop"
		wanted[st.Key()] = true
		switch st.Type {
		case "sysctl":
			if ss.Store.Owners[st.Key()] != "" && !st.Tuning.Owned(current) {
				return fmt.Errorf("%s: missing managed sysctl claim, manual review required", st.ID)
			}
			st.Target, st.Note, e = st.Tuning.Target(current)
			if e != nil {
				return fmt.Errorf("%s: %w", st.ID, e)
			}
			if current != st.Target {
				st.Action = "tune"
			}
		case "platform":
			st.Target, e = st.Platform.Target(current)
			if e != nil {
				return fmt.Errorf("%s: %w", st.ID, e)
			}
			if current != st.Target {
				st.Action = "ensure"
			}
		case "daemon":
			if retained := ss.Store.Retained[st.Key()]; retained != "" && retained != st.DefinitionHash {
				return fmt.Errorf("retained state for %s requires original definition", st.Unit)
			}
			old := ss.Store.Owners[st.Key()]
			if old == "" && current != "absent" {
				return fmt.Errorf("unmanaged daemon: %s", st.Unit)
			}
			st.Target = "active"
			if ss.Plan.Inputs.Remove {
				if old == "" {
					return fmt.Errorf("cannot remove unowned unit %s", st.Unit)
				}
				st.Target = "absent"
				if current != "absent" {
					st.Action = "uninstall"
				}
			} else if current == "absent" {
				st.Action = "install"
			} else if current != "active" {
				st.Action = "activate"
			}
		case "probe":
			st.Target = "ready"
			st.Action = "verify"
		case "file":
			old := ss.Store.Owners[st.Key()]
			if old == "" && current != "absent" {
				return fmt.Errorf("unmanaged file: %s", st.Path)
			}
			st.Drift = old != "" && old != current
			st.Target = ss.Bundle.Files[st.Artifact]
			if current != st.Target {
				st.Action = "update"
				if current == "absent" {
					st.Action = "create"
				}
			}
		case "service":
			st.Target = "active"
			if !strings.HasPrefix(current, "active:") {
				st.Action = "start"
			} else {
				for _, dep := range st.Depends {
					if changed[dep] {
						st.Action = "restart"
					}
				}
			}
		case "health":
			st.Target = "open"
			st.Action = "verify"
		}
		changed[st.ID] = st.Action != "noop" && st.Action != "verify"
	}
	for key := range ss.Store.Owners {
		if !wanted[key] {
			if strings.Contains(key, "/daemon/") && (ss.Plan.Inputs.Remove || hasTuning(ss.Plan.Steps)) {
				return fmt.Errorf("managed service %s omitted: provide the complete deployment before changing shared policies", key)
			}
			if strings.Contains(key, "/sysctl/") {
				return fmt.Errorf("missing managed policy %s: release with original configuration first", key)
			}
			ss.Plan.Orphans = append(ss.Plan.Orphans, key)
		}
	}
	sort.Strings(ss.Plan.Orphans)
	return nil
}

// Restore pins every input before contacting any host from the configuration.
func (ss *Session) Restore(ctx context.Context, p Plan) error {
	for file, want := range map[string]string{p.Inputs.Config: p.ConfigHash, p.Inputs.Trust: p.TrustHash} {
		if file == "" {
			continue
		}
		b, e := os.ReadFile(file)
		if e != nil || artifact.Sum(b) != want {
			return Stale
		}
	}
	if p.UUID != ss.Store.UUID || p.Version != api.Version {
		return Stale
	}
	if e := ss.Prepare(ctx, p.Inputs); e != nil {
		return e
	}
	if ss.Plan.ConfigHash != p.ConfigHash || ss.Plan.BundleHash != p.BundleHash || ss.Plan.TrustHash != p.TrustHash {
		return Stale
	}
	if len(ss.Plan.Steps) != len(p.Steps) {
		return Stale
	}
	for i, st := range ss.Plan.Steps {
		if st.ID != p.Steps[i].ID || st.DefinitionHash != p.Steps[i].DefinitionHash {
			return Stale
		}
	}
	for n, b := range ss.Plan.Bindings {
		if p.Bindings[n] != b {
			return Stale
		}
	}
	ss.Plan = p
	return nil
}

func CheckBundle(d config.Deployment, in Inputs) error {
	b, e := artifact.Verify(in.Bundle, in.Trust, "")
	if e != nil {
		return e
	}
	order, e := Order(d)
	if e != nil {
		return e
	}
	for _, x := range order {
		if x.Type == "file" && b.Files[x.Artifact] == "" {
			return fmt.Errorf("missing artifact %s", x.Artifact)
		}
	}
	return nil
}

// Only retry read-only operations on a transport loss, within the same deadline.
func (ss *Session) invoke(ctx context.Context, task resource.Task, body io.Reader) (string, error) {
	v, e := ss.Do(ctx, task, body)
	if task.Action != "observe" || e == nil || e.Error() != "ssh_disconnected" {
		return v, e
	}
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-time.After(250 * time.Millisecond):
		return ss.Do(ctx, task, strings.NewReader(""))
	}
}

type ServiceStatus struct{ ID, Address, State, Role string }

func (ss *Session) Status(ctx context.Context) ([]ServiceStatus, bool) {
	var rows []ServiceStatus
	healthy := true
	for _, step := range ss.Plan.Steps {
		v, e := ss.call(ctx, step, "observe")
		if step.Type == "platform" || step.Type == "sysctl" {
			var target, note string
			if e == nil {
				if step.Type == "sysctl" {
					target, note, e = step.Tuning.Target(v)
				} else {
					target, e = step.Platform.Target(v)
				}
			}
			state := "ready"
			if e != nil || target != v {
				healthy = false
				state = "drift"
				if e != nil {
					note = e.Error()
				}
			}
			rows = append(rows, ServiceStatus{step.ID, step.Node, state, note})
			continue
		}
		if step.Type != "daemon" {
			if e != nil || v != "open" && v != "ready" {
				healthy = false
			}
			continue
		}
		def := ss.Definitions[step.ID]
		r := ServiceStatus{ID: step.ID, Address: def.Address, State: v}
		if e != nil {
			r.State = "error"
		}
		if v != "active" {
			healthy = false
		} else if def.Probe != "tcp" {
			probe := *def
			if probe.Probe == "replication" {
				probe.Probe = "server"
			}
			if probe.Probe == "proxy" {
				probe.Address = fmt.Sprintf("127.0.0.1:%d", step.Port)
				r.Address = probe.Address
			}
			step.Type = "probe"
			child, cancel := context.WithTimeout(ctx, ss.Timeout)
			r.Role, e = ss.Do(child, resource.Task{Spec: step.Spec, Definition: &probe, Action: "observe"}, strings.NewReader(""))
			cancel()
			if e != nil || r.Role == "unavailable" || r.Role == "syncing" {
				healthy = false
			}
		}
		rows = append(rows, r)
	}
	return rows, healthy
}

func CheckComponents(ctx context.Context, timeout time.Duration, d config.Deployment, in Inputs, results []transport.Result) error {
	dir, e := os.MkdirTemp("", "ed-offline-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(dir)
	var b artifact.Bundle
	if in.Bundle != "" || in.Trust != "" || len(d.Components) > 0 {
		b, e = artifact.Verify(in.Bundle, in.Trust, dir)
	}
	if e != nil {
		return e
	}
	facts := map[string]api.Facts{}
	nodes := map[string]config.Node{}
	for i, n := range d.Nodes {
		facts[n.Name] = results[i].Facts
		n.Fingerprint = results[i].HostKey
		n.Arch = results[i].Facts.Arch
		nodes[n.Name] = n
	}
	rules, e := policies(d, facts, "check", b.Files, false)
	if e != nil {
		return e
	}
	for _, r := range rules {
		child, cancel := context.WithTimeout(ctx, timeout)
		v, err := transport.Task(child, d.Connection, nodes[r.Node], resource.Task{Spec: r, Action: "observe"}, strings.NewReader(""))
		cancel()
		if err == nil {
			if r.Tuning != nil {
				_, _, err = r.Tuning.Target(v)
			} else {
				_, err = r.Platform.Target(v)
			}
		}
		if err != nil {
			return fmt.Errorf("%s: %w", r.ID, err)
		}
	}
	if len(d.Components) == 0 {
		return nil
	}
	_, e = component.Expand(d, nodes, b, false)
	return e
}
