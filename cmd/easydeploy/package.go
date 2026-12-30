package main

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	media "easydeploy"
	"easydeploy/internal/artifact"
	"easydeploy/internal/prepare"
	"easydeploy/pkg/api"
	"github.com/spf13/cobra"
)

type packageOptions struct {
	prepare.Builder
	output, key, base     string
	platforms, components []string
}

func addPackage(root *cobra.Command) {
	var o packageOptions
	cmd := &cobra.Command{
		Use:     "package COMPONENT... [-o DIRECTORY]",
		Aliases: []string{"offline"},
		Short:   "Create and verify signed offline media from upstream components",
		Long:    "Components: valkey (9.2.2), mysql (8.4), kubernetes, helm. Defaults to the running controller platform.",
		Example: "  easydeploy package valkey mysql -o ./offline\n  easydeploy package valkey --platform linux-amd64 -o ./site",
	}
	f := cmd.Flags()
	f.StringVarP(&o.output, "output", "o", "offline", "new delivery directory")
	f.StringSliceVar(&o.components, "components", nil, "comma-separated components")
	f.StringSliceVar(&o.platforms, "platform", nil, "controller platforms: linux-amd64, linux-arm64, darwin-arm64 or all")
	f.StringVar(&o.key, "key", os.Getenv("ED_SIGN_KEY"), "local signing key (created on first use)")
	f.StringVar(&o.Cache, "cache", os.Getenv("ED_CACHE"), "verified download cache")
	f.StringVar(&o.base, "base", os.Getenv("ED_BASE"), "previous unpacked release for a delta")
	f.StringVarP(&o.HelmFile, "file", "f", "", "Helm deployment for chart and image discovery")
	f.StringVar(&o.ImageArch, "image-arch", "", "Helm workload architecture (amd64 or arm64)")
	f.StringVar(&o.Assets, "assets", "", "trusted input directory with helm/ or kubernetes/ exports instead of Docker")
	f.StringVar(&o.K8sVersion, "k8s-version", "1.34.0", "Kubernetes installation version (1.34.0, 1.37.4, 1.38.0)")
	f.StringVar(&o.K8sArch, "k8s-arch", "arm64", "Kubernetes node architecture (amd64 or arm64)")
	f.StringVar(&o.BaseNode, "k8s-base", os.Getenv("ED_K8S_BASE"), "prepared base Kubernetes container")
	f.StringVar(&o.PatchNode, "k8s-patch", os.Getenv("ED_K8S_PATCH"), "prepared Kubernetes 1.34.3 container")
	cmd.RunE = func(cmd *cobra.Command, args []string) error { return o.run(cmd, append(args, o.components...)) }
	root.AddCommand(cmd)
}

func componentIDs(args []string) ([]string, error) {
	var ids []string
	for _, arg := range args {
		for _, id := range strings.Split(arg, ",") {
			switch id {
			case "mysql":
				id = "mysql-8.4"
			case "valkey":
				id = "valkey-9.2.2"
			case "k8s":
				id = "kubernetes"
			}
			if !supportedComponent(id) || slices.Contains(ids, id) {
				return nil, fmt.Errorf("unknown or duplicate component %q", id)
			}
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil, errors.New("choose components: valkey, mysql, kubernetes, helm")
	}
	return ids, nil
}

func platforms(request []string, current string) ([]string, error) {
	all := []string{"linux-amd64", "linux-arm64", "darwin-arm64"}
	if len(request) == 0 {
		request = []string{current}
	}
	if len(request) == 1 && request[0] == "all" {
		return all, nil
	}
	for i, v := range request {
		if !slices.Contains(all, v) || slices.Contains(request[:i], v) {
			return nil, fmt.Errorf("unknown or duplicate controller platform %q", v)
		}
	}
	return request, nil
}

func signingKey(path string) (ed25519.PublicKey, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		if _, e := os.Lstat(path + ".pub"); !os.IsNotExist(e) {
			return nil, errors.New("signing key missing but public key exists")
		}
		if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
			return nil, e
		}
		if e := artifact.Keygen(path); e != nil {
			return nil, e
		}
		info, err = os.Lstat(path)
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() != 32 {
		return nil, errors.New("private 32-byte signing key required")
	}
	seed, e := os.ReadFile(path)
	if e != nil || len(seed) != 32 {
		return nil, errors.New("cannot read signing key")
	}
	pub, e := os.ReadFile(path + ".pub")
	if e != nil || !bytes.Equal(pub, ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)) {
		return nil, errors.New("missing or mismatched signing public key")
	}
	return pub, nil
}

func (o packageOptions) run(cmd *cobra.Command, args []string) error {
	ids, e := componentIDs(args)
	if e != nil {
		return e
	}
	current := runtime.GOOS + "-" + runtime.GOARCH
	targets, e := platforms(o.platforms, current)
	if e != nil {
		return e
	}
	home, e := os.UserHomeDir()
	if e != nil {
		return e
	}
	if o.Cache == "" {
		dir := os.Getenv("XDG_CACHE_HOME")
		if dir == "" {
			dir = filepath.Join(home, ".cache")
		}
		o.Cache = filepath.Join(dir, "easydeploy", "v"+api.Version)
	}
	if o.key == "" {
		dir := os.Getenv("XDG_CONFIG_HOME")
		if dir == "" {
			dir = filepath.Join(home, ".config")
		}
		o.key = filepath.Join(dir, "easydeploy", "release.key")
	}
	dst, e := filepath.Abs(o.output)
	if e != nil {
		return e
	}
	if _, e = os.Lstat(dst); !os.IsNotExist(e) {
		return errors.New("choose a new output directory")
	}
	for _, p := range []string{o.Cache, o.key} {
		abs, err := filepath.Abs(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dst, abs)
		if err != nil || filepath.IsLocal(rel) {
			return errors.New("cache and signing key must be outside the output")
		}
	}
	if o.HelmFile != "" && !slices.Contains(ids, "helm") || o.ImageArch != "" && o.HelmFile == "" {
		return errors.New("use package helm -f with custom Helm flags")
	}
	if o.Assets == "" && slices.Contains(ids, "kubernetes") && (o.BaseNode == "" || o.K8sVersion == "1.34.0" && o.PatchNode == "") {
		return errors.New("kubernetes requires --assets or --k8s-base (also --k8s-patch for 1.34.0)")
	}
	if e = os.MkdirAll(o.Cache, 0700); e != nil {
		return e
	}
	pub, e := signingKey(o.key)
	if e != nil {
		return e
	}
	o.Log = cmd.ErrOrStderr()
	fmt.Fprintln(o.Log, "Keep the private key outside the delivery:", o.key)
	if o.base != "" {
		if _, _, e = inventoryAt(o.base, pub); e != nil {
			return e
		}
	}
	if e = os.MkdirAll(filepath.Dir(dst), 0700); e != nil {
		return e
	}
	tmp, e := os.MkdirTemp(filepath.Dir(dst), ".easydeploy-package-*")
	if e != nil {
		return e
	}
	defer os.RemoveAll(tmp)
	if e = os.CopyFS(tmp, media.Media); e != nil {
		return e
	}
	dist := filepath.Join(tmp, "dist")
	if e = os.Mkdir(dist, 0700); e != nil {
		return e
	}
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	exe, e = filepath.EvalSymlinks(exe)
	if e != nil {
		return e
	}
	bins, e := o.Controllers(cmd.Context(), exe, api.Version, dist, targets, current)
	if e != nil {
		return e
	}
	for _, id := range ids {
		fmt.Fprintln(o.Log, "Preparing", id)
		if e = o.Component(cmd.Context(), id, dist, o.key); e != nil {
			return e
		}
	}
	out := filepath.Join(tmp, "out")
	if e = os.Mkdir(out, 0700); e != nil {
		return e
	}
	name := "full.edrelease"
	if o.base != "" {
		name = "delta.edrelease"
	}
	archive := filepath.Join(out, name)
	if e = pack(tmp, archive, o.key, o.base, strings.Join(ids, ","), true, bins...); e != nil {
		return e
	}
	site := filepath.Join(tmp, "site")
	if e = expand(archive, site, pub, o.base); e != nil {
		return e
	}
	if e = releaseVerify(site, pub); e != nil {
		return e
	}
	if e = artifact.WriteNew(filepath.Join(out, "release.pub"), pub); e != nil {
		return e
	}
	for _, name := range bins {
		if e = prepare.Copy(filepath.Join(site, "dist", name), filepath.Join(out, name), 0700); e != nil {
			return e
		}
	}
	for _, name := range []string{lockFile, sigFile, "docs/P8.md", "docs/P8-support.md", "docs/P8-upgrade.md"} {
		if e = prepare.Copy(filepath.Join(site, name), filepath.Join(out, filepath.Base(name)), 0600); e != nil {
			return e
		}
	}
	files, e := os.ReadDir(out)
	if e != nil {
		return e
	}
	var sums strings.Builder
	for _, file := range files {
		h, e := prepare.Digest(filepath.Join(out, file.Name()))
		if e != nil {
			return e
		}
		fmt.Fprintf(&sums, "%s  %s\n", h, file.Name())
	}
	if e = artifact.WriteNew(filepath.Join(out, "SHA256SUMS"), []byte(sums.String())); e != nil {
		return e
	}
	if _, e = os.Lstat(dst); !errors.Is(e, fs.ErrNotExist) {
		return errors.New("output directory already exists")
	}
	if e = os.Rename(out, dst); e != nil {
		return e
	}
	fmt.Fprintln(cmd.OutOrStdout(), "Verified offline media:", filepath.Join(dst, name))
	return nil
}
