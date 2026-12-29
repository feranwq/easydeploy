// Package resource is the allowlist of operations executed by a Linux runner.
package resource

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type Spec struct {
	Tuning   *Tuning   `json:"tuning,omitempty"`
	Platform *Platform `json:"platform,omitempty"`
	ID       string    `json:"id"`
	Node     string    `json:"node"`
	Type     string    `json:"type"`
	Path     string    `json:"path,omitempty"`
	Artifact string    `json:"artifact,omitempty"`
	Unit     string    `json:"unit,omitempty"`
	Port     int       `json:"port,omitempty"`
	Depends  []string  `json:"dependsOn,omitempty"`
}
type Task struct {
	Definition *Definition
	Protocol   int
	Spec       Spec
	Before     string
	Target     string
	Action     string
	Deadline   int64
}
type Reply struct {
	Value string
	Error string
}
type Resource interface {
	Observe(context.Context) (string, error)
	Apply(context.Context, Task, io.Reader) error
}

var unit = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.@-]*[.]service$")

func (s Spec) Key() string {
	if s.Type == "sysctl" && s.Tuning != nil {
		return s.Node + "/sysctl/" + s.Tuning.Key
	}
	if s.Type == "platform" && s.Platform != nil {
		return s.Node + "/platform/" + s.Platform.Key()
	}
	if s.Type == "probe" {
		return s.Node + "/probe/" + s.ID
	}
	if s.Type == "daemon" {
		return s.Node + "/daemon/" + s.Unit
	}
	return fmt.Sprintf("%s/%s/%s%s:%d", s.Node, s.Type, s.Path, s.Unit, s.Port)
}
func (s Spec) Resolve() (Resource, error) {
	switch s.Type {
	case "sysctl":
		if s.Tuning != nil && s.Tuning.Validate() == nil {
			return sysctl{*s.Tuning, "/"}, nil
		}
	case "platform":
		if s.Platform != nil && s.Platform.Validate() == nil {
			return *s.Platform, nil
		}
	case "daemon":
		if unit.MatchString(s.Unit) && strings.HasPrefix(s.Unit, "ed-") && s.Port > 0 && s.Port <= 65535 {
			return daemon{spec: s}, nil
		}
	case "probe":
		return probe{}, nil
	case "file":
		if filepath.IsAbs(s.Path) && filepath.Clean(s.Path) == s.Path && s.Path != "/" && s.Artifact != "" && s.Unit == "" && s.Port == 0 {
			return file(s.Path), nil
		}
	case "service":
		if unit.MatchString(s.Unit) && s.Path == "" && s.Artifact == "" && s.Port == 0 {
			return service(s.Unit), nil
		}
	case "health":
		if s.Port > 0 && s.Port <= 65535 && s.Path == "" && s.Artifact == "" && s.Unit == "" {
			return health(s.Port), nil
		}
	}
	return nil, errors.New("invalid resource fields")
}
func Execute(ctx context.Context, t Task, body io.Reader) (string, error) {
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	r, e := t.Spec.Resolve()
	if e != nil {
		return "", e
	}
	if t.Spec.Type == "daemon" || t.Spec.Type == "probe" {
		if t.Definition == nil {
			return "", errors.New("missing definition")
		}
		if t.Spec.Type == "daemon" {
			r = daemon{t.Spec, *t.Definition}
		} else {
			r = probe{*t.Definition}
		}
	}
	current, e := r.Observe(ctx)
	if e != nil {
		return "", e
	}
	if t.Action == "observe" {
		return current, nil
	}
	if current != t.Before && t.Spec.Type != "health" && t.Spec.Type != "probe" {
		return "", errors.New("precondition changed")
	}
	if e = r.Apply(ctx, t, body); e != nil {
		return "", e
	}
	return r.Observe(ctx)
}

type file string

func (p file) Observe(context.Context) (string, error) {
	dst := string(p)
	dir := filepath.Dir(dst)
	if real, e := filepath.EvalSymlinks(dir); e != nil || real != dir {
		return "", errors.New("parent missing or symlink")
	}
	st, e := os.Lstat(dst)
	if os.IsNotExist(e) {
		return "absent", nil
	}
	if e != nil || !st.Mode().IsRegular() {
		return "", errors.New("unsafe file target")
	}
	f, e := os.Open(dst)
	if e != nil {
		return "", e
	}
	defer f.Close()
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil {
		return "", e
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}
func (p file) Apply(ctx context.Context, t Task, in io.Reader) error {
	if t.Action != "create" && t.Action != "update" {
		return errors.New("invalid file action")
	}
	dst := string(p)
	dir := filepath.Dir(dst)
	tmp, e := os.CreateTemp(dir, ".ed-stage-")
	if e != nil {
		return e
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	_, e = io.Copy(io.MultiWriter(tmp, h), in)
	if e = errors.Join(e, tmp.Sync(), tmp.Close()); e != nil {
		return e
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != t.Target {
		return errors.New("payload checksum mismatch")
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	now, e := p.Observe(ctx)
	if e != nil || now != t.Before {
		return errors.New("file changed during transfer")
	}
	if now == "absent" {
		return os.Link(tmp.Name(), dst)
	}
	// Keep one immutable-by-convention snapshot per previous content digest.
	backup := file(dst + ".ed-backup-" + now)
	if e = os.Link(dst, string(backup)); e != nil {
		if old, err := backup.Observe(ctx); err != nil || old != now {
			return errors.New("backup conflict")
		}
	}
	return os.Rename(tmp.Name(), dst)
}

type service string

func (s service) Observe(ctx context.Context) (string, error) {
	b, e := exec.CommandContext(ctx, "systemctl", "show", string(s), "-p", "LoadState", "-p", "ActiveState", "-p", "InvocationID").Output()
	if e != nil {
		return "", errors.New("systemctl show failed")
	}
	props := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		k, v, _ := strings.Cut(line, "=")
		props[k] = v
	}
	if props["LoadState"] != "loaded" {
		return "", errors.New("unit not loaded")
	}
	switch props["ActiveState"] {
	case "active":
		if id := props["InvocationID"]; id != "" {
			return "active:" + id, nil
		}
	case "inactive", "failed":
		return props["ActiveState"], nil
	}
	return "", errors.New("unit transitioning or missing invocation ID")
}
func (s service) Apply(ctx context.Context, t Task, _ io.Reader) error {
	if t.Action != "start" && t.Action != "restart" {
		return errors.New("invalid unit action")
	}
	return exec.CommandContext(ctx, "systemctl", t.Action, string(s)).Run()
}

type health int

func (p health) Observe(ctx context.Context) (string, error) {
	conn, e := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", fmt.Sprintf("127.0.0.1:%d", p))
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if e != nil {
		return "closed", nil
	}
	conn.Close()
	return "open", nil
}
func (p health) Apply(ctx context.Context, t Task, _ io.Reader) error {
	if t.Action != "verify" {
		return errors.New("invalid check action")
	}
	for {
		if v, e := p.Observe(ctx); e != nil {
			return e
		} else if v == "open" {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}
