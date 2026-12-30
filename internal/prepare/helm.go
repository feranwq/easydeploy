package prepare

import (
	"archive/tar"
	"context"
	"easydeploy/internal/artifact"
	"easydeploy/internal/plugins/helm"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type exportInfo struct{ file, tag, id string }

func inspectExport(file string) (exportInfo, error) {
	f, e := os.Open(file)
	if e != nil {
		return exportInfo{}, e
	}
	defer f.Close()
	t := tar.NewReader(f)
	for {
		h, e := t.Next()
		if e != nil {
			return exportInfo{}, fmt.Errorf("%s: missing Docker manifest: %w", file, e)
		}
		if h.Name != "manifest.json" {
			continue
		}
		var manifest []struct {
			Config   string
			RepoTags []string
		}
		if json.NewDecoder(io.LimitReader(t, 1<<20)).Decode(&manifest) != nil || len(manifest) != 1 || len(manifest[0].RepoTags) != 1 {
			return exportInfo{}, fmt.Errorf("%s: export one tagged image per archive", file)
		}
		id := strings.TrimSuffix(filepath.Base(manifest[0].Config), ".json")
		return exportInfo{file, manifest[0].RepoTags[0], "sha256:" + id}, nil
	}
}

func (b Builder) customHelm(ctx context.Context, dir string) error {
	arch := b.ImageArch
	if arch == "" {
		arch = runtime.GOARCH
	}
	if arch != "arm64" && arch != "amd64" {
		return errors.New("unsupported Helm image architecture")
	}
	images, e := helm.Prepare(b.HelmFile, dir)
	if e != nil {
		return e
	}
	supplied := map[string]exportInfo{}
	if b.Assets != "" {
		files, e := filepath.Glob(filepath.Join(b.Assets, "helm", "*.tar"))
		if e != nil {
			return e
		}
		for _, path := range files {
			info, e := inspectExport(path)
			if e != nil {
				return e
			}
			key := helm.Canonical(info.tag)
			if supplied[key].file != "" {
				return fmt.Errorf("duplicate image %s", key)
			}
			supplied[key] = info
		}
	}
	var lock strings.Builder
	for _, tag := range images {
		key := helm.ImageKey(tag)
		dst := filepath.Join(dir, key+".tar")
		info := supplied[helm.Canonical(tag)]
		if b.Assets != "" {
			if info.file == "" {
				return fmt.Errorf("missing %s in assets/helm", tag)
			}
			if e = Copy(info.file, dst, 0600); e != nil {
				return e
			}
		} else {
			if e = docker(ctx, b.Log, "pull", "--platform", "linux/"+arch, tag); e != nil {
				return e
			}
			if e = docker(ctx, b.Log, "save", "-o", dst, tag); e != nil {
				return e
			}
			info, e = inspectExport(dst)
			if e != nil {
				return e
			}
		}
		if helm.Canonical(info.tag) != helm.Canonical(tag) {
			return fmt.Errorf("unexpected export for %s", tag)
		}
		f, e := os.Open(dst)
		if e != nil {
			return e
		}
		if e = errors.Join(CheckImage(f, info.tag, info.id, arch), f.Close()); e != nil {
			return fmt.Errorf("%s: %w", tag, e)
		}
		fmt.Fprintln(&lock, key, info.tag, info.id)
	}
	return artifact.WriteNew(filepath.Join(dir, "images-"+arch+".lock"), []byte(lock.String()))
}
