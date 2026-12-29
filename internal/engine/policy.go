package engine

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"easydeploy/internal/config"
	"easydeploy/internal/resource"
	"easydeploy/pkg/api"
)

func matches(s config.Selector, node string, f api.Facts) bool {
	return (s.Node == "" || s.Node == node) && (s.OS == "" || strings.EqualFold(s.OS, f.OS)) && (s.Arch == "" || s.Arch == f.Arch)
}
func checkRuntime(f api.Facts) error {
	c := f.Capabilities
	version, _ := strconv.Atoi(c["systemdVersion"].Value)
	var missing []string
	if c["init"].Value != "systemd" || version < 240 {
		missing = append(missing, "systemd >= 240")
	}
	for _, k := range []string{"glibc234", "libsystemd.so.0", "libssl.so.3", "libcrypto.so.3"} {
		if c[k].Value != "present" {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%s %s/%s: Valkey missing or unknown runtime: %s", f.OS, f.Version, f.Arch, strings.Join(missing, ", "))
	}
	return nil
}

// Install prerequisites before local services. Release references only after
// those services stop, without requiring an unavailable package or time source.
func policies(d config.Deployment, facts map[string]api.Facts, owner string, files map[string]string, remove bool) ([]resource.Spec, error) {
	var out []resource.Spec
	for _, node := range d.Nodes {
		n := node.Name
		f := facts[n]
		members := map[string]bool{"": true}
		for _, c := range d.Components {
			if !slices.Contains(c.Nodes, n) {
				continue
			}
			members[c.Name] = true
			if !remove && c.Type == "valkey" {
				if e := checkRuntime(f); e != nil {
					return nil, fmt.Errorf("%s: %w", n, e)
				}
			}
		}
		groups := map[string][]resource.Claim{}
		for _, r := range d.Tuning {
			if members[r.Component] && matches(r.Selector, n, f) {
				groups[r.Key] = append(groups[r.Key], r.Claim)
			}
		}
		var deps []string
		if remove {
			for _, s := range d.Resources {
				if s.Node == n && s.Type == "daemon" {
					deps = append(deps, s.ID)
				}
			}
		}
		for key, claims := range groups {
			t := &resource.Tuning{Key: key, Owner: owner, Claims: claims, Remove: remove}
			out = append(out, resource.Spec{ID: "sysctl." + n + "." + key, Node: n, Type: "sysctl", Tuning: t, Depends: slices.Clone(deps)})
		}
		if remove {
			continue
		}
		var previous string
		for _, req := range d.Platform {
			if !matches(req.Selector, n, f) {
				continue
			}
			p := req.Platform
			if p.Kind == "deb" || p.Kind == "rpm" {
				if f.Capabilities["packageDB"].Value != p.Kind {
					return nil, fmt.Errorf("%s: unsupported package format %s", n, p.Kind)
				}
				p.Hash = files[p.Artifact]
				if p.Hash == "" {
					return nil, fmt.Errorf("%s: missing signed artifact %s", n, p.Artifact)
				}
			}
			s := resource.Spec{ID: "platform." + n + "." + req.ID, Node: n, Type: "platform", Platform: &p}
			if previous != "" {
				s.Depends = []string{previous}
			}
			previous = s.ID
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b resource.Spec) int { return strings.Compare(a.ID, b.ID) })
	return out, nil
}
