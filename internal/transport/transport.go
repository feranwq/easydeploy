package transport

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"

	"easydeploy/internal/config"
	"easydeploy/internal/discovery"
	"easydeploy/pkg/api"
)

func Runner(arch string) ([]byte, string, error) {
	f, e := binaries.Open("runner-" + arch + ".gz")
	if e != nil {
		return nil, "", e
	}
	defer f.Close()
	r, e := gzip.NewReader(f)
	if e != nil {
		return nil, "", e
	}
	defer r.Close()
	data, e := io.ReadAll(r)
	return data, fmt.Sprintf("%x", sha256.Sum256(data)), e
}

func Digests() map[string]string {
	out := map[string]string{}
	for _, a := range []string{"amd64", "arm64"} {
		if _, sum, e := Runner(a); e == nil {
			out[a] = sum
		}
	}
	return out
}

type Result struct {
	Node      string    `json:"node"`
	ID        string    `json:"id"`
	HostKey   string    `json:"hostKey,omitempty"`
	Facts     api.Facts `json:"facts"`
	Access    string    `json:"access"`
	ErrorCode string    `json:"errorCode,omitempty"`
}

type Transport interface {
	Discover(context.Context, config.Connection, config.Node) Result
}

type Local struct{}

func (Local) Discover(ctx context.Context, c config.Connection, n config.Node) Result {
	r := Result{Node: n.Name, ID: n.ID, Access: "user"}
	if runtime.GOOS != "linux" {
		r.ErrorCode = "unsupported_os"
		return r
	}
	r.Facts = discovery.Probe(c.WorkDir)
	if n.Arch != "" && n.Arch != runtime.GOARCH {
		r.ErrorCode = "arch_mismatch"
		return r
	}
	if os.Geteuid() == 0 {
		r.Access = "root"
	} else if c.Become == "sudo" {
		if exec.CommandContext(ctx, "sudo", "-n", "true").Run() != nil {
			r.ErrorCode = "sudo_denied"
		} else {
			r.Access = "sudo"
		}
	}
	return r
}

// Only an allowlisted error code crosses the SSH boundary.
type bounded struct{ buf bytes.Buffer }

func (b *bounded) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > api.Limit {
		return 0, io.ErrShortBuffer
	}
	return b.buf.Write(p)
}
