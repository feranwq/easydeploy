package prepare

import (
	"archive/tar"
	"debug/elf"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
)

// Validate executable headers while streaming. Never extract supplier archives
// on the preparation machine, which may run another architecture or OS.
func checkNodeArchive(src io.Reader, name, arch string) error {
	machine := map[string]elf.Machine{"arm64": elf.EM_AARCH64, "amd64": elf.EM_X86_64}[arch]
	if machine == 0 {
		return errors.New("unknown node architecture")
	}
	var required []string
	switch {
	case strings.HasPrefix(name, "kube-"):
		required = []string{"usr/bin/kubeadm", "usr/bin/kubectl", "usr/bin/kubelet"}
	case strings.HasPrefix(name, "runtime-"):
		required = []string{"usr/local/bin/containerd", "usr/local/bin/containerd-shim-runc-v2", "usr/local/bin/ctr", "usr/local/bin/crictl", "usr/local/sbin/runc", "opt/cni/bin/loopback", "opt/cni/bin/host-local", "opt/cni/bin/ptp", "opt/cni/bin/portmap"}
	}
	seen := map[string]bool{}
	tr := tar.NewReader(src)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		key := path.Clean(h.Name)
		if strings.HasPrefix(key, "/") || key == ".." || strings.HasPrefix(key, "../") {
			return fmt.Errorf("%s: unsafe archive path", name)
		}
		if h.Typeflag == tar.TypeDir {
			continue
		}
		if h.Typeflag != tar.TypeReg || seen[key] {
			return fmt.Errorf("%s: unsupported or duplicate entry %s", name, key)
		}
		seen[key] = true
		for _, bin := range required {
			if key != bin {
				continue
			}
			var head [20]byte
			if _, e := io.ReadFull(tr, head[:]); e != nil || string(head[:4]) != elf.ELFMAG || head[4] != byte(elf.ELFCLASS64) || head[5] != byte(elf.ELFDATA2LSB) || elf.Machine(binary.LittleEndian.Uint16(head[18:])) != machine || h.Mode&0111 == 0 {
				return fmt.Errorf("%s: expected executable Linux %s binary %s", name, arch, key)
			}
		}
	}
	for _, bin := range required {
		if !seen[bin] {
			return fmt.Errorf("%s: missing %s", name, bin)
		}
	}
	if len(required) == 0 && !seen["index.json"] && !seen["manifest.json"] {
		return fmt.Errorf("%s: no OCI or Docker image manifest", name)
	}
	_, err := io.Copy(io.Discard, src)
	return err
}
