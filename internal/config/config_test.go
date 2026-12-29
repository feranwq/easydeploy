package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestExamples(t *testing.T) {
	files, _ := filepath.Glob("../../examples/*.yaml")
	if len(files) < 6 {
		t.Fatal(files)
	}
	for _, p := range files {
		t.Run(filepath.Base(p), func(t *testing.T) {
			a, e := Load(p)
			if e != nil {
				t.Fatal(e)
			}
			b, _ := Load(p)
			if !reflect.DeepEqual(a, b) {
				t.Fatal("not deterministic")
			}
			if a.Name == "external-db" && a.Components[0].Config["endpoint"] != "db.example.org:3306" {
				t.Fatal(a)
			}
		})
	}
}

func TestNormalize(t *testing.T) {
	b, _ := os.ReadFile("../../examples/ha.yaml")
	a, e := Parse(strings.NewReader(string(b)))
	if e != nil {
		t.Fatal(e)
	}
	s := strings.Replace(string(b), "[n1, n2, n3]", "[n3, n1, n2]", 1)
	lines := strings.Split(s, "\n")
	lines[6], lines[7] = lines[7], lines[6]
	x, e := Parse(strings.NewReader(strings.Join(lines, "\n")))
	if e != nil || !reflect.DeepEqual(a, x) || a.Connection.Port != 22 || len(a.Components[0].Nodes) != 3 {
		t.Fatal(x, e)
	}
}

func TestReject(t *testing.T) {
	b, _ := os.ReadFile("../../examples/ha.yaml")
	for _, tc := range [][2]string{{"n2, address", "n1, address"}, {"192.0.2.12", "192.0.2.11"}, {"@data", "@missing"}, {"n1, n2", "missing, n2"}, {"become: sudo", "password: do-not-log"}, {"user: deploy", "user: deploy, user: root"}, {"user: deploy", "port: 65536"}, {"type: redis", "type: redis, dependsOn: [other]"}, {"type: redis", "type: redis, bad: do-not-log"}, {"mode: sentinel", "mode: sentinel\n---\nx: 1"}} {
		t.Run(tc[1], func(t *testing.T) {
			_, e := Parse(strings.NewReader(strings.Replace(string(b), tc[0], tc[1], 1)))
			if e == nil || strings.Contains(e.Error(), "do-not-log") {
				t.Fatalf("%v", e)
			}
		})
	}
}

func TestRedact(t *testing.T) {
	b, _ := os.ReadFile("../../examples/external-db.yaml")
	x, e := Parse(strings.NewReader(string(b)))
	out, _ := json.Marshal(x)
	if e != nil || strings.Contains(string(out), "secrets/db") {
		t.Fatal(e)
	}
}
