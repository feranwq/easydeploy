package transport

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestBootstrap(t *testing.T) {
	out := []byte("Linux\naarch64\n6.1\n501\nID=rocky\nVERSION_ID=\"9.9\"")
	f, code := fallback(out, "arm64")
	if code != "" || f.OS != "rocky" || f.UID != 501 || f.Version != "9.9" {
		t.Fatal(f, code)
	}
	if _, code = fallback(out, "amd64"); code != "arch_mismatch" {
		t.Fatal(code)
	}
	if transferCode(-1) != "ssh_disconnected" || transferCode(45) != "runner_noexec" {
		t.Fatal("wrong exit code")
	}
}

func TestTransfer(t *testing.T) {
	if _, e := exec.LookPath("sha256sum"); e != nil {
		t.Skip("no sha256sum")
	}
	dir := t.TempDir()
	data := "#!/bin/sh\ncat\n"
	sum := fmt.Sprintf("%x", sha256.Sum256([]byte(data)))
	for _, ok := range []bool{true, false} {
		cmd := exec.Command("sh", "-c", fmt.Sprintf(upload, dir, sum, "probe"))
		cmd.Stdin = strings.NewReader(data)
		out, err := cmd.Output()
		if ok && (err != nil || string(out) != "probe\n") {
			t.Fatal(string(out), err)
		}
		if !ok && cmd.ProcessState.ExitCode() != 43 {
			t.Fatal(err)
		}
		files, _ := os.ReadDir(dir)
		if len(files) != 0 {
			t.Fatal(files)
		}
		data += "truncated"
	}
}
