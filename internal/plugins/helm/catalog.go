package helm

import (
	"bytes"
	"easydeploy/internal/artifact"
	"easydeploy/pkg/plugin"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/registry"
	"helm.sh/helm/v3/pkg/release"
	"sigs.k8s.io/yaml"
)

type entry struct {
	Reference, Name, Version, SHA256 string
	Images                           []string
}

type catalog map[string]entry

// Prepare uses the same validation and rendering path as the offline plugin.
// Only Chart archives and the image inventory leave the preparation host.
func Prepare(file, dir string) ([]string, error) {
	data, e := os.ReadFile(file)
	if e != nil {
		return nil, e
	}
	m := manager{source: filepath.Dir(file), dest: dir}
	if e = m.validate(plugin.Request{Deployment: data, Operation: "validate"}); e != nil {
		return nil, e
	}
	data, e = json.MarshalIndent(m.catalog, "", "  ")
	if e != nil {
		return nil, e
	}
	images := map[string]bool{}
	for _, item := range m.catalog {
		for _, tag := range item.Images {
			images[tag] = true
		}
	}
	return sortedKeys(images), artifact.WriteNew(filepath.Join(dir, "charts.json"), data)
}

func (m *manager) acquire(s spec) ([]byte, error) {
	if strings.HasPrefix(s.Chart, "oci://") {
		if s.Version == "" || len(s.SHA256) != 64 {
			return nil, errors.New("OCI requires version and chart archive sha256")
		}
		c, e := registry.NewClient()
		if e != nil {
			return nil, e
		}
		r, e := c.Pull(strings.TrimPrefix(s.Chart, "oci://") + ":" + s.Version)
		if e != nil {
			return nil, e
		}
		return r.Chart.Data, nil
	}
	path := s.Chart
	if !filepath.IsAbs(path) {
		path = filepath.Join(m.source, path)
	}
	return os.ReadFile(path)
}

func (m *manager) custom(s spec) error {
	name := s.Name
	file := "chart-" + name + ".tgz"
	var data []byte
	var err error
	if m.dest != "" {
		data, err = m.acquire(s)
	} else {
		data, err = os.ReadFile(m.req.Assets[file])
	}
	if err != nil {
		return err
	}
	hash := artifact.Sum(data)
	if s.SHA256 != "" && hash != s.SHA256 {
		return errors.New("chart checksum mismatch")
	}
	ch, err := loader.LoadArchive(bytes.NewReader(data))
	if err != nil {
		return err
	}
	if s.Version != "" && s.Version != ch.Metadata.Version {
		return errors.New("chart version mismatch")
	}
	if old := m.st.Charts[name]; old != "" && old != ch.Name() {
		return errors.New("chart identity changed")
	}
	lock := entry{Reference: digest(s.Chart), Name: ch.Name(), Version: ch.Metadata.Version, SHA256: hash}
	if m.dest == "" {
		signed := m.catalog[name]
		if signed.Reference != lock.Reference || signed.Name != lock.Name || signed.Version != lock.Version || signed.SHA256 != hash {
			return errors.New("release does not match signed chart catalog")
		}
	}
	if len(s.ValuesFiles) > 0 {
		dir := m.req.DeploymentDir
		if m.dest != "" {
			dir = m.source
		}
		root, e := os.OpenRoot(dir)
		if e != nil {
			return e
		}
		defer root.Close()
		var layers []map[string]any
		for _, f := range s.ValuesFiles {
			raw, e := root.ReadFile(f)
			if e != nil {
				return e
			}
			var layer map[string]any
			if yaml.UnmarshalStrict(raw, &layer) != nil {
				return fmt.Errorf("invalid values file %s", f)
			}
			layers = append(layers, layer)
		}
		s.Values = merge(append(layers, s.Values)...)
	}
	vals, extra, err := resolve(m.opts, s, ch)
	if err != nil {
		return err
	}
	s.Values = vals
	s.Chart = ch.Name()
	report, err := preview(ch, s, m.opts.Namespace, extra)
	if err != nil {
		return err
	}
	if err = checkNative(m.opts, s, report); err != nil {
		return err
	}
	for _, host := range report.Hosts {
		for other, r := range m.reports {
			if slices.Contains(r.Hosts, host) {
				return fmt.Errorf("ingress host %s already used by %s", host, other)
			}
		}
	}
	if m.dest != "" {
		if err = artifact.WriteNew(filepath.Join(m.dest, file), data); err != nil {
			return err
		}
		lock.Images = report.Images
		m.catalog[name] = lock
	} else {
		for _, tag := range report.Images {
			if !slices.Contains(m.catalog[name].Images, tag) || m.req.Assets[ImageKey(tag)+".tar"] == "" {
				return fmt.Errorf("image %s missing from signed release", tag)
			}
		}
		ch, err = loader.LoadArchive(bytes.NewReader(data))
		if err != nil {
			return err
		}
	}
	m.specs[name] = s
	m.charts[name] = ch
	m.reports[name] = report
	m.renderers[name] = renderer{extra: extra, allowed: report.Images, routes: report.Ingresses}
	m.labels[name] = map[string]string{"ed-owner": m.st.Owner[:48], "ed-template": digest([]any{hash, extra})[:48]}
	return nil
}

func ImageKey(tag string) string { return "image-" + artifact.Sum([]byte(tag))[:24] }

func (m *manager) owned(n string, r *release.Release) bool {
	if r == nil || r.Chart == nil || r.Chart.Name() != m.specs[n].Chart {
		return false
	}
	if m.catalog != nil {
		return r.Labels["ed-owner"] == m.labels[n]["ed-owner"]
	}
	return r.Config["edOwner"] == m.st.Owner
}

func Canonical(tag string) string {
	tag = strings.TrimPrefix(tag, "docker.io/")
	if !strings.Contains(tag, "/") {
		return "docker.io/library/" + tag
	}
	first, _, _ := strings.Cut(tag, "/")
	if !strings.ContainsAny(first, ".:") && first != "localhost" {
		return "docker.io/" + tag
	}
	return tag
}
