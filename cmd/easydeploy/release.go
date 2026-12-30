package main

import (
	"archive/tar"
	"crypto/ed25519"
	"crypto/sha256"
	"debug/buildinfo"
	"easydeploy/internal/artifact"
	"easydeploy/pkg/api"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/spf13/cobra"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type componentPin struct{ Version, Source, Targets, Manifest, Trust string }
type entry struct {
	Path, SHA256 string
	Size         int64
}
type inventory struct {
	Format, Version, Base string
	Components            map[string]componentPin
	Files                 []entry
}

const lockFile = "release.lock.json"
const sigFile = "release.sig"

func readLock(data, sig, key []byte) (inventory, error) {
	var l inventory
	if len(key) != ed25519.PublicKeySize || !ed25519.Verify(key, data, sig) || json.Unmarshal(data, &l) != nil || l.Format != "easydeploy/v1" || len(l.Files) == 0 {
		return l, errors.New("invalid release signature or lock")
	}
	prev := ""
	for _, f := range l.Files {
		if !filepath.IsLocal(f.Path) || filepath.Clean(f.Path) != f.Path || f.Path <= prev || f.Size < 0 || len(f.SHA256) != 64 {
			return l, errors.New("invalid inventory")
		}
		prev = f.Path
	}
	return l, nil
}
func inventoryAt(dir string, key []byte) (inventory, string, error) {
	data, e := os.ReadFile(filepath.Join(dir, lockFile))
	if e != nil {
		return inventory{}, "", e
	}
	sig, e := os.ReadFile(filepath.Join(dir, sigFile))
	if e != nil {
		return inventory{}, "", e
	}
	l, e := readLock(data, sig, key)
	return l, artifact.Sum(data), e
}
func copyChecked(dst io.Writer, src io.Reader, f entry) error {
	h := sha256.New()
	n, e := io.Copy(io.MultiWriter(dst, h), src)
	if e != nil || n != f.Size || fmt.Sprintf("%x", h.Sum(nil)) != f.SHA256 {
		return fmt.Errorf("corrupt release file %s", f.Path)
	}
	return nil
}
func fromFile(dst io.Writer, path string, f entry) error {
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() {
		return fmt.Errorf("missing release file %s", f.Path)
	}
	r, e := os.Open(path)
	if e != nil {
		return e
	}
	defer r.Close()
	return copyChecked(dst, r, f)
}
func releaseVerify(dir string, key []byte) error {
	l, h, e := inventoryAt(dir, key)
	if e != nil {
		return e
	}
	expected := map[string]bool{lockFile: true, sigFile: true}
	for _, f := range l.Files {
		if e = fromFile(io.Discard, filepath.Join(dir, f.Path), f); e != nil {
			return e
		}
		expected[f.Path] = true
	}
	if e = filepath.WalkDir(dir, func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(dir, path)
		if !expected[rel] || !d.Type().IsRegular() {
			return errors.New("unexpected file or link in release")
		}
		return nil
	}); e != nil {
		return e
	}
	fmt.Println("verified", l.Version, h, len(l.Files), "files")
	return nil
}
func sources(root, components string, localKey ed25519.PublicKey, controllers []string) (inventory, error) {
	l := inventory{Format: "easydeploy/v1", Version: api.Version, Components: map[string]componentPin{}}
	data, e := os.ReadFile(filepath.Join(root, "release/components.lock.json"))
	if e != nil {
		return l, e
	}
	pins := map[string]componentPin{}
	if e = json.Unmarshal(data, &pins); e != nil {
		return l, e
	}
	reviewed := map[string]string{}
	guide, e := os.ReadFile(filepath.Join(root, "release/reviewed.json"))
	if e != nil || json.Unmarshal(guide, &reviewed) != nil {
		return l, errors.New("missing reviewed template hashes")
	}
	paths := strings.Fields("docs/P8.md docs/P8-upgrade.md docs/P8-support.md docs/P8-plugin.md")
	if len(controllers) == 0 {
		controllers = []string{"easydeploy", "easydeploy-linux-amd64", "easydeploy-linux-arm64"}
	}
	for _, name := range controllers {
		paths = append(paths, "dist/"+name)
	}
	if reviewed["release/components.lock.json"] != artifact.Sum(data) {
		return l, errors.New("unreviewed component catalog")
	}
	if localKey == nil {
		paths = append(paths, "release/components.lock.json")
	}
	for _, n := range strings.Split(components, ",") {
		pin, ok := pins[n]
		if !ok || l.Components[n].Version != "" || !supportedComponent(n) {
			return l, fmt.Errorf("invalid component %s", n)
		}
		l.Components[n] = pin
		prefix := "dist/" + n
		pub, e := os.ReadFile(filepath.Join(root, prefix+".pub"))
		if localKey != nil {
			pin.Trust = artifact.Sum(localKey)
			pin.Source = "locally assembled from upstream"
		}
		if e != nil || artifact.Sum(pub) != pin.Trust {
			return l, fmt.Errorf("%s untrusted key", n)
		}
		b, e := artifact.Verify(filepath.Join(root, prefix+".edbundle"), filepath.Join(root, prefix+".pub"), "")
		if e == nil && localKey != nil {
			pin.Manifest = b.Digest
			if n == "kubernetes" {
				var versions []string
				for file := range b.Files {
					if version, ok := strings.CutPrefix(file, "kube-"); ok {
						v, arch, ok := strings.Cut(strings.TrimSuffix(version, ".tgz"), "-")
						if !ok || arch != "amd64" && arch != "arm64" || len(versions) > 0 && pin.Targets != arch {
							return l, fmt.Errorf("invalid Kubernetes artifact %s", file)
						}
						pin.Targets = arch
						versions = append(versions, v)
					}
				}
				if len(versions) == 0 {
					return l, errors.New("missing Kubernetes versions")
				}
				sort.Strings(versions)
				pin.Version = strings.Join(versions, ",")
			}
			l.Components[n] = pin
		}
		if e != nil || b.Digest != pin.Manifest {
			return l, fmt.Errorf("%s invalid or unpinned bundle", n)
		}
		paths = append(paths, prefix+".pub", prefix+".edbundle/manifest.json", prefix+".edbundle/manifest.sig")
		for _, sha := range b.Files {
			paths = append(paths, prefix+".edbundle/"+sha)
		}
		var examples string
		switch n {
		case "helm":
			examples = "helm"
			if b.Files["charts.json"] != "" {
				examples = "helm-bitnami"
				paths = append(paths, "docs/helm-charts.md")
			}
		case "mysql-8.4":
			examples = "mysql-standalone mysql-replication mysql-mgr mysql-external"
		case "kubernetes":
			examples = "kubernetes-single kubernetes-multi kubernetes-ha"
		case "valkey-9.2.2":
			examples = "valkey-standalone valkey-replication valkey-sentinel"
		}
		for _, name := range strings.Fields(examples) {
			paths = append(paths, "examples/"+name+".yaml")
		}
	}
	sort.Strings(paths)
	for i, path := range paths {
		if i > 0 && paths[i-1] == path {
			continue
		}
		file := filepath.Join(root, path)
		st, e := os.Lstat(file)
		if e != nil || !st.Mode().IsRegular() {
			return l, fmt.Errorf("missing input %s", path)
		}
		r, e := os.Open(file)
		if e != nil {
			return l, e
		}
		h := sha256.New()
		size, e := io.Copy(h, r)
		r.Close()
		if e != nil {
			return l, e
		}
		sum := fmt.Sprintf("%x", h.Sum(nil))
		if strings.HasPrefix(path, "docs/") || strings.HasPrefix(path, "examples/") || strings.HasPrefix(path, "release/") {
			if reviewed[path] != sum {
				return l, fmt.Errorf("unreviewed release input %s", path)
			}
		}
		if strings.HasPrefix(path, "dist/easydeploy") {
			info, err := buildinfo.ReadFile(file)
			if err != nil || info.Path != "easydeploy/cmd/easydeploy" {
				return l, fmt.Errorf("invalid controller %s", path)
			}
			settings := map[string]string{}
			for _, v := range info.Settings {
				settings[v.Key] = v.Value
			}
			platform := strings.TrimPrefix(path, "dist/easydeploy-")
			if path == "dist/easydeploy" {
				platform = "darwin-arm64"
			}
			if settings["GOOS"]+"-"+settings["GOARCH"] != platform {
				return l, fmt.Errorf("wrong platform for %s", path)
			}
		}
		l.Files = append(l.Files, entry{path, sum, size})
	}
	return l, nil
}
func supportedComponent(n string) bool {
	switch n {
	case "helm", "mysql-8.4", "kubernetes", "valkey-9.2.2":
		return true
	}
	return false
}
func blobs(l inventory) map[string]string {
	out := map[string]string{}
	for _, f := range l.Files {
		out[f.SHA256] = f.Path
	}
	return out
}
func pack(root, out, key, base, components string, local bool, controllers ...string) error {
	st, e := os.Lstat(key)
	if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() != 32 {
		return errors.New("private release signing seed required")
	}
	seed, e := os.ReadFile(key)
	if e != nil || len(seed) != 32 {
		return errors.New("bad seed")
	}
	priv := ed25519.NewKeyFromSeed(seed)
	var localKey ed25519.PublicKey
	if local {
		localKey = priv.Public().(ed25519.PublicKey)
	}
	l, e := sources(root, components, localKey, controllers)
	if e != nil {
		return e
	}
	have := map[string]string{}
	if base != "" {
		old, id, e := inventoryAt(base, priv.Public().(ed25519.PublicKey))
		if e != nil {
			return e
		}
		l.Base = id
		have = blobs(old)
	}
	raw, _ := json.MarshalIndent(l, "", "  ")
	f, e := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	done := false
	defer func() {
		f.Close()
		if !done {
			os.Remove(out)
		}
	}()
	tw := tar.NewWriter(f)
	write := func(name string, size int64) error {
		return tw.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: size})
	}
	for i, b := range [][]byte{raw, ed25519.Sign(priv, raw)} {
		if e = write([]string{lockFile, sigFile}[i], int64(len(b))); e != nil {
			return e
		}
		if _, e = tw.Write(b); e != nil {
			return e
		}
	}
	for _, item := range l.Files {
		if item.SHA256 == artifact.Sum(seed) {
			return errors.New("signing key in input")
		}
		if have[item.SHA256] != "" {
			continue
		}
		if e = write(item.SHA256, item.Size); e != nil {
			return e
		}
		if e = fromFile(tw, filepath.Join(root, item.Path), item); e != nil {
			return e
		}
		have[item.SHA256] = item.Path
	}
	if e = errors.Join(tw.Close(), f.Sync(), f.Close()); e != nil {
		return e
	}
	done = true
	fmt.Println(l.Version, artifact.Sum(raw), filepath.Base(out))
	return nil
}
func expand(src, dst string, key []byte, base string) error {
	if _, e := os.Lstat(dst); !os.IsNotExist(e) {
		return errors.New("use a new release directory")
	}
	file, e := os.Open(src)
	if e != nil {
		return e
	}
	defer file.Close()
	tr := tar.NewReader(file)
	read := func(name string) ([]byte, error) {
		h, e := tr.Next()
		if e != nil || h.Typeflag != tar.TypeReg || h.Name != name || h.Size > 4<<20 {
			return nil, errors.New("invalid release header")
		}
		return io.ReadAll(tr)
	}
	raw, e := read(lockFile)
	if e != nil {
		return e
	}
	sig, e := read(sigFile)
	if e != nil {
		return e
	}
	l, e := readLock(raw, sig, key)
	if e != nil {
		return e
	}
	have := map[string]string{}
	if l.Base != "" {
		if base == "" {
			return errors.New("delta requires --base")
		}
		prev, id, e := inventoryAt(base, key)
		if e != nil || id != l.Base {
			return errors.New("wrong delta base")
		}
		for hash, p := range blobs(prev) {
			have[hash] = filepath.Join(base, p)
		}
	}
	tmp, e := os.MkdirTemp(filepath.Dir(dst), ".incoming-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(tmp)
	if e = artifact.WriteNew(filepath.Join(tmp, lockFile), raw); e != nil {
		return e
	}
	if e = artifact.WriteNew(filepath.Join(tmp, sigFile), sig); e != nil {
		return e
	}
	for _, item := range l.Files {
		path := filepath.Join(tmp, item.Path)
		if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
			return e
		}
		mode := os.FileMode(0600)
		if strings.HasPrefix(item.Path, "dist/easydeploy") {
			mode = 0700
		}
		f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if e != nil {
			return e
		}
		if p := have[item.SHA256]; p != "" {
			e = fromFile(f, p, item)
		} else {
			h, err := tr.Next()
			if err != nil || h.Name != item.SHA256 || h.Size != item.Size || h.Typeflag != tar.TypeReg {
				f.Close()
				return fmt.Errorf("missing payload %s", item.Path)
			}
			e = copyChecked(f, tr, item)
		}
		if e = errors.Join(e, f.Close()); e != nil {
			return e
		}
		have[item.SHA256] = path
	}
	if _, e = tr.Next(); e != io.EOF {
		return errors.New("unexpected release payload")
	}
	if n, e := file.Read(make([]byte, 1)); n != 0 || e != io.EOF {
		return errors.New("trailing release data")
	}
	if e = os.Rename(tmp, dst); e != nil {
		return e
	}
	fmt.Println("installed release", l.Version, artifact.Sum(raw))
	return nil
}
func addRelease(root *cobra.Command) {
	r := &cobra.Command{Use: "release", Short: "Signed full and incremental delivery archives"}
	var base, components string
	var local bool
	p := &cobra.Command{Use: "pack ROOT ARCHIVE PRIVATE_KEY", Args: cobra.ExactArgs(3), RunE: func(_ *cobra.Command, a []string) error { return pack(a[0], a[1], a[2], base, components, local) }}
	p.Flags().BoolVar(&local, "local-components", false, "require components signed with the local release key and record their manifest hashes")
	p.Flags().StringVar(&components, "components", "valkey-9.2.2,mysql-8.4,kubernetes,helm", "pinned component names")
	u := &cobra.Command{Use: "unpack ARCHIVE NEW_DIR PUBLIC_KEY", Args: cobra.ExactArgs(3), RunE: func(_ *cobra.Command, a []string) error {
		k, e := os.ReadFile(a[2])
		if e != nil {
			return e
		}
		return expand(a[0], a[1], k, base)
	}}
	for _, cmd := range []*cobra.Command{p, u} {
		cmd.Flags().StringVar(&base, "base", "", "previous signed release directory")
	}
	r.AddCommand(p, u, &cobra.Command{Use: "verify DIR PUBLIC_KEY", Args: cobra.ExactArgs(2), RunE: func(_ *cobra.Command, a []string) error {
		k, e := os.ReadFile(a[1])
		if e != nil {
			return e
		}
		return releaseVerify(a[0], k)
	}})
	root.AddCommand(r)
}
