package helm

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"helm.sh/helm/v3/pkg/chart"
	"k8s.io/apimachinery/pkg/util/validation"
)

type ingress struct {
	Enabled                                       *bool
	Domain, Hostname, IngressClassName, ClassName string
	Annotations                                   map[string]string
	TLS                                           struct {
		Enabled    *bool
		SecretName string
	}
	Service string
	Port    int
}

type spec struct {
	ValuesFiles                            []string
	Name, Chart, Provider, Version, SHA256 string
	DependsOn                              []string
	Values                                 map[string]any
	Ingress                                map[string]any
	Ingresses                              map[string]map[string]any
}
type options struct {
	Kubeconfig, Namespace, Provider string
	TimeoutSeconds                  int
	Global                          map[string]any
	Releases                        []spec
}

func decode(v any, dst any) error {
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	return d.Decode(dst)
}

// Copy maps before recursive overlay. Lists replace, false and zero are explicit.
func merge(layers ...map[string]any) map[string]any {
	out := map[string]any{}
	for _, layer := range layers {
		for k, v := range layer {
			if obj, ok := v.(map[string]any); ok {
				prev, _ := out[k].(map[string]any)
				v = merge(prev, obj)
			}
			out[k] = v
		}
	}
	return out
}

func at(values map[string]any, key string) (map[string]any, bool) {
	for _, k := range strings.Split(key, ".") {
		next, ok := values[k].(map[string]any)
		if !ok {
			return nil, false
		}
		values = next
	}
	return values, true
}

func put(values map[string]any, key string, data map[string]any) error {
	for _, k := range strings.Split(key, ".") {
		if k == "" {
			return errors.New("empty ingress path")
		}
		if _, ok := values[k]; !ok {
			values[k] = map[string]any{}
		}
		next, ok := values[k].(map[string]any)
		if !ok {
			return fmt.Errorf("invalid ingress values at %s", key)
		}
		values = next
	}
	for k, v := range data {
		values[k] = v
	}
	return nil
}

// Resolve common settings once, for both preparation and deployment.
// A generic endpoint is appended by the Helm post-renderer and follows its release.
func resolve(o options, s spec, ch *chart.Chart) (map[string]any, []map[string]any, error) {
	provider := s.Provider
	if provider == "" {
		provider = o.Provider
	}
	if provider == "" {
		provider = "bitnami"
	}
	if provider != "generic" && provider != "bitnami" {
		return nil, nil, errors.New("unknown helm provider")
	}
	vals := map[string]any{}
	global := merge(o.Global)
	common, ok := global["ingress"].(map[string]any)
	if !ok && global["ingress"] != nil {
		return nil, nil, errors.New("global.ingress must be a mapping")
	}
	common = merge(common)
	if common["domain"] == nil && global["domain"] != nil {
		common["domain"] = global["domain"]
	}
	delete(global, "domain")
	delete(global, "ingress")
	if _, declared := at(ch.Values, "global"); provider == "bitnami" || declared {
		if provider == "bitnami" && global["defaultStorageClass"] == nil && global["storageClass"] != nil {
			global["defaultStorageClass"] = global["storageClass"]
			delete(global, "storageClass")
		}
		if len(global) > 0 {
			vals["global"] = global
		}
	}
	paths := s.Ingresses
	if len(paths) > 0 && s.Ingress != nil {
		return nil, nil, errors.New("choose ingress or ingresses")
	}
	if len(paths) == 0 {
		if provider == "generic" && s.Ingress == nil {
			return merge(vals, s.Values), nil, nil
		}
		if _, exists := at(ch.Values, "ingress"); provider == "bitnami" && !exists && s.Ingress == nil {
			return merge(vals, s.Values), nil, nil
		}
		paths = map[string]map[string]any{"ingress": s.Ingress}
	}
	var extras []map[string]any
	for _, key := range sortedKeys(paths) {
		local := paths[key]
		var i ingress
		if err := decode(merge(common, local), &i); err != nil {
			return nil, nil, err
		}
		native := provider == "bitnami" && i.Service == ""
		if i.Enabled == nil && local != nil {
			enabled := true
			i.Enabled = &enabled
		}
		host := i.Hostname
		if native {
			if _, exists := at(ch.Values, key); !exists {
				return nil, nil, fmt.Errorf("chart has no %s", key)
			}
			overrides, _ := at(s.Values, key)
			if enabled, ok := overrides["enabled"].(bool); ok && i.Enabled != nil {
				i.Enabled = &enabled
			}
			if override, ok := overrides["hostname"].(string); ok {
				host = override
			}
		}
		if i.Enabled == nil {
			continue
		}
		if !*i.Enabled {
			if native {
				if err := put(vals, key, map[string]any{"enabled": false}); err != nil {
					return nil, nil, err
				}
			}
			continue
		}
		if host == "" && i.Domain != "" {
			prefix := s.Name
			if key != "ingress" {
				prefix = strings.ReplaceAll(strings.TrimSuffix(key, ".ingress"), ".", "-")
			}
			host = prefix + "." + i.Domain
		}
		if len(validation.IsDNS1123Subdomain(host)) != 0 {
			return nil, nil, fmt.Errorf("invalid ingress hostname %q", host)
		}
		class := i.IngressClassName
		if class == "" {
			class = i.ClassName
		}
		if class != "" && len(validation.IsDNS1123Subdomain(class)) > 0 {
			return nil, nil, errors.New("invalid ingress class")
		}
		enabled := i.TLS.Enabled != nil && *i.TLS.Enabled
		tls := []any{}
		if enabled {
			if len(validation.IsDNS1123Subdomain(i.TLS.SecretName)) != 0 {
				return nil, nil, errors.New("TLS requires a valid secretName")
			}
			tls = append(tls, map[string]any{"hosts": []any{host}, "secretName": i.TLS.SecretName})
		}
		if native {
			// Avoid the chart-specific, auto-generated <host>-tls secret.
			v := map[string]any{"enabled": true, "hostname": host}
			if class != "" {
				v["ingressClassName"] = class
			}
			if i.TLS.Enabled != nil {
				v["tls"] = false
				v["extraTls"] = tls
			}
			if len(i.Annotations) > 0 {
				ann := map[string]any{}
				for k, x := range i.Annotations {
					ann[k] = x
				}
				v["annotations"] = ann
			}
			if err := put(vals, key, v); err != nil {
				return nil, nil, err
			}
			continue
		}
		if len(validation.IsDNS1035Label(i.Service)) > 0 || i.Port < 1 || i.Port > 65535 {
			return nil, nil, errors.New("generic ingress requires service and numeric port")
		}
		service := map[string]any{"name": i.Service, "port": map[string]any{"number": i.Port}}
		route := map[string]any{"path": "/", "pathType": "Prefix", "backend": map[string]any{"service": service}}
		rule := map[string]any{"host": host, "http": map[string]any{"paths": []any{route}}}
		body := map[string]any{"rules": []any{rule}}
		if class != "" {
			body["ingressClassName"] = class
		}
		if enabled {
			body["tls"] = tls
		}
		name := s.Name
		if key != "ingress" {
			name += "-" + strings.ReplaceAll(key, ".", "-")
		}
		if !label.MatchString(name) {
			return nil, nil, errors.New("invalid ingress name")
		}
		extras = append(extras, map[string]any{"apiVersion": "networking.k8s.io/v1", "kind": "Ingress", "metadata": map[string]any{"name": name, "namespace": o.Namespace, "annotations": i.Annotations}, "spec": body})
	}
	return merge(vals, s.Values), extras, nil
}

// Check the rendered contract. A chart with incompatible values must not silently
// expose a default domain or omit a requested TLS certificate.
func checkNative(o options, s spec, r summary) error {
	if s.Provider == "generic" || s.Provider == "" && o.Provider == "generic" {
		return nil
	}
	paths := s.Ingresses
	if len(paths) == 0 {
		paths = map[string]map[string]any{"ingress": s.Ingress}
	}
	for key, local := range paths {
		if local["service"] != nil {
			continue
		}
		v, _ := at(s.Values, key)
		host, _ := v["hostname"].(string)
		if v["enabled"] != true || host == "" {
			continue
		}
		class, _ := v["ingressClassName"].(string)
		var secret string
		for _, t := range array(v["extraTls"]) {
			for _, h := range array(obj(t)["hosts"]) {
				if h == host {
					secret, _ = obj(t)["secretName"].(string)
				}
			}
		}
		found := false
		for _, route := range r.Ingresses {
			if route.Host == host && (class == "" || class == route.Class) && (secret == "" || secret == route.Secret) {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("chart did not render requested %s for %s, check hostname, class and extraTls", key, host)
		}
	}
	return nil
}
