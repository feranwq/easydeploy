package engine

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"easydeploy/internal/artifact"
	"easydeploy/internal/config"
	"easydeploy/internal/resource"
	"easydeploy/pkg/api"
)

func setup(t *testing.T) (*Session, string) {
	t.Helper()
	dir := t.TempDir()
	db, e := Open(dir, "test")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(db.Close)
	hash := artifact.Sum([]byte("desired"))
	in := filepath.Join(dir, "input")
	os.Mkdir(in, 0700)
	if e = os.WriteFile(filepath.Join(in, "data"), []byte("desired"), 0600); e != nil {
		t.Fatal(e)
	}
	key := filepath.Join(dir, "key")
	if e = artifact.Keygen(key); e != nil {
		t.Fatal(e)
	}
	if e = artifact.Build(in, filepath.Join(dir, "bundle"), key); e != nil {
		t.Fatal(e)
	}
	bundle, e := artifact.Verify(filepath.Join(dir, "bundle"), key+".pub", filepath.Join(dir, "cache"))
	if e != nil {
		t.Fatal(e)
	}
	dst := filepath.Join(dir, "target")
	p := Plan{Environment: "test", UUID: db.UUID, Version: api.Version, Steps: []Step{
		{Spec: resource.Spec{Type: "file", Node: "n", ID: "file", Path: dst, Artifact: "data"}, Target: hash},
		{Spec: resource.Spec{Type: "service", Node: "n", ID: "svc", Unit: "test.service", Depends: []string{"file"}}},
		{Spec: resource.Spec{Type: "health", Node: "n", ID: "probe", Port: 1234, Depends: []string{"svc"}}},
	}}
	return &Session{Store: db, Plan: p, Parallel: 2, Timeout: time.Second, Bundle: bundle}, dir
}
func prepareTest(t *testing.T, s *Session) {
	t.Helper()
	if e := s.Diff(t.Context()); e != nil {
		t.Fatal(e)
	}
	if e := s.Store.Register(s.Plan, filepath.Join(s.Store.Dir, s.Plan.Digest())); e != nil {
		t.Fatal(e)
	}
}
func TestRecovery(t *testing.T) {
	for _, cut := range []string{"file", "svc", "probe"} {
		t.Run(cut, func(t *testing.T) {
			s, dir := setup(t)
			state := "active:first"
			calls := map[string]int{}
			s.Do = func(ctx context.Context, q resource.Task, r io.Reader) (string, error) {
				var v string
				var e error
				switch q.Spec.Type {
				case "file":
					v, e = resource.Execute(ctx, q, r)
				case "service":
					if q.Action == "restart" {
						state = "active:second"
					}
					v = state
				case "health":
					v = "open"
				}
				if q.Action != "observe" {
					calls[q.Spec.ID]++
					if q.Spec.ID == cut && calls[cut] == 1 {
						return "", errors.New("lost response")
					}
				}
				return v, e
			}
			prepareTest(t, s)
			if s.Plan.Changes() != 2 {
				t.Fatal(s.Plan)
			}
			run, e := s.Start(t.Context(), s.Plan.Digest(), func(string) {})
			if e == nil || run.Status != "failed" {
				t.Fatal(run, e)
			}
			if cut != "probe" && run.Steps["probe"].Status != "blocked" {
				t.Fatal(run)
			}
			s.Store.Close()
			store, e := Open(dir, "test")
			if e != nil {
				t.Fatal(e)
			}
			s.Store = store
			defer store.Close()
			saved, e := store.LoadRun(run.ID)
			if e != nil {
				t.Fatal(e)
			}
			if e = s.Resume(t.Context(), &saved); e != nil {
				t.Fatal(e)
			}
			if calls["svc"] != 1 || calls["file"] != 1 || saved.Status != "succeeded" {
				t.Fatal(calls, saved)
			}
			if !errors.Is(store.Validate(s.Plan), Stale) {
				t.Fatal("old plan accepted")
			}
			s.Plan.Generation = store.Generation
			prepareTest(t, s)
			if s.Plan.Changes() != 0 {
				t.Fatal(s.Plan)
			}
			if _, e = s.Start(t.Context(), s.Plan.Digest(), func(string) {}); e != nil {
				t.Fatal(e)
			}
			if calls["svc"] != 1 || calls["file"] != 1 {
				t.Fatal(calls)
			}
			dst := s.Plan.Steps[0].Path
			os.WriteFile(dst, []byte("drift"), 0600)
			s.Plan.Generation = store.Generation
			prepareTest(t, s)
			if !s.Plan.Steps[0].Drift || s.Plan.Changes() != 2 {
				t.Fatal(s.Plan)
			}
			os.WriteFile(dst, []byte("another change"), 0600)
			if _, e = s.Start(t.Context(), s.Plan.Digest(), func(string) {}); !errors.Is(e, Stale) {
				t.Fatal(e)
			}
		})
	}
}
func TestLockAndBundle(t *testing.T) {
	s, dir := setup(t)
	if other, e := Open(dir, "test"); e == nil {
		other.Close()
		t.Fatal("second writer")
	}
	hash := s.Bundle.Files["data"]
	for _, path := range []string{"manifest.sig", hash, "manifest.json"} {
		f := filepath.Join(dir, "bundle", path)
		old, _ := os.ReadFile(f)
		os.WriteFile(f, []byte("bad"), 0600)
		if _, e := artifact.Verify(filepath.Dir(f), filepath.Join(dir, "key.pub"), filepath.Join(dir, "cache")); e == nil {
			t.Fatal("accepted corruption", path)
		}
		os.WriteFile(f, old, 0600)
	}
	os.Remove(filepath.Join(dir, "bundle", hash))
	if _, e := artifact.Verify(filepath.Join(dir, "bundle"), filepath.Join(dir, "key.pub"), filepath.Join(dir, "cache")); e == nil {
		t.Fatal("used warm cache")
	}
}
func TestDAG(t *testing.T) {
	a := resource.Spec{Type: "health", ID: "a", Node: "one", Port: 100, Depends: []string{"b"}}
	b := resource.Spec{Type: "health", ID: "b", Node: "one", Port: 101}
	d := config.Deployment{Nodes: []config.Node{{Name: "one"}}, Resources: []resource.Spec{a, b}}
	order, e := Order(d)
	if e != nil || !reflect.DeepEqual(order, []resource.Spec{b, a}) {
		t.Fatal(order, e)
	}
	d.Resources[1].Depends = []string{"a"}
	if _, e = Order(d); e == nil || !strings.Contains(e.Error(), "a -> b -> a") {
		t.Fatal(e)
	}
	d.Resources[1].Port = 100
	if _, e = Order(d); e == nil || !strings.Contains(e.Error(), "conflict") {
		t.Fatal(e)
	}
}
func TestParallelAndTimeout(t *testing.T) {
	s, _ := setup(t)
	s.Plan.Steps = nil
	for i, n := range []string{"a", "b", "c", "a"} {
		s.Plan.Steps = append(s.Plan.Steps, Step{Spec: resource.Spec{ID: string(rune('A' + i)), Node: n, Type: "health", Port: 10 + i}})
	}
	// Hold the first worker until the second enters. A sleep here makes
	// SQLite latency under load determine whether we observe concurrency.
	s.Timeout = 5 * time.Second
	var active, maxSeen, entered atomic.Int32
	gate := make(chan struct{})
	s.Do = func(ctx context.Context, q resource.Task, _ io.Reader) (string, error) {
		if q.Action == "observe" {
			return "open", nil
		}
		a := active.Add(1)
		defer active.Add(-1)
		if entered.Add(1) == 2 {
			close(gate)
		}
		for old := maxSeen.Load(); a > old && !maxSeen.CompareAndSwap(old, a); old = maxSeen.Load() {
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-gate:
			return "open", nil
		}
	}
	prepareTest(t, s)
	if _, e := s.Start(t.Context(), s.Plan.Digest(), func(string) {}); e != nil || maxSeen.Load() != 2 {
		t.Fatal(e, maxSeen.Load())
	}
	s.Plan.Generation++
	gate = make(chan struct{})
	s.Timeout = time.Millisecond
	prepareTest(t, s)
	if _, e := s.Start(t.Context(), s.Plan.Digest(), func(string) {}); !errors.Is(e, context.DeadlineExceeded) {
		t.Fatal(e)
	}
}
func TestApprovalAndManualRecovery(t *testing.T) {
	s, _ := setup(t)
	s.Plan.Steps = s.Plan.Steps[1:2]
	s.Plan.Steps[0].Depends = nil
	count := 0
	s.Do = func(ctx context.Context, q resource.Task, r io.Reader) (string, error) {
		if q.Action == "observe" {
			return "inactive", nil
		}
		count++
		return "", errors.New("lost response")
	}
	prepareTest(t, s)
	if _, e := s.Start(t.Context(), "wrong", func(string) {}); e == nil || count != 0 {
		t.Fatal("missing approval")
	}
	p := s.Plan
	p.Version = "modified"
	if !errors.Is(s.Store.Validate(p), Stale) {
		t.Fatal("modified plan accepted")
	}
	r, e := s.Start(t.Context(), s.Plan.Digest(), func(string) {})
	if e == nil || count != 1 {
		t.Fatal(e, count)
	}
	if e = s.Resume(t.Context(), &r); !errors.Is(e, Manual) || count != 1 {
		t.Fatal(e, count)
	}
	if s.Store.Abandon(r.ID, "wrong") == nil {
		t.Fatal("missing abandon approval")
	}
	if e = s.Store.Abandon(r.ID, r.Approved); e != nil || s.Store.Active != "" {
		t.Fatal(e)
	}
}

func TestUnmanagedAndOrphan(t *testing.T) {
	s, _ := setup(t)
	s.Do = func(context.Context, resource.Task, io.Reader) (string, error) { return "existing", nil }
	if e := s.Diff(t.Context()); e == nil || !strings.Contains(e.Error(), "unmanaged") {
		t.Fatal(e)
	}
	s.Store.Owners["old"] = "some-hash"
	s.Plan.Steps = nil
	if e := s.Diff(t.Context()); e != nil || !reflect.DeepEqual(s.Plan.Orphans, []string{"old"}) {
		t.Fatal(e, s.Plan)
	}
}
