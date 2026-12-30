package helm

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"sort"
	"strings"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	kyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/yaml"
)

func sortedKeys[T any](m map[string]T) []string { return slices.Sorted(maps.Keys(m)) }

type endpoint struct {
	Host   string `json:"host"`
	Class  string `json:"class,omitempty"`
	Secret string `json:"secret,omitempty"`
}

type summary struct {
	Ingresses   []endpoint `json:"ingresses,omitempty"`
	PullSecrets []string   `json:"imagePullSecrets,omitempty"`
	Images      []string   `json:"images"`
	Hosts       []string   `json:"hosts"`
	Secrets     []string   `json:"tlsSecrets"`
	Kinds       []string   `json:"resources"`
}

type renderer struct {
	extra   []map[string]any
	allowed []string
	routes  []endpoint
}

func (p renderer) Run(in *bytes.Buffer) (*bytes.Buffer, error) {
	var out bytes.Buffer
	var s summary
	if err := s.inspect(in.Bytes(), &out); err != nil {
		return nil, err
	}
	for _, doc := range p.extra {
		b, _ := json.Marshal(doc)
		if err := s.inspect(b, &out); err != nil {
			return nil, err
		}
	}
	for _, image := range s.Images {
		if !slices.Contains(p.allowed, image) {
			return nil, fmt.Errorf("unlocked image %s", image)
		}
	}
	if !slices.Equal(normalizeRoutes(s.Ingresses), p.routes) {
		return nil, errors.New("Ingress host, class or TLS secret differs from preview")
	}
	return &out, nil
}

func normalizeRoutes(v []endpoint) []endpoint {
	slices.SortFunc(v, func(a, b endpoint) int { return strings.Compare(a.Host, b.Host) })
	return v
}

// Only workload image fields are touched. Do not rewrite arbitrary ConfigMap data.
func (s *summary) containers(v any, hook bool) error {
	switch x := v.(type) {
	case []any:
		for _, a := range x {
			if e := s.containers(a, hook); e != nil {
				return e
			}
		}
	case map[string]any:
		for k, a := range x {
			if k == "imagePullSecrets" {
				for _, ref := range array(a) {
					if name, ok := obj(ref)["name"].(string); ok && name != "" && !slices.Contains(s.PullSecrets, name) {
						s.PullSecrets = append(s.PullSecrets, name)
					}
				}
			} else if k == "containers" || k == "initContainers" || k == "ephemeralContainers" {
				list, _ := a.([]any)
				for _, c := range list {
					item, _ := c.(map[string]any)
					image, _ := item["image"].(string)
					if strings.LastIndex(image, ":") <= strings.LastIndex(image, "/") || strings.HasSuffix(image, ":") || strings.ContainsAny(image, " \t\r\n@") || strings.HasPrefix(image, "-") {
						return fmt.Errorf("expected tagged image, got %q", image)
					}
					if !slices.Contains(s.Images, image) {
						s.Images = append(s.Images, image)
					}
					if hook && item["imagePullPolicy"] != "Never" {
						return errors.New("offline hook images require imagePullPolicy Never")
					}
					item["imagePullPolicy"] = "Never"
				}
			} else if e := s.containers(a, hook); e != nil {
				return e
			}
		}
	}
	return nil
}
func obj(x any) map[string]any { m, _ := x.(map[string]any); return m }
func array(x any) []any        { a, _ := x.([]any); return a }
func (s *summary) inspect(raw []byte, out *bytes.Buffer) error {
	dec := kyaml.NewYAMLOrJSONDecoder(bytes.NewReader(raw), 4096)
	for {
		var doc map[string]any
		e := dec.Decode(&doc)
		if e == io.EOF {
			return nil
		}
		if e != nil {
			return fmt.Errorf("invalid Helm document: %w", e)
		}
		if len(doc) == 0 {
			continue
		}
		md := obj(doc["metadata"])
		hook, _ := obj(md["annotations"])["helm.sh/hook"].(string)
		if hook == "test" || hook == "test-success" {
			continue
		}
		kind, _ := doc["kind"].(string)
		if kind == "" {
			return errors.New("missing Kubernetes kind")
		}
		s.Kinds = append(s.Kinds, fmt.Sprint(kind, "/", md["name"]))
		if kind == "Ingress" {
			sp := obj(doc["spec"])
			tls := map[string]string{}
			for _, t := range array(sp["tls"]) {
				if name, ok := obj(t)["secretName"].(string); ok && name != "" {
					s.Secrets = append(s.Secrets, name)
					for _, h := range array(obj(t)["hosts"]) {
						if host, ok := h.(string); ok {
							tls[host] = name
						}
					}
				}
			}
			class, _ := sp["ingressClassName"].(string)
			if class == "" {
				class, _ = obj(md["annotations"])["kubernetes.io/ingress.class"].(string)
			}
			for _, rule := range array(sp["rules"]) {
				if host, ok := obj(rule)["host"].(string); ok && host != "" {
					s.Hosts = append(s.Hosts, host)
					s.Ingresses = append(s.Ingresses, endpoint{host, class, tls[host]})
				}
			}
		}
		if e := s.containers(doc["spec"], hook != ""); e != nil {
			return e
		}
		if out != nil {
			// Helm stores the rendered objects, including the shared Ingress, in the revision.
			b, e := yaml.Marshal(doc)
			if e != nil {
				return e
			}
			out.WriteString("---\n")
			out.Write(b)
		}
	}
}

// Render a copy: Helm dependency evaluation mutates chart defaults and subcharts.
func preview(ch *chart.Chart, s spec, namespace string, extra []map[string]any) (summary, error) {
	var result summary
	if e := action.CheckDependencies(ch, ch.Metadata.Dependencies); e != nil {
		return result, e
	}
	vals := merge(s.Values)
	if e := chartutil.ProcessDependenciesWithMerge(ch, vals); e != nil {
		return result, e
	}
	values, e := chartutil.ToRenderValues(ch, vals, chartutil.ReleaseOptions{Name: s.Name, Namespace: namespace, Revision: 1, IsInstall: true}, nil)
	if e != nil {
		return result, e
	}
	manifests, e := engine.Render(ch, values)
	if e != nil {
		return result, e
	}
	for _, name := range sortedKeys(manifests) {
		if strings.HasSuffix(name, "NOTES.txt") {
			continue
		}
		if e = result.inspect([]byte(manifests[name]), nil); e != nil {
			return result, fmt.Errorf("%s: %w", name, e)
		}
	}
	for _, v := range extra {
		b, _ := json.Marshal(v)
		if e = result.inspect(b, nil); e != nil {
			return result, e
		}
	}
	normalizeRoutes(result.Ingresses)
	sort.Strings(result.PullSecrets)
	sort.Strings(result.Images)
	sort.Strings(result.Hosts)
	sort.Strings(result.Secrets)
	sort.Strings(result.Kinds)
	return result, nil
}
