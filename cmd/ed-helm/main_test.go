package main

import (
	"easydeploy/pkg/plugin"
	"slices"
	"testing"
)

func TestGraph(t *testing.T) {
	for _, tc := range []struct {
		deps []string
		bad  bool
	}{{[]string{"metrics"}, false}, {[]string{"missing"}, true}, {[]string{"ui"}, true}} {
		a := spec{Name: "ui", DependsOn: tc.deps}
		b := spec{Name: "metrics"}
		m := manager{opts: options{Releases: []spec{a, b}}, specs: map[string]spec{"ui": a, "metrics": b}}
		if e := m.sort(); (e != nil) != tc.bad {
			t.Fatal(e)
		}
		if !tc.bad && !slices.Equal(m.order, []string{"metrics", "ui"}) {
			t.Fatal(m.order)
		}
	}
}
func TestChanged(t *testing.T) {
	keys := changed(map[string]any{"a": 1, "b": true, "d": "old"}, map[string]any{"a": 1, "c": 3, "d": "new"})
	if !slices.Equal(keys, []string{"b", "c", "d"}) {
		t.Fatal(keys)
	}
}
func TestPlanSafety(t *testing.T) {
	m := manager{req: plugin.Request{Operation: "upgrade"}, order: []string{"a"}, observed: map[string]info{"a": {Status: "deployed", Revision: 1}}}
	if e := m.plan(); e != nil || len(m.steps) > 0 {
		t.Fatal(e, m.steps)
	}
	for _, i := range []info{{Status: "pending-upgrade", Revision: 3}, {Status: "absent"}} {
		m.observed["a"] = i
		if m.plan() == nil {
			t.Fatal("unsafe upgrade")
		}
	}
}
