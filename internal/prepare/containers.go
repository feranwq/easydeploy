package prepare

import (
	"archive/tar"
	"compress/gzip"
	"context"
	media "easydeploy"
	"easydeploy/internal/artifact"
	k8s "easydeploy/internal/plugins/kubernetes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func docker(ctx context.Context, dst io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stderr = os.Stderr
	cmd.Stdout = dst
	if e := cmd.Run(); e != nil {
		return fmt.Errorf("docker %s: %w", args[0], e)
	}
	return nil
}

func (b Builder) helm(ctx context.Context, dir string) error {
	const lock = "components/helm/images-arm64.lock"
	data, e := media.Media.ReadFile(lock)
	if e != nil {
		return e
	}
	if e = artifact.WriteNew(filepath.Join(dir, filepath.Base(lock)), data); e != nil {
		return e
	}
	images := map[string]string{}
	for _, row := range fields(lock) {
		name, tag, id := row[0], row[1], row[2]
		images[name] = tag
		file := filepath.Join(dir, name+".tar")
		if b.Assets != "" {
			if e = Copy(filepath.Join(b.Assets, "helm", name+".tar"), file, 0600); e != nil {
				return e
			}
		} else {
			if e = docker(ctx, b.Log, "pull", "--platform", "linux/arm64", tag); e != nil {
				return e
			}
			if e = docker(ctx, b.Log, "save", "-o", file, tag); e != nil {
				return e
			}
		}
		f, e := os.Open(file)
		if e != nil {
			return e
		}
		if e = errors.Join(CheckImage(f, tag, id, "arm64"), f.Close()); e != nil {
			return fmt.Errorf("%s: %w", tag, e)
		}
	}
	template, e := media.Media.ReadFile("components/helm/templates/main.yaml")
	if e != nil {
		return e
	}
	for _, r := range fields("components/helm/catalog") {
		name, image := r[0], r[1]
		if images[name] != image {
			return fmt.Errorf("missing lock for %s", name)
		}
		chart := fmt.Sprintf("apiVersion: v2\nname: %s\nversion: 1.0.0\nappVersion: %q\n", name, image[strings.LastIndex(image, ":")+1:])
		values := fmt.Sprintf("image: %s\nport: %s\nuid: %s\npath: %s\nmemory: %s\nstorageClass: standard\nrevision: initial\nprometheusService: prometheus\n", image, r[2], r[3], r[4], r[5])
		e = archive(filepath.Join(dir, name+".tgz"), func(t *tar.Writer) error {
			for _, f := range []struct{ name, data string }{{"Chart.yaml", chart}, {"values.yaml", values}, {"templates/main.yaml", string(template)}} {
				if e := t.WriteHeader(&tar.Header{Name: name + "/" + f.name, Mode: 0644, Size: int64(len(f.data))}); e != nil {
					return e
				}
				if _, e := io.WriteString(t, f.data); e != nil {
					return e
				}
			}
			return nil
		})
		if e != nil {
			return e
		}
	}
	return nil
}

func (b Builder) kubernetes(ctx context.Context, dir string) error {
	export := func(node, file string, args ...string) error {
		dst := filepath.Join(dir, file)
		if b.Assets != "" {
			if err := Copy(filepath.Join(b.Assets, "kubernetes", file), dst, 0600); err != nil {
				return err
			}
		} else {
			out, e := os.Create(dst)
			if e != nil {
				return e
			}
			if e = errors.Join(docker(ctx, out, append([]string{"exec", node}, args...)...), out.Close()); e != nil {
				return e
			}
		}
		f, e := os.Open(dst)
		if e != nil {
			return e
		}
		defer f.Close()
		if strings.HasSuffix(file, ".tgz") {
			r, e := gzip.NewReader(f)
			if e != nil {
				return e
			}
			defer r.Close()
			if _, e = tar.NewReader(r).Next(); e != nil {
				return e
			}
			_, e = io.Copy(io.Discard, r)
			return e
		}
		_, e = io.ReadFull(f, make([]byte, 1))
		return e
	}
	arch := b.K8sArch
	if arch == "" {
		arch = "arm64"
	}
	machine := map[string]string{"arm64": "aarch64", "amd64": "x86_64"}[arch]
	if machine == "" {
		return errors.New("invalid Kubernetes architecture")
	}
	if b.K8sVersion == "" {
		b.K8sVersion = "1.34.0"
	}
	versions, err := k8s.Versions(b.K8sVersion)
	if err != nil {
		return err
	}
	for i, v := range versions {
		node := []string{b.BaseNode, b.PatchNode}[i]
		if b.Assets == "" {
			if node == "" || strings.HasPrefix(node, "-") {
				return errors.New("provide --k8s-base and --k8s-patch containers, or --assets")
			}
			var info strings.Builder
			if e := docker(ctx, &info, "exec", node, "sh", "-ec", "uname -m; kubeadm version -o short"); e != nil {
				return e
			}
			if strings.TrimSpace(info.String()) != machine+"\nv"+v {
				return fmt.Errorf("expected %s kubeadm v%s in %s", arch, v, node)
			}
		}
		if e := export(node, "kube-"+v+"-"+arch+".tgz", "tar", "czf", "-", "usr/bin/kubeadm", "usr/bin/kubectl", "usr/bin/kubelet"); e != nil {
			return e
		}
		if e := export(node, "images-"+v+"-"+arch+".tgz", "sh", "-ec", exportImages, "sh", v, arch); e != nil {
			return e
		}
	}
	if e := export(b.BaseNode, "runtime-"+arch+".tgz", "tar", "czf", "-", "usr/local/bin/containerd", "usr/local/bin/containerd-shim-runc-v2", "usr/local/bin/ctr", "usr/local/bin/crictl", "usr/local/sbin/runc", "opt/cni/bin"); e != nil {
		return e
	}
	if e := export(b.BaseNode, "kindnet.yaml", "cat", "/kind/manifests/default-cni.yaml"); e != nil {
		return e
	}
	return export(b.BaseNode, "storage.yaml", "cat", "/kind/manifests/default-storage.yaml")
}

// Runs only inside the two explicitly selected build containers.
const exportImages = `images=$(ctr -n k8s.io images ls -q | grep -vE "sha256|-(arm64|amd64):" | grep -E "^(docker.io/kindest/|registry.k8s.io/)")
if [ "$1" = 1.34.3 ];then images=$(echo "$images"|grep -E "/kube-|/etcd:");else echo "$images"|grep -q "^registry.k8s.io/pause:";fi
file=$(mktemp)
trap 'rm -f "$file"' EXIT
ctr -n k8s.io images export --platform linux/"$2" "$file" $images
gzip -1c "$file"`
