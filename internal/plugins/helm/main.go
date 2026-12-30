package helm

import (
	"context"
	"easydeploy/internal/artifact"
	"easydeploy/internal/config"
	"easydeploy/pkg/plugin"
	"encoding/json"
	"errors"
	"fmt"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage/driver"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
	"os"

	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

type state struct {
	Cluster, Namespace, Owner string
	Charts                    map[string]string
}
type info struct {
	Revision              int
	Status, Chart, Digest string
	Changed               []string
}
type manager struct {
	source, dest string
	catalog      catalog
	reports      map[string]summary
	renderers    map[string]renderer
	labels       map[string]map[string]string
	req          plugin.Request
	opts         options
	st           state
	order, steps []string
	specs        map[string]spec
	charts       map[string]*chart.Chart
	observed     map[string]info
	cfg          *action.Configuration
	client       kubernetes.Interface
	timeout      time.Duration
}

var label = regexp.MustCompile("^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$")
var methods = []string{"install", "upgrade", "rollback", "verify", "status", "validate", "render"}

func digest(v any) string { data, _ := json.Marshal(v); return artifact.Sum(data) }
func changed(a, b map[string]any) []string {
	var keys []string
	for k, v := range a {
		if w, ok := b[k]; !ok || digest(v) != digest(w) {
			keys = append(keys, k)
		}
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}
func (m *manager) validate(p plugin.Request) error {
	d, e := config.Parse(strings.NewReader(string(p.Deployment)))
	if e != nil {
		return e
	}
	if len(d.Components) != 1 || d.Components[0].Type != "helm" || !slices.Contains(methods, p.Operation) {
		return errors.New("one Helm deployment required")
	}
	x := d.Components[0]
	m.req = p
	if len(x.Nodes) != 1 || x.Method != "helm" || len(x.DependsOn) > 0 {
		return errors.New("use one kubeconfig target and release-level dependencies")
	}
	b, _ := json.Marshal(x.Config)
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	m.opts = options{TimeoutSeconds: 300}
	if e = dec.Decode(&m.opts); e != nil {
		return e
	}
	o := m.opts
	if !label.MatchString(o.Namespace) || len(o.Releases) == 0 || o.TimeoutSeconds < 5 || o.TimeoutSeconds > 1800 {
		return errors.New("invalid namespace, releases or timeout")
	}
	m.timeout = time.Duration(o.TimeoutSeconds) * time.Second
	m.st = state{Owner: digest([]string{p.EnvironmentID, x.Name, o.Namespace}), Charts: map[string]string{}}
	owner := m.st.Owner
	if len(p.State) > 0 && (json.Unmarshal(p.State, &m.st) != nil || m.st.Owner != owner || m.st.Charts == nil) {
		return errors.New("Helm binding changed")
	}
	m.specs = map[string]spec{}
	m.charts = map[string]*chart.Chart{}
	if m.dest != "" || p.Assets["charts.json"] != "" {
		m.catalog = catalog{}
		if m.dest == "" {
			b, err := os.ReadFile(p.Assets["charts.json"])
			if err != nil || json.Unmarshal(b, &m.catalog) != nil || len(m.catalog) == 0 {
				return errors.New("invalid signed chart catalog")
			}
		}
		m.reports = map[string]summary{}
		m.renderers = map[string]renderer{}
		m.labels = map[string]map[string]string{}
	} else if o.Global != nil || o.Provider != "" || p.Operation == "render" {
		return errors.New("use package helm -f for custom charts")
	}
	for _, s := range o.Releases {
		if !label.MatchString(s.Name) || m.specs[s.Name].Name != "" || s.Chart == "" {
			return errors.New("invalid or duplicate release")
		}
		if m.catalog != nil {
			if err := m.custom(s); err != nil {
				return fmt.Errorf("%s: %w", s.Name, err)
			}
			continue
		}
		if s.Provider != "" || s.Version != "" || s.SHA256 != "" || s.Ingress != nil || s.Ingresses != nil || len(s.ValuesFiles) > 0 {
			return errors.New("use package helm -f for custom charts")
		}
		if !slices.Contains([]string{"minio", "rabbitmq", "elasticsearch", "prometheus", "grafana"}, s.Chart) {
			return errors.New("invalid or duplicate release")
		}
		if old := m.st.Charts[s.Name]; old != "" && old != s.Chart {
			return errors.New("release chart identity changed")
		}
		if p.Assets[s.Chart+".tar"] == "" {
			return fmt.Errorf("%s: missing signed image archive", s.Name)
		}
		path := p.Assets[s.Chart+".tgz"]
		f, e := os.Open(path)
		if e != nil {
			return fmt.Errorf("%s: missing offline chart", s.Name)
		}
		ch, e := loader.LoadArchive(f)
		f.Close()
		if e != nil || ch.Metadata.Name != s.Chart || len(ch.Metadata.Dependencies) != 0 || len(ch.Dependencies()) != 0 {
			return fmt.Errorf("%s: invalid standalone chart", s.Name)
		}
		if s.Values == nil {
			s.Values = map[string]any{}
		}
		for k, v := range s.Values {
			switch k {
			case "existingSecret", "storageClass", "prometheusService":
				if str, ok := v.(string); !ok || !label.MatchString(str) {
					return fmt.Errorf("%s: invalid %s", s.Name, k)
				}
			case "revision":
				if str, ok := v.(string); !ok || !label.MatchString(str) {
					return errors.New("invalid rollout revision")
				}
			case "memory":
				if str, ok := v.(string); !ok || !regexp.MustCompile("^[1-9][0-9]{0,4}(Mi|Gi)$").MatchString(str) {
					return errors.New("invalid memory limit")
				}
			default:
				return fmt.Errorf("%s: unsupported value %s", s.Name, k)
			}
		}
		if s.Chart != "prometheus" && s.Values["existingSecret"] == nil {
			return fmt.Errorf("%s requires existingSecret", s.Name)
		}
		s.Values["edOwner"] = owner
		s.Values["edChart"] = digest(ch)
		m.specs[s.Name] = s
		m.charts[s.Name] = ch
	}
	for k := range m.st.Charts {
		if _, ok := m.specs[k]; !ok {
			return errors.New("cannot implicitly remove managed releases")
		}
	}
	if p.Member != "" && m.specs[p.Member].Name == "" {
		return errors.New("unknown release")
	}
	if p.Operation == "rollback" {
		v, e := strconv.Atoi(p.Version)
		if e != nil || v < 1 || p.Member == "" {
			return errors.New("choose --member and positive revision --target-version")
		}
	}
	return m.sort()
}
func (m *manager) sort() error {
	mark := map[string]int{}
	var visit func(string) error
	visit = func(n string) error {
		if mark[n] == 2 {
			return nil
		}
		if mark[n] == 1 || m.specs[n].Name == "" {
			return errors.New("unknown or cyclic dependency: " + n)
		}
		mark[n] = 1
		for _, dep := range m.specs[n].DependsOn {
			if e := visit(dep); e != nil {
				return e
			}
		}
		mark[n] = 2
		m.order = append(m.order, n)
		return nil
	}
	for _, s := range m.opts.Releases {
		if e := visit(s.Name); e != nil {
			return e
		}
	}
	return nil
}
func (m *manager) connect() error {
	path := strings.TrimPrefix(m.opts.Kubeconfig, "file:")
	fi, e := os.Lstat(path)
	if e != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0077 != 0 {
		return errors.New("private kubeconfig required")
	}
	raw, e := clientcmd.LoadFromFile(path)
	if e != nil {
		return errors.New("invalid kubeconfig")
	}
	for _, u := range raw.AuthInfos {
		if u.Exec != nil || u.AuthProvider != nil {
			return errors.New("external credential plugins disabled")
		}
	}
	for _, c := range raw.Clusters {
		if !strings.HasPrefix(c.Server, "https://") || c.InsecureSkipTLSVerify || c.ProxyURL != "" {
			return errors.New("verified HTTPS API required")
		}
	}
	flags := genericclioptions.NewConfigFlags(false)
	flags.KubeConfig = &path
	flags.Namespace = &m.opts.Namespace
	cfg, e := flags.ToRESTConfig()
	if e != nil {
		return errors.New("invalid API config")
	}
	cfg.Timeout = 15 * time.Second
	m.client, e = kubernetes.NewForConfig(cfg)
	if e != nil {
		return errors.New("client initialization failed")
	}
	m.cfg = new(action.Configuration)
	if e = m.cfg.Init(flags, m.opts.Namespace, "secret", func(string, ...interface{}) {}); e != nil {
		return errors.New("Helm SDK initialization failed")
	}
	return m.identity()
}
func (m *manager) identity() error {
	for _, pair := range []struct {
		key string
		uid *string
	}{{"kube-system", &m.st.Cluster}, {m.opts.Namespace, &m.st.Namespace}} {
		ns, e := m.client.CoreV1().Namespaces().Get(context.Background(), pair.key, meta.GetOptions{})
		if e != nil || *pair.uid != "" && *pair.uid != string(ns.UID) {
			return fmt.Errorf("namespace %s missing or identity changed", pair.key)
		}
		*pair.uid = string(ns.UID)
	}
	return nil
}
func (m *manager) read(n string) (info, error) {
	r, e := m.cfg.Releases.Last(n)
	if errors.Is(e, driver.ErrReleaseNotFound) && m.st.Charts[n] == "" {
		return info{Status: "absent"}, nil
	}
	if e != nil || !m.owned(n, r) {
		return info{}, fmt.Errorf("%s: release missing or owned elsewhere", n)
	}
	keys := changed(r.Config, m.specs[n].Values)
	if m.catalog != nil && r.Labels["ed-template"] != m.labels[n]["ed-template"] {
		keys = append(keys, "chart/ingress")
	}
	return info{r.Version, r.Info.Status.String(), r.Chart.Metadata.Version, digest(r.Config), keys}, nil
}
func (m *manager) observe() error {
	if e := m.connect(); e != nil {
		return e
	}
	m.observed = map[string]info{}
	for _, n := range m.order {
		i, e := m.read(n)
		if e != nil {
			return e
		}
		m.observed[n] = i
	}
	return nil
}
func (m *manager) selected(n string) bool { return m.req.Member == "" || n == m.req.Member }
func (m *manager) plan() error {
	for _, n := range m.order {
		if !m.selected(n) {
			continue
		}
		i := m.observed[n]
		if strings.HasPrefix(i.Status, "pending") {
			return fmt.Errorf("%s: operation pending", n)
		}
		op := "upgrade"
		if m.req.Operation == "rollback" {
			op = "rollback"
			v, _ := strconv.Atoi(m.req.Version)
			r, e := m.cfg.Releases.Get(n, v)
			if e != nil || v >= i.Revision || !m.owned(n, r) || r.Info.Status != release.StatusSuperseded && r.Info.Status != release.StatusDeployed {
				return errors.New("select earlier successful owned revision")
			}
		} else if i.Revision == 0 {
			if m.req.Operation == "upgrade" {
				return fmt.Errorf("%s: install first", n)
			}
			op = "install"
		} else if i.Status == "deployed" && len(i.Changed) == 0 {
			continue
		}
		m.steps = append(m.steps, op+"/"+n)
	}
	if len(m.steps) > 0 {
		return m.preflight()
	}
	return nil
}
func (m *manager) ready(n string) error {
	i, e := m.read(n)
	if e != nil || i.Status != "deployed" {
		return fmt.Errorf("%s: release not deployed", n)
	}
	if m.catalog != nil {
		r, e := m.cfg.Releases.Last(n)
		if e != nil {
			return e
		}
		resources, e := m.cfg.KubeClient.Build(strings.NewReader(r.Manifest), false)
		if e != nil {
			return e
		}
		return m.cfg.KubeClient.Wait(resources, 5*time.Second)
	}
	d, e := m.client.AppsV1().Deployments(m.opts.Namespace).Get(context.Background(), n, meta.GetOptions{})
	if e != nil || d.Status.ObservedGeneration < d.Generation || d.Status.AvailableReplicas != 1 || d.Status.UpdatedReplicas != 1 {
		return fmt.Errorf("%s: workload not ready", n)
	}
	return nil
}
func (m *manager) execute(step string) error {
	if len(m.steps) == 0 || step != m.steps[0] {
		return errors.New("unexpected step")
	}
	if e := m.identity(); e != nil {
		return e
	}
	op, n, _ := strings.Cut(step, "/")
	for _, dep := range m.specs[n].DependsOn {
		if e := m.ready(dep); e != nil {
			return fmt.Errorf("%s blocked by %w", n, e)
		}
	}
	cur, e := m.read(n)
	if e != nil || digest(cur) != digest(m.observed[n]) {
		return errors.New("release changed since preview")
	}
	ch := m.charts[n]
	vals := m.specs[n].Values
	switch op {
	case "install":
		a := action.NewInstall(m.cfg)
		a.ReleaseName = n
		a.Namespace = m.opts.Namespace
		a.Wait = true
		a.Timeout = m.timeout
		if m.catalog != nil {
			a.Labels = m.labels[n]
			a.PostRenderer = m.renderers[n]
		}
		_, e = a.Run(ch, vals)
	case "upgrade":
		a := action.NewUpgrade(m.cfg)
		a.Namespace = m.opts.Namespace
		a.Wait = true
		a.Timeout = m.timeout
		a.ResetValues = true
		if m.catalog != nil {
			a.Labels = m.labels[n]
			a.PostRenderer = m.renderers[n]
		}
		_, e = a.Run(n, ch, vals)
	case "rollback":
		a := action.NewRollback(m.cfg)
		a.Version, _ = strconv.Atoi(m.req.Version)
		a.Wait = true
		a.Timeout = m.timeout
		e = a.Run(n)
	default:
		return errors.New("unknown action")
	}
	if e != nil {
		return fmt.Errorf("%s: Helm %s failed: %w", n, op, e)
	}
	if e = m.ready(n); e != nil {
		return e
	}
	actual, e := m.read(n)
	if e != nil || actual.Revision != cur.Revision+1 || op != "rollback" && len(actual.Changed) != 0 {
		return errors.New("unexpected Helm revision or values")
	}
	m.st.Charts[n] = m.specs[n].Chart
	m.steps = m.steps[1:]
	return nil
}
func New() plugin.Handler {
	m := new(manager)
	return func(method string, p plugin.Request) (plugin.Result, error) {
		r := plugin.Result{Name: "helm"}
		var e error
		switch method {
		case "Describe":
			r.Actions = methods
		case "Validate":
			e = m.validate(p)
			if p.Operation == "render" {
				r.Report = m.reports
			}
		case "Observe":
			e = m.observe()
			r.Report = m.observed
		case "Plan":
			e = m.plan()
			r.Actions = m.steps
			r.Report = []any{m.st, m.observed, m.reports, digest(m.specs)}
		case "Action":
			e = m.execute(p.Step)
		case "Verify":
			for _, n := range m.order {
				if m.selected(n) {
					if e = m.ready(n); e != nil {
						return r, e
					}
					m.observed[n], e = m.read(n)
					if e != nil {
						return r, e
					}
					m.st.Charts[n] = m.specs[n].Chart
				}
			}
			r.Report = m.observed
		default:
			e = errors.New("unknown method")
		}
		if e == nil && (method == "Action" || method == "Verify") {
			r.State, _ = json.Marshal(m.st)
		}
		return r, e
	}
}

// Refuse to start a multi-release change with missing offline prerequisites.
// Kubelet advertises a bounded inventory, so a missing entry fails closed.
func (m *manager) preflight() error {
	ctx := context.Background()
	nodes, e := m.client.CoreV1().Nodes().List(ctx, meta.ListOptions{})
	if e != nil || len(nodes.Items) == 0 {
		return errors.New("cannot inspect node image inventory")
	}
	for _, step := range m.steps {
		op, n, _ := strings.Cut(step, "/")
		ch := m.charts[n]
		vals := m.specs[n].Values
		report := m.reports[n]
		if op == "rollback" {
			v, _ := strconv.Atoi(m.req.Version)
			r, e := m.cfg.Releases.Get(n, v)
			if e != nil {
				return e
			}
			ch = r.Chart
			vals = r.Config
			if m.catalog != nil {
				report = summary{}
				if err := report.inspect([]byte(r.Manifest), nil); err != nil {
					return err
				}
				for _, hook := range r.Hooks {
					if err := report.inspect([]byte(hook.Manifest), nil); err != nil {
						return err
					}
				}
			}
		}
		for _, ref := range report.PullSecrets {
			if slices.Contains(report.Kinds, "Secret/"+ref) {
				continue
			}
			if _, err := m.client.CoreV1().Secrets(m.opts.Namespace).Get(ctx, ref, meta.GetOptions{}); err != nil {
				return fmt.Errorf("%s: missing image pull Secret %s", n, ref)
			}
		}
		for _, ref := range report.Secrets {
			if slices.Contains(report.Kinds, "Secret/"+ref) {
				continue
			}
			secret, e := m.client.CoreV1().Secrets(m.opts.Namespace).Get(ctx, ref, meta.GetOptions{})
			if e != nil || len(secret.Data["tls.crt"]) == 0 || len(secret.Data["tls.key"]) == 0 {
				return fmt.Errorf("%s: missing TLS Secret %s", n, ref)
			}
		}
		if ref, ok := vals["existingSecret"].(string); ok && m.catalog == nil {
			secret, e := m.client.CoreV1().Secrets(m.opts.Namespace).Get(ctx, ref, meta.GetOptions{})
			if e != nil || len(secret.Data["password"]) == 0 {
				return fmt.Errorf("%s: missing password in referenced Secret", n)
			}
		}
		if m.catalog == nil {
			tag, _ := ch.Values["image"].(string)
			report.Images = []string{tag}
		}
		for _, tag := range report.Images {
			eligible := 0
			for _, node := range nodes.Items {
				if node.Spec.Unschedulable {
					continue
				}
				blocked := false
				for _, t := range node.Spec.Taints {
					if t.Effect == "NoSchedule" || t.Effect == "NoExecute" {
						blocked = true
					}
				}
				if blocked {
					continue
				}
				eligible++
				found := false
				for _, img := range node.Status.Images {
					if slices.ContainsFunc(img.Names, func(x string) bool { return Canonical(x) == Canonical(tag) }) {
						found = true
						break
					}
				}
				if !found {
					return fmt.Errorf("%s: %s not advertised on %s, check containerd and kubelet inventory", n, tag, node.Name)
				}
			}
			if eligible == 0 {
				return errors.New("no schedulable untainted nodes")
			}
		}
	}
	return nil
}
