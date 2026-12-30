package helm

import (
	"bytes"
	"easydeploy/pkg/plugin"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
)

func TestSharedIngress(t *testing.T) {
	defaults := map[string]any{"ingress": map[string]any{"enabled": false}}
	ch := &chart.Chart{Values: map[string]any{"prometheus": defaults, "alertmanager": defaults}}
	o := options{Global: map[string]any{"storageClass": "fast", "imageRegistry": "mirror.test", "imagePullSecrets": []any{"pull"}, "ingress": map[string]any{
		"domain": "lab.test", "enabled": true, "ingressClassName": "nginx", "annotations": map[string]any{"a": "one", "b": "two"},
		"tls": map[string]any{"enabled": true, "secretName": "wildcard"},
	}}}
	before := digest(o)
	s := spec{Name: "mon", Ingresses: map[string]map[string]any{"prometheus.ingress": {"annotations": map[string]any{"a": "new"}}, "alertmanager.ingress": {"enabled": false}},
		Values: map[string]any{"global": map[string]any{"imageRegistry": "other.test"}, "prometheus": map[string]any{"ingress": map[string]any{"hostname": "metrics.lab.test"}}}}
	vals, extras, e := resolve(o, s, ch)
	if e != nil || len(extras) != 0 || digest(o) != before {
		t.Fatal(e, extras)
	}
	g := obj(vals["global"])
	if g["defaultStorageClass"] != "fast" || g["imageRegistry"] != "other.test" || g["ingress"] != nil || len(array(g["imagePullSecrets"])) != 1 {
		t.Fatal(g)
	}
	a, _ := at(vals, "alertmanager.ingress")
	p, _ := at(vals, "prometheus.ingress")
	if a["enabled"] != false || p["ingressClassName"] != "nginx" || obj(p["annotations"])["a"] != "new" || obj(p["annotations"])["b"] != "two" {
		t.Fatal(vals)
	}
	tls := obj(array(p["extraTls"])[0])
	if tls["secretName"] != "wildcard" || array(tls["hosts"])[0] != "metrics.lab.test" {
		t.Fatal(tls)
	}
	s.Values = vals
	if err := checkNative(o, s, summary{}); err == nil {
		t.Fatal("ignored native ingress")
	}
	report := summary{Ingresses: []endpoint{{Host: "metrics.lab.test", Class: "nginx", Secret: "wrong"}}}
	if err := checkNative(o, s, report); err == nil {
		t.Fatal("ignored certificate override")
	}
	report.Ingresses[0].Secret = "wildcard"
	if err := checkNative(o, s, report); err != nil {
		t.Fatal(err)
	}
	s.Ingresses = map[string]map[string]any{"bad": {}}
	if _, _, err := resolve(o, s, ch); err == nil {
		t.Fatal("accepted unknown endpoint")
	}
}

func TestOfflineRenderer(t *testing.T) {
	raw := `apiVersion: apps/v1
kind: Deployment
metadata: {name: app}
spec:
  template:
    spec:
      initContainers: [{name: init, image: "busybox:1"}]
      containers: [{name: app, image: "app:2", imagePullPolicy: Always}]
---
apiVersion: v1
kind: ConfigMap
metadata: {name: demo}
data: {image: "ignore:1"}
`
	p := renderer{allowed: []string{"app:2", "busybox:1"}}
	b, e := p.Run(bytes.NewBufferString(raw))
	if e != nil || strings.Count(b.String(), "imagePullPolicy: Never") != 2 || !strings.Contains(b.String(), "ignore:1") {
		t.Fatal(e, b)
	}
	p.allowed = p.allowed[:1]
	if _, err := p.Run(bytes.NewBufferString(raw)); err == nil {
		t.Fatal("unlocked init image")
	}
}

func TestPrepareThenOffline(t *testing.T) {
	src, out := t.TempDir(), t.TempDir()
	ch := &chart.Chart{Metadata: &chart.Metadata{Name: "other", Version: "1.0.0", APIVersion: "v2"},
		Schema: []byte(`{"type":"object","additionalProperties":false,"properties":{"tag":{"type":"string"}}}`),
		Templates: []*chart.File{{Name: "templates/pod.yaml", Data: []byte(`apiVersion: v1
kind: Pod
metadata: {name: app}
spec:
  containers: [{name: main, image: "app:{{ .Values.tag }}"}]
`)}}}
	path, e := chartutil.Save(ch, src)
	if e != nil {
		t.Fatal(e)
	}
	raw := `apiVersion: easydeploy.io/v1alpha1
kind: Deployment
metadata: {name: demo}
spec:
  nodes: [{name: control, address: localhost, transport: local}]
  components:
    - name: middleware
      type: helm
      method: helm
      nodes: [control]
      config:
        namespace: apps
        provider: generic
        global: {imageRegistry: unused, ingress: {enabled: true, domain: lab.test}}
        releases:
          - name: app
            chart: other-1.0.0.tgz
            ingress: {service: app, port: 80}
            valuesFiles: [vars.yaml]
`
	file := filepath.Join(src, "site.yaml")
	write := func(name, value string) {
		t.Helper()
		if e := os.WriteFile(name, []byte(value), 0600); e != nil {
			t.Fatal(e)
		}
	}
	write(file, raw)
	write(filepath.Join(src, "vars.yaml"), "tag: v1")
	images, e := Prepare(file, out)
	if e != nil || !slices.Equal(images, []string{"app:v1"}) {
		t.Fatal(images, e)
	}
	if e = os.Remove(path); e != nil {
		t.Fatal(e)
	}
	req := plugin.Request{Operation: "render", Deployment: []byte(raw), DeploymentDir: src, Assets: map[string]string{
		"charts.json": filepath.Join(out, "charts.json"), "chart-app.tgz": filepath.Join(out, "chart-app.tgz"), ImageKey("app:v1") + ".tar": "verified"}}
	m := new(manager)
	if e = m.validate(req); e != nil {
		t.Fatal(e)
	}
	if !slices.Equal(m.reports["app"].Hosts, []string{"app.lab.test"}) {
		t.Fatal(m.reports)
	}
	b, e := m.renderers["app"].Run(bytes.NewBufferString("kind: Service\nmetadata: {name: app}\n"))
	if e != nil || !strings.Contains(b.String(), "host: app.lab.test") {
		t.Fatal(e, b)
	}
	write(filepath.Join(src, "vars.yaml"), "tag: v2")
	if e = new(manager).validate(req); e == nil || !strings.Contains(e.Error(), "missing from signed release") {
		t.Fatal(e)
	}
	write(filepath.Join(src, "vars.yaml"), "tag: v1")
	write(req.Assets["chart-app.tgz"], "tamper")
	if e = new(manager).validate(req); e == nil {
		t.Fatal("corrupt chart accepted")
	}
}
