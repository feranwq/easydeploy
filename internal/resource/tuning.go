package resource

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
)

// A claim belongs to an environment UUID and is further qualified by instance
// and policy ID. Keep all claims in the same atomic drop-in as the boot value.
type Claim struct {
	ID                                        string
	Component, Source, Reason, Risk, Severity string
	Minimum, Maximum, Exact                   *int64
	Restore                                   bool
}
type Tuning struct {
	Key, Owner string
	Claims     []Claim
	Remove     bool
}
type ledger struct {
	Original, Written int64
	Restore           bool
	Owners            map[string][]Claim
}
type snapshot struct {
	Value  int64
	Ledger *ledger
}

func encode(v any) string { b, _ := json.Marshal(v); return string(b) }

var errReadback = errors.New("sysctl readback mismatch")
var keys = strings.Fields("fs.aio-max-nr fs.file-max fs.inotify.max_user_watches fs.nr_open kernel.pid_max net.core.netdev_max_backlog net.core.somaxconn net.ipv4.tcp_fin_timeout net.ipv4.tcp_max_syn_backlog net.ipv4.tcp_max_tw_buckets net.ipv4.tcp_slow_start_after_idle net.ipv4.tcp_tw_reuse net.netfilter.nf_conntrack_max net.nf_conntrack_max vm.swappiness vm.overcommit_memory vm.max_map_count net.ipv4.tcp_keepalive_time net.ipv4.tcp_keepalive_probes net.ipv4.tcp_keepalive_intvl net.ipv6.conf.all.disable_ipv6 net.ipv6.conf.default.disable_ipv6")

func (t Tuning) Validate() error {
	if !slices.Contains(keys, t.Key) || t.Owner == "" || len(t.Claims) == 0 {
		return errors.New("unsupported sysctl or empty owner/claims")
	}
	for _, c := range t.Claims {
		lo, hi := interval(c)
		if lo < 0 || hi < 0 {
			return fmt.Errorf("negative constraint %s", c.ID)
		}
		switch t.Key {
		case "vm.overcommit_memory", "net.ipv4.tcp_tw_reuse":
			if lo > 2 || c.Maximum != nil && hi > 2 {
				return fmt.Errorf("invalid mode %s", c.ID)
			}
		case "net.ipv4.tcp_slow_start_after_idle", "net.ipv6.conf.all.disable_ipv6", "net.ipv6.conf.default.disable_ipv6":
			if lo > 1 || c.Maximum != nil && hi > 1 {
				return fmt.Errorf("invalid boolean %s", c.ID)
			}
		}
		if c.Minimum == nil && c.Maximum == nil && c.Exact == nil || c.Exact != nil && (c.Minimum != nil || c.Maximum != nil) || c.Minimum != nil && c.Maximum != nil && *c.Minimum > *c.Maximum {
			return fmt.Errorf("invalid constraint %s", c.ID)
		}
	}
	return nil
}
func interval(c Claim) (int64, int64) {
	if c.Exact != nil {
		return *c.Exact, *c.Exact
	}
	var a, b int64 = 0, math.MaxInt64
	if c.Minimum != nil {
		a = *c.Minimum
	}
	if c.Maximum != nil {
		b = *c.Maximum
	}
	return a, b
}
func bounds(owners map[string][]Claim) (int64, int64, string, error) {
	type entry struct {
		name   string
		rank   int
		lo, hi int64
	}
	var all []entry
	for k, cs := range owners {
		for _, c := range cs {
			rank := 0
			if c.Severity == "recommended" {
				rank = 2
				if c.Source == "customer" {
					rank = 1
				}
			}
			a, b := interval(c)
			all = append(all, entry{fmt.Sprintf("%s/%s/%s/%s[%d,%d]", k, c.Component, c.Source, c.ID, a, b), rank, a, b})
		}
	}
	sort.Slice(all, func(i, j int) bool {
		return all[i].rank < all[j].rank || all[i].rank == all[j].rank && all[i].name < all[j].name
	})
	var lo, hi int64 = 0, math.MaxInt64
	var skipped, sources []string
	for _, x := range all {
		if x.rank > 0 && (x.lo > hi || x.hi < lo) {
			skipped = append(skipped, x.name)
			continue
		}
		lo = max(lo, x.lo)
		hi = min(hi, x.hi)
		sources = append(sources, x.name)
	}
	if lo > hi {
		return 0, 0, "", fmt.Errorf("required constraints conflict: %s", strings.Join(sources, ", "))
	}
	if len(skipped) > 0 {
		return lo, hi, "overridden recommendations: " + strings.Join(skipped, ", "), nil
	}
	return lo, hi, "", nil
}
func (t Tuning) Owned(v string) bool {
	var s snapshot
	if json.Unmarshal([]byte(v), &s) != nil || s.Ledger == nil {
		return false
	}
	return len(s.Ledger.Owners[t.Owner]) > 0
}
func (t Tuning) Target(before string) (string, string, error) {
	if e := t.Validate(); e != nil {
		return "", "", e
	}
	if before == "missing" || before == "read-only" {
		for _, c := range t.Claims {
			if !t.Remove && c.Severity != "recommended" {
				return "", "", fmt.Errorf("%s %s required by %s", t.Key, before, c.ID)
			}
		}
		if t.Remove && before == "read-only" {
			return "", "", errors.New("cannot release read-only sysctl")
		}
		return before, "skipped: " + before, nil
	}
	var s snapshot
	if json.Unmarshal([]byte(before), &s) != nil || s.Ledger != nil && len(s.Ledger.Owners) == 0 {
		return "", "", errors.New("invalid sysctl observation")
	}
	l := s.Ledger
	if l == nil {
		l = &ledger{Original: s.Value, Written: s.Value, Restore: true, Owners: map[string][]Claim{}}
		s.Ledger = l
	}
	if t.Remove {
		if _, ok := l.Owners[t.Owner]; !ok {
			return before, "no claim", nil
		}
		delete(l.Owners, t.Owner)
		if len(l.Owners) == 0 {
			note := "released, current value preserved"
			if s.Value == l.Written && l.Restore {
				s.Value = l.Original
				note = "restored original"
			}
			s.Ledger = nil
			return encode(s), note, nil
		}
	} else {
		l.Owners[t.Owner] = t.Claims
		for _, c := range t.Claims {
			l.Restore = l.Restore && c.Restore
		}
	}
	lo, hi, note, e := bounds(l.Owners)
	if e != nil {
		return "", "", fmt.Errorf("%s: %w", t.Key, e)
	}
	if s.Value != l.Written {
		if t.Remove {
			return encode(s), "drift preserved for remaining owners", nil
		}
		return "", "", fmt.Errorf("%s changed outside EasyDeploy (written %d, current %d)", t.Key, l.Written, s.Value)
	}
	s.Value = min(max(s.Value, lo), hi)
	l.Written = s.Value
	if len(encode(s)) > 24576 {
		return "", "", errors.New("too many sysctl owners")
	}
	return encode(s), note, nil
}

type sysctl struct {
	Tuning
	root string
}

func (r sysctl) paths() (string, string) {
	return filepath.Join(r.root, "proc/sys", strings.ReplaceAll(r.Key, ".", "/")), filepath.Join(r.root, "etc/sysctl.d", "99-zz-easydeploy-"+r.Key+".conf")
}
func (r sysctl) fragment(l *ledger) string {
	data := encode(l)
	return fmt.Sprintf("# EasyDeploy v1 %s\n# sha256 %x\n%s = %d\n", data, sha256.Sum256([]byte(data)), r.Key, l.Written)
}
func (r sysctl) Observe(ctx context.Context) (string, error) {
	proc, path := r.paths()
	if real, e := filepath.EvalSymlinks(filepath.Dir(path)); e != nil || real != filepath.Dir(path) {
		return "", errors.New("unsafe or missing sysctl.d")
	}
	var s snapshot
	if st, e := os.Lstat(path); !os.IsNotExist(e) {
		if e != nil || !st.Mode().IsRegular() || st.Size() > 32768 {
			return "", errors.New("unsafe sysctl fragment")
		}
		b, e := os.ReadFile(path)
		header, _, _ := strings.Cut(string(b), "\n")
		if e != nil || json.Unmarshal([]byte(strings.TrimPrefix(header, "# EasyDeploy v1 ")), &s.Ledger) != nil || s.Ledger == nil || len(s.Ledger.Owners) == 0 || r.fragment(s.Ledger) != string(b) {
			return "", errors.New("unmanaged or modified sysctl fragment")
		}
	}
	b, e := os.ReadFile(proc)
	if os.IsNotExist(e) && s.Ledger == nil {
		return "missing", nil
	}
	if e != nil {
		return "", e
	}
	s.Value, e = strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	if e != nil {
		return "", errors.New("expected scalar sysctl")
	}
	if s.Ledger == nil && syscall.Access(proc, 2) != nil {
		return "read-only", nil
	}
	return encode(s), nil
}
func atomicFragment(path, content string) error {
	if content == "" {
		return os.Remove(path)
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".ed-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	_, e = f.WriteString(content)
	if e = errors.Join(e, f.Sync(), f.Close()); e != nil {
		return e
	}
	return os.Rename(f.Name(), path)
}
func (r sysctl) Apply(ctx context.Context, t Task, _ io.Reader) error {
	proc, path := r.paths()
	lock, e := os.Open(filepath.Dir(path))
	if e != nil {
		return e
	}
	defer lock.Close()
	if e = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		return e
	}
	now, e := r.Observe(ctx)
	if e != nil {
		return e
	}
	want, _, e := r.Target(now)
	if e != nil || now != t.Before || want != t.Target || want == now || t.Action != "tune" {
		return errors.New("stale or invalid tuning task")
	}
	var old, next snapshot
	if json.Unmarshal([]byte(now), &old) != nil || json.Unmarshal([]byte(want), &next) != nil {
		return errors.New("invalid snapshot")
	}
	write := func(v int64) error {
		f, e := os.OpenFile(proc, os.O_WRONLY|os.O_TRUNC, 0)
		if e != nil {
			return e
		}
		_, e = fmt.Fprintln(f, v)
		if e = errors.Join(e, f.Close()); e != nil {
			return e
		}
		b, e := os.ReadFile(proc)
		if e != nil || strings.TrimSpace(string(b)) != strconv.FormatInt(v, 10) {
			return errReadback
		}
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if old.Value != next.Value {
		if e = write(next.Value); e != nil {
			// The kernel may clamp a value, or an administrator may have changed it.
			// Never blindly overwrite an unexpected readback.
			return e
		}
	}
	content := ""
	if next.Ledger != nil {
		content = r.fragment(next.Ledger)
	}
	if e = atomicFragment(path, content); e != nil && old.Value != next.Value {
		if b, err := os.ReadFile(proc); err == nil && strings.TrimSpace(string(b)) == strconv.FormatInt(next.Value, 10) {
			return errors.Join(e, write(old.Value))
		}
	}
	return e
}
