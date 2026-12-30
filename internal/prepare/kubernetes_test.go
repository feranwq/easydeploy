package prepare

import (
	"archive/tar"
	"bytes"
	"debug/elf"
	"encoding/binary"
	"testing"
)

func TestKubeBinaries(t *testing.T) {
	for _, tc := range []struct {
		arch    string
		machine elf.Machine
		count   int
		ok      bool
	}{
		{"arm64", elf.EM_AARCH64, 3, true}, {"amd64", elf.EM_X86_64, 3, true}, {"arm64", elf.EM_X86_64, 3, false}, {"amd64", elf.EM_X86_64, 2, false},
	} {
		var buf bytes.Buffer
		w := tar.NewWriter(&buf)
		for _, tool := range []string{"kubelet", "kubeadm", "kubectl"}[:tc.count] {
			h := make([]byte, 64)
			copy(h, elf.ELFMAG)
			h[4], h[5] = 2, 1
			binary.LittleEndian.PutUint16(h[18:], uint16(tc.machine))
			if e := w.WriteHeader(&tar.Header{Name: "usr/bin/" + tool, Mode: 0755, Size: int64(len(h))}); e != nil {
				t.Fatal(e)
			}
			if _, e := w.Write(h); e != nil {
				t.Fatal(e)
			}
		}
		if e := w.Close(); e != nil {
			t.Fatal(e)
		}
		if err := checkNodeArchive(&buf, "kube-test.tgz", tc.arch); (err == nil) != tc.ok {
			t.Fatal(tc, err)
		}
	}
}
