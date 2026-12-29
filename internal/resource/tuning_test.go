package resource

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func num(v int64) *int64 { return &v }
func TestMerge(t *testing.T) {
	for _, c := range []struct {
		name    string
		claims  []Claim
		want    int64
		problem string
	}{
		{"floors", []Claim{{Minimum: num(20)}, {Minimum: num(24)}}, 24, ""},
		{"ceilings", []Claim{{Maximum: num(9)}, {Maximum: num(8)}}, 8, ""},
		{"inside", []Claim{{Minimum: num(5), Maximum: num(11)}}, 10, ""},
		{"exact", []Claim{{Minimum: num(1)}, {Maximum: num(14)}, {Exact: num(14)}}, 14, ""},
		{"customer", []Claim{{Source: "base", Severity: "recommended", Exact: num(12)}, {Source: "customer", Severity: "recommended", Exact: num(13)}}, 13, "overridden"},
		{"required", []Claim{{Minimum: num(25)}, {Source: "customer", Severity: "recommended", Exact: num(20)}}, 25, "overridden"},
		{"disjoint", []Claim{{Minimum: num(15)}, {Maximum: num(14)}}, 0, "conflict"},
		{"two exact", []Claim{{Exact: num(22)}, {Exact: num(12)}}, 0, "conflict"},
	} {
		t.Run(c.name, func(t *testing.T) {
			rule := Tuning{Key: "net.core.somaxconn", Owner: "qa", Claims: c.claims}
			got, note, e := rule.Target(encode(snapshot{Value: 10}))
			if e != nil {
				if c.problem != "conflict" || !strings.Contains(e.Error(), c.problem) {
					t.Fatal(e)
				}
				return
			}
			if !strings.Contains(note, c.problem) || !strings.Contains(got, "\"Value\":"+strings.TrimSpace(encode(c.want))+",") {
				t.Fatal(got, note)
			}
			again, _, e := rule.Target(got)
			if e != nil || again != got {
				t.Fatal("non-idempotent", e)
			}
		})
	}
}
func TestSysctlLifecycle(t *testing.T) {
	for _, tc := range []struct {
		name           string
		restore, drift bool
		want           string
	}{
		{"restore", true, false, "10"}, {"retain", false, false, "25"}, {"external", true, true, "42"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, e := filepath.EvalSymlinks(t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			a := sysctl{Tuning{Key: "vm.max_map_count", Owner: "a", Claims: []Claim{{ID: "floor", Minimum: num(20), Restore: tc.restore}}}, root}
			b := sysctl{Tuning{Key: a.Key, Owner: "b", Claims: []Claim{{ID: "exact", Exact: num(25), Restore: true}}}, root}
			proc, path := a.paths()
			for _, dir := range []string{filepath.Dir(proc), filepath.Dir(path)} {
				if e := os.MkdirAll(dir, 0700); e != nil {
					t.Fatal(e)
				}
			}
			set := func(path, v string) {
				if e := os.WriteFile(path, []byte(v), 0600); e != nil {
					t.Fatal(e)
				}
			}
			ctx := context.Background()
			v, e := a.Observe(ctx)
			if v != "missing" || e != nil {
				t.Fatal(v, e)
			}
			if _, _, e = a.Target(v); e == nil {
				t.Fatal("required missing")
			}
			set(proc, "10")
			set(path, "customer")
			if _, e = a.Observe(ctx); e == nil {
				t.Fatal("unmanaged file accepted")
			}
			os.Remove(path)
			plan := func(r sysctl) Task {
				before, e := r.Observe(ctx)
				if e != nil {
					t.Fatal(e)
				}
				after, _, e := r.Target(before)
				if e != nil {
					t.Fatal(e)
				}
				return Task{Before: before, Target: after, Action: "tune"}
			}
			apply := func(r sysctl) {
				task := plan(r)
				if e := r.Apply(ctx, task, nil); e != nil {
					t.Fatal(e)
				}
				if v, e := r.Observe(ctx); e != nil || v != task.Target {
					t.Fatal(v, e)
				}
			}
			stale := plan(b)
			apply(a)
			if e := b.Apply(ctx, stale, nil); e == nil {
				t.Fatal("accepted stale observation")
			}
			apply(b)
			raw, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			set(path, strings.Replace(string(raw), "\"Original\":10", "\"Original\":90", 1))
			if _, e = a.Observe(ctx); e == nil {
				t.Fatal("modified restore value accepted")
			}
			set(path, string(raw))
			if !a.Owned(mustObserve(t, a)) {
				t.Fatal("owner lost")
			}
			a.Remove = true
			apply(a)
			if tc.drift {
				set(proc, "42")
				if _, _, e = b.Target(mustObserve(t, b)); e == nil {
					t.Fatal("missed drift")
				}
			}
			b.Remove = true
			apply(b)
			if _, e = os.Stat(path); !os.IsNotExist(e) {
				t.Fatal("fragment retained")
			}
			data, _ := os.ReadFile(proc)
			if strings.TrimSpace(string(data)) != tc.want {
				t.Fatal(string(data))
			}
		})
	}
}
func mustObserve(t *testing.T, r sysctl) string {
	t.Helper()
	v, e := r.Observe(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	return v
}

func TestPlatformGuards(t *testing.T) {
	for _, p := range []Platform{
		{Kind: "firewalld", Zone: "public", Source: "0.0.0.0/0", Port: 80},
		{Kind: "service", Name: "--all.service"}, {Kind: "rpm", Name: "x", Version: "2", Artifact: "../x.rpm"},
		{Kind: "tcp", Address: "host", Port: 99},
	} {
		if p.Validate() == nil {
			t.Fatal(p)
		}
	}
	p := Platform{Kind: "firewalld", Zone: "public", Source: "192.0.2.0/24", Port: 6379}
	if p.Validate() != nil {
		t.Fatal(p)
	}
	if _, e := p.Target("closed"); e == nil {
		t.Fatal("implicit firewall edit")
	}
	for _, kind := range []string{"deb", "rpm"} {
		p = Platform{Kind: kind, Name: "x", Version: "2", Artifact: "x." + kind}
		if _, e := p.Target("1"); e == nil {
			t.Fatal("replacing installed version")
		}
		if e := p.Apply(context.Background(), Task{Before: "absent", Target: "2", Action: "ensure"}, strings.NewReader("changed")); e == nil || !strings.Contains(e.Error(), "hash mismatch") {
			t.Fatal(e)
		}
	}
}
