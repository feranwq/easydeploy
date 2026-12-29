package engine

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"
)

type Progress struct {
	Status   string
	Attempt  int
	Observed string
}
type Run struct {
	ID       string
	Plan     Plan
	Approved string
	Status   string
	Steps    map[string]Progress
}

func (s *Store) LoadRun(id string) (Run, error) { var r Run; e := s.load("runs", id, &r); return r, e }
func (ss *Session) record(r *Run, st Step, status, value string) error {
	prev := r.Steps[st.ID]
	prev.Status = status
	prev.Observed = value
	if status == "running" {
		prev.Attempt++
	}
	r.Steps[st.ID] = prev
	if (status == "succeeded" || status == "skipped") && st.Type != "health" && st.Type != "probe" {
		if st.Type == "platform" || st.Type == "sysctl" && (st.Tuning.Remove || strings.HasPrefix(st.Note, "skipped:")) {
			delete(ss.Store.Owners, st.Key())
		} else if st.Action == "uninstall" || st.Type == "daemon" && st.Target == "absent" {
			delete(ss.Store.Owners, st.Key())
			if ss.Store.Retained == nil {
				ss.Store.Retained = map[string]string{}
			}
			ss.Store.Retained[st.Key()] = st.DefinitionHash
		} else {
			ss.Store.Owners[st.Key()] = value
			delete(ss.Store.Retained, st.Key())
		}
	}
	return ss.Store.save(r, &Event{At: time.Now().UTC(), Run: r.ID, Step: st.ID, Status: status, Attempt: prev.Attempt})
}

func satisfied(st Step, v string) bool {
	if st.Type == "service" {
		return strings.HasPrefix(v, "active:") && (st.Action == "noop" || v != st.Before)
	}
	return v == st.Target
}
func done(p Progress) bool { return p.Status == "succeeded" || p.Status == "skipped" }

// Validate every critical precondition before admitting the first write.
// An interrupted restart with an unchanged invocation is never replayed blindly.
func (ss *Session) recheck(ctx context.Context, r *Run, resume bool) error {
	for _, st := range r.Plan.Steps {
		if st.Type == "probe" || st.Type == "health" {
			continue
		}
		v, e := ss.call(ctx, st, "observe")
		if e != nil {
			return fmt.Errorf("%s: %w", st.ID, e)
		}
		p := r.Steps[st.ID]
		switch {
		case done(p):
			if v != p.Observed {
				return fmt.Errorf("%w: %s changed", Stale, st.ID)
			}
		case resume && (p.Status == "running" || p.Status == "unknown" || p.Status == "retry"):
			if p.Status == "running" {
				if e = ss.record(r, st, "unknown", ""); e != nil {
					return e
				}
			}
			if satisfied(st, v) {
				if e = ss.record(r, st, "succeeded", v); e != nil {
					return e
				}
			} else if st.Type == "daemon" && (v == "staged" || v == "inactive") {
				// The runner has verified the full immutable payload. Continue activation only.
				if e = ss.record(r, st, "retry", v); e != nil {
					return e
				}
			} else if v != st.Before || st.Type == "service" {
				return fmt.Errorf("%w: %s", Manual, st.ID)
			}
		case v != st.Before:
			return fmt.Errorf("%w: %s", Stale, st.ID)
		}
	}
	return nil
}

func (ss *Session) Start(ctx context.Context, approval string, onStart func(string)) (Run, error) {
	p := ss.Plan
	r := Run{ID: p.Environment + "~" + rand.Text(), Plan: p, Approved: approval, Status: "running", Steps: map[string]Progress{}}
	if approval != p.Digest() {
		return r, errors.New("approval must match the plan digest")
	}
	if ss.Store.Active != "" {
		return r, fmt.Errorf("unfinished run: resume %s", ss.Store.Active)
	}
	if e := ss.Store.Validate(p); e != nil {
		return r, e
	}
	for _, st := range p.Steps {
		r.Steps[st.ID] = Progress{Status: "pending"}
	}
	if e := ss.recheck(ctx, &r, false); e != nil {
		return r, e
	}
	ss.Store.Generation++
	ss.Store.Active = r.ID
	for n, b := range p.Bindings {
		ss.Store.Bindings[n] = b
	}
	if e := ss.Store.save(&r, nil); e != nil {
		return r, e
	}
	onStart(r.ID)
	e := ss.dispatch(ctx, &r)
	return r, e
}

func (ss *Session) Resume(ctx context.Context, r *Run) error {
	if r.Approved != r.Plan.Digest() || ss.Store.Active != r.ID || ss.Store.Generation != r.Plan.Generation+1 {
		return Stale
	}
	if e := ss.recheck(ctx, r, true); e != nil {
		return e
	}
	for _, st := range r.Plan.Steps {
		if st.Type == "probe" || st.Type == "health" {
			p := r.Steps[st.ID]
			p.Status = "pending"
			r.Steps[st.ID] = p
		}
	}
	r.Status = "running"
	return ss.dispatch(ctx, r)
}

type result struct {
	step  Step
	value string
	err   error
}

func (ss *Session) perform(ctx context.Context, st Step) result {
	if st.Action == "noop" {
		v, e := ss.call(ctx, st, "observe")
		if e == nil && v != st.Before {
			e = Stale
		}
		return result{st, v, e}
	}
	v, e := ss.call(ctx, st, st.Action)
	if e == nil && !satisfied(st, v) {
		e = errors.New("verification failed")
	}
	return result{st, v, e}
}

// Only the coordinator writes the journal. Workers never mutate run state.
func (ss *Session) dispatch(ctx context.Context, r *Run) error {
	if ss.Parallel < 1 {
		return errors.New("invalid concurrency")
	}
	ch := make(chan result, ss.Parallel)
	busy := map[string]bool{}
	active := 0
	var failure error
	for {
		if failure == nil {
			failure = ctx.Err()
		}
		remaining := false
		for _, st := range r.Plan.Steps {
			p := r.Steps[st.ID]
			if done(p) {
				continue
			}
			remaining = true
			if failure != nil || active >= ss.Parallel || busy[st.Node] || p.Status == "running" {
				continue
			}
			ready := true
			for _, dep := range st.Depends {
				if !done(r.Steps[dep]) {
					ready = false
				}
			}
			if !ready {
				continue
			}
			if p.Status == "retry" {
				st.Before = p.Observed
				if st.Action == "install" {
					st.Action = "activate"
				}
			}
			if e := ss.record(r, st, "running", ""); e != nil {
				failure = e
				break
			}
			busy[st.Node] = true
			active++
			go func() { ch <- ss.perform(ctx, st) }()
		}
		if active == 0 {
			if remaining && failure == nil {
				failure = errors.New("no runnable step")
			}
			break
		}
		out := <-ch
		active--
		st := out.step
		delete(busy, st.Node)
		status := "succeeded"
		if st.Action == "noop" {
			status = "skipped"
		}
		if out.err != nil {
			status = "unknown"
			if st.Type == "probe" || st.Type == "health" || st.Action == "noop" {
				status = "failed"
			}
			failure = errors.Join(failure, fmt.Errorf("%s: %w", st.ID, out.err))
		}
		if e := ss.record(r, st, status, out.value); e != nil {
			failure = errors.Join(failure, e)
		}
	}
	if failure != nil {
		r.Status = "failed"
		for _, st := range r.Plan.Steps {
			if r.Steps[st.ID].Status == "pending" {
				if e := ss.record(r, st, "blocked", ""); e != nil {
					return errors.Join(failure, e)
				}
			}
		}
	} else {
		r.Status = "succeeded"
		ss.Store.Active = ""
	}
	return errors.Join(failure, ss.Store.save(r, nil))
}
