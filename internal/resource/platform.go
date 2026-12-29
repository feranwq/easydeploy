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
	"regexp"
	"strings"
	"time"
)

// Additive operations only. Never replace repositories or remove shared packages.
type Platform struct {
	Kind, Name, Version, Artifact, Zone, Source, Address string
	Port                                                 int
	Allow                                                bool
	Hash                                                 string
}

var safeName = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.+-]{0,126}$")

func (p Platform) Validate() error {
	switch p.Kind {
	case "deb", "rpm":
		if safeName.MatchString(p.Name) && p.Version != "" && safeName.MatchString(p.Artifact) && strings.HasSuffix(p.Artifact, "."+p.Kind) {
			return nil
		}
	case "service":
		if unit.MatchString(p.Name) && !strings.HasPrefix(p.Name, "ed-") {
			return nil
		}
	case "time":
		switch p.Name {
		case "", "chrony.service", "chronyd.service", "systemd-timesyncd.service":
			return nil
		}
	case "journal":
		if p.Name == "" {
			return nil
		}
	case "tcp":
		if net.ParseIP(p.Address) != nil && p.Port > 0 && p.Port <= 65535 {
			return nil
		}
	case "firewalld":
		ip, n, e := net.ParseCIDR(p.Source)
		if e == nil && ip.To4() != nil && n.String() == p.Source && !strings.HasSuffix(p.Source, "/0") && safeName.MatchString(p.Zone) && p.Port > 0 && p.Port <= 65535 {
			return nil
		}
	}
	return fmt.Errorf("invalid platform policy for %s", p.Kind)
}
func (p Platform) Key() string {
	switch p.Kind {
	case "tcp":
		return fmt.Sprintf("tcp/%s/%d", p.Address, p.Port)
	case "firewalld":
		return fmt.Sprintf("firewalld/%s/%s/%d", p.Zone, p.Source, p.Port)
	default:
		return p.Kind + "/" + p.Name
	}
}
func command(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "DEBIAN_FRONTEND=noninteractive")
	out, e := cmd.Output()
	return strings.TrimSpace(string(out)), e
}
func (p Platform) firewall(ctx context.Context, action string, permanent bool) (bool, error) {
	args := []string{"--zone=" + p.Zone, fmt.Sprintf("--%s-rich-rule=rule family=\"ipv4\" source address=\"%s\" port port=\"%d\" protocol=\"tcp\" accept", action, p.Source, p.Port)}
	if permanent {
		args = append(args, "--permanent")
	}
	out, e := command(ctx, "firewall-cmd", args...)
	if e != nil && action == "query" && out == "no" {
		return false, nil
	}
	if e != nil {
		return false, fmt.Errorf("firewalld %s failed: %w", action, e)
	}
	return true, nil
}
func (p Platform) Observe(ctx context.Context) (string, error) {
	switch p.Kind {
	case "deb", "rpm":
		var out string
		var e error
		if p.Kind == "deb" {
			out, e = command(ctx, "dpkg-query", "-W", "-f=${db:Status-Status} ${Version}", p.Name)
			if e == nil && !strings.HasPrefix(out, "installed ") {
				return "", errors.New("package not fully installed")
			}
			out = strings.TrimPrefix(out, "installed ")
		} else {
			out, e = command(ctx, "rpm", "-q", "--qf", "%{VERSION}-%{RELEASE}", p.Name)
		}
		if e != nil {
			var ex *exec.ExitError
			if errors.As(e, &ex) && ex.ExitCode() == 1 && (strings.Contains(string(ex.Stderr), "no packages found") || strings.Contains(out, "is not installed")) {
				return "absent", nil
			}
			return "", fmt.Errorf("cannot query %s package: %w", p.Kind, e)
		}
		return out, nil
	case "firewalld":
		live, e := p.firewall(ctx, "query", false)
		if e != nil {
			return "", e
		}
		boot, e := p.firewall(ctx, "query", true)
		if e != nil {
			return "", e
		}
		if live && boot {
			return "ready", nil
		}
		return fmt.Sprintf("runtime=%t permanent=%t", live, boot), nil
	case "time":
		return command(ctx, "timedatectl", "show", "--property=NTPSynchronized", "--value")
	case "tcp":
		c, e := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(p.Address, fmt.Sprint(p.Port)))
		if e != nil {
			return "", e
		}
		c.Close()
		return "ready", nil
	case "journal", "service":
		name := p.Name
		if p.Kind == "journal" {
			name = "systemd-journald.service"
		}
		v, e := service(name).Observe(ctx)
		if e != nil {
			return "", e
		}
		if strings.HasPrefix(v, "active:") {
			return "ready", nil
		}
		return v, nil
	}
	return "", errors.New("unknown policy")
}
func (p Platform) Target(current string) (string, error) {
	switch p.Kind {
	case "deb", "rpm":
		if current == "absent" || current == p.Version {
			return p.Version, nil
		}
	case "service":
		return "ready", nil
	case "firewalld":
		if p.Allow || current == "ready" {
			return "ready", nil
		}
	case "time":
		if current == "yes" || current == "no" && p.Name != "" {
			return "yes", nil
		}
	case "journal", "tcp":
		if current == "ready" {
			return current, nil
		}
	}
	return "", fmt.Errorf("%s policy not satisfied (current %s), refusing replacement", p.Key(), current)
}
func (p Platform) Apply(ctx context.Context, t Task, body io.Reader) error {
	target, e := p.Target(t.Before)
	if e != nil || target != t.Target || target == t.Before || t.Action != "ensure" {
		return errors.New("invalid platform action")
	}
	switch p.Kind {
	case "service", "time":
		if _, e := command(ctx, "systemctl", "start", p.Name); e != nil || p.Kind == "service" {
			return e
		}
		for {
			v, e := p.Observe(ctx)
			if e != nil || v == "yes" {
				return e
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
		}
	case "firewalld":
		for _, boot := range []bool{true, false} {
			yes, e := p.firewall(ctx, "query", boot)
			if e != nil {
				return e
			}
			if !yes {
				if _, e = p.firewall(ctx, "add", boot); e != nil {
					return e
				}
			}
		}
		return nil
	case "rpm", "deb":
		f, e := os.CreateTemp("", "ed-package-*."+p.Kind)
		if e != nil {
			return e
		}
		defer os.Remove(f.Name())
		h := sha256.New()
		_, e = io.Copy(io.MultiWriter(f, h), body)
		if e = errors.Join(e, f.Close()); e != nil {
			return e
		}
		if fmt.Sprintf("%x", h.Sum(nil)) != p.Hash {
			return errors.New("package hash mismatch")
		}
		if p.Kind == "rpm" {
			info, e := command(ctx, "rpm", "-qp", "--qf", "%{NAME} %{VERSION}-%{RELEASE}", f.Name())
			if e != nil || info != p.Name+" "+p.Version {
				return errors.New("rpm identity mismatch")
			}
			_, e = command(ctx, "rpm", "-i", f.Name())
			return e
		}
		for field, v := range map[string]string{"Package": p.Name, "Version": p.Version} {
			info, e := command(ctx, "dpkg-deb", "-f", f.Name(), field)
			if e != nil || info != v {
				return errors.New("deb identity mismatch")
			}
		}
		_, e = command(ctx, "dpkg", "--no-act", "-i", f.Name())
		if e != nil {
			return e
		}
		_, e = command(ctx, "dpkg", "--force-confold", "-i", f.Name())
		return e
	}
	return errors.New("read-only platform check")
}
