package resource

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"easydeploy/internal/resp"
)

// Definition travels only over the authenticated task stream. The journal
// contains its digest, never the rendered credentials.
type Definition struct {
	Binary     string
	Seed       string
	Unit       string
	Group      resp.Group
	Probe      string
	Address    string
	AllowState bool
}

func (d Definition) Digest() string {
	d.AllowState = false
	b, _ := json.Marshal(d)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

type daemon struct {
	spec Spec
	def  Definition
}

func (d daemon) dir() string  { return "/opt/" + strings.TrimSuffix(d.spec.Unit, ".service") }
func (d daemon) link() string { return "/etc/systemd/system/" + d.spec.Unit }
func (d daemon) Observe(ctx context.Context) (string, error) {
	dir := d.dir()
	if os.Geteuid() != 0 {
		return "", errors.New("component requires root or sudo")
	}
	if _, e := os.Stat("/run/systemd/system"); e != nil {
		return "", errors.New("systemd is required")
	}
	real, e := filepath.EvalSymlinks("/opt")
	if e != nil || real != "/opt" {
		return "", errors.New("requires real /opt directory")
	}
	link, le := os.Readlink(d.link())
	_, statErr := os.Lstat(d.link())
	if !os.IsNotExist(statErr) && (le != nil || link != dir+"/"+d.spec.Unit) {
		return "", errors.New("foreign unit")
	}
	st, e := os.Lstat(dir)
	if os.IsNotExist(e) {
		if !d.def.AllowState {
			for _, base := range []string{"/var/lib/", "/var/lib/private/"} {
				if _, err := os.Lstat(base + filepath.Base(dir)); !os.IsNotExist(err) {
					return "", errors.New("unregistered data directory, refusing to adopt")
				}
			}
		}
		if statErr == nil {
			return "", errors.New("dangling unit")
		}
		l, e := net.Listen("tcp", fmt.Sprintf(":%d", d.spec.Port))
		if e != nil {
			return "", errors.New("port unavailable")
		}
		l.Close()
		return "absent", nil
	}
	if e != nil || !st.IsDir() {
		return "", errors.New("unsafe component directory")
	}
	for name, want := range map[string]string{"bin": d.def.Binary, "seed": fmt.Sprintf("%x", sha256.Sum256([]byte(d.def.Seed))), d.spec.Unit: fmt.Sprintf("%x", sha256.Sum256([]byte(d.def.Unit)))} {
		v, e := file(dir + "/" + name).Observe(ctx)
		if e != nil || v != want {
			return "", errors.New("component files differ, refusing overwrite")
		}
	}
	if le != nil {
		return "staged", nil
	}
	if exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", d.spec.Unit).Run() == nil && exec.CommandContext(ctx, "systemctl", "is-enabled", "--quiet", d.spec.Unit).Run() == nil {
		for _, line := range strings.Split(d.def.Unit, "\n") {
			k, want, _ := strings.Cut(line, "=")
			if k == "LimitNOFILE" || k == "LogRateLimitBurst" {
				v, e := command(ctx, "systemctl", "show", "--property="+k, "--value", d.spec.Unit)
				if e != nil || v != want {
					return "", fmt.Errorf("systemd did not apply %s", k)
				}
			}
		}
		return "active", nil
	}
	return "inactive", nil
}
func (d daemon) stage(ctx context.Context, body io.Reader) error {
	dir, e := os.MkdirTemp("/opt", ".ed-stage-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(dir)
	if e = file(dir+"/bin").Apply(ctx, Task{Before: "absent", Target: d.def.Binary, Action: "create"}, body); e != nil {
		return e
	}
	if e = os.Chmod(dir+"/bin", 0755); e != nil {
		return e
	}
	if e = os.WriteFile(dir+"/seed", []byte(d.def.Seed), 0600); e != nil {
		return e
	}
	if e = os.WriteFile(dir+"/"+d.spec.Unit, []byte(d.def.Unit), 0644); e != nil {
		return e
	}
	if e = os.Chmod(dir, 0755); e != nil {
		return e
	}
	return os.Rename(dir, d.dir())
}
func (d daemon) Apply(ctx context.Context, t Task, body io.Reader) error {
	run := func(args ...string) error {
		if exec.CommandContext(ctx, "systemctl", args...).Run() != nil {
			return fmt.Errorf("systemctl %s failed for %s", args[0], d.spec.Unit)
		}
		return nil
	}
	switch t.Action {
	case "install", "activate":
		if t.Before == "absent" {
			if e := d.stage(ctx, body); e != nil {
				return e
			}
		}
		if _, e := os.Lstat(d.link()); os.IsNotExist(e) {
			if e = os.Symlink(d.dir()+"/"+d.spec.Unit, d.link()); e != nil {
				return e
			}
		}
		if e := run("daemon-reload"); e != nil {
			return e
		}
		return run("enable", "--now", d.spec.Unit)
	case "uninstall":
		if _, e := os.Lstat(d.link()); e == nil {
			if e = run("stop", d.spec.Unit); e != nil {
				return e
			}
			if e = run("disable", d.spec.Unit); e != nil {
				return e
			}
			if e = os.Remove(d.link()); e != nil && !os.IsNotExist(e) {
				return e
			}
		}
		if e := run("daemon-reload"); e != nil {
			return e
		}
		// Never traverse or remove StateDirectory, even on a partially failed run.
		for _, n := range []string{"bin", "seed", d.spec.Unit} {
			if e := os.Remove(d.dir() + "/" + n); e != nil {
				return e
			}
		}
		return os.Remove(d.dir())
	}
	return errors.New("unsupported service change")
}

type probe struct{ def Definition }

func (p probe) Observe(ctx context.Context) (string, error) {
	d := p.def
	switch d.Probe {
	case "group":
		if d.Group.Healthy(ctx) {
			return "ready", nil
		}
	case "server":
		return d.Group.Role(ctx, d.Address), nil
	case "sentinel":
		return d.Group.Vote(ctx, d.Address), nil
	case "proxy":
		if d.Group.Role(ctx, d.Address) == "primary" {
			return "ready", nil
		}
	}
	return "unavailable", nil
}
func (p probe) Apply(ctx context.Context, t Task, _ io.Reader) error {
	for {
		if v, _ := p.Observe(ctx); v == "ready" {
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("topology or proxy not ready")
		case <-time.After(300 * time.Millisecond):
		}
	}
}
