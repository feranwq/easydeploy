package engine

import (
	"easydeploy/internal/config"
	"easydeploy/pkg/api"
	"strings"
	"testing"
)

func TestPlatformMatrix(t *testing.T) {
	d, e := config.Parse(strings.NewReader(`apiVersion: easydeploy.io/v1alpha1
kind: Deployment
metadata: {name: demo}
spec:
  nodes: [{name: a, address: 192.0.2.1}, {name: b, address: 192.0.2.2}]
  components:
    - {name: cache, type: valkey, nodes: [a]}
  tuning:
    - {id: cn, os: kylin, arch: amd64, key: net.core.somaxconn, minimum: 1024, risk: low, reason: test, severity: required}
    - {id: second, component: cache, key: net.core.somaxconn, maximum: 2000, risk: low, reason: test, severity: required}
  platform:
    - {id: extra, os: openeuler, node: a, kind: rpm, name: extra, version: 1-1, artifact: extra.rpm}
`))
	if e != nil {
		t.Fatal(e)
	}
	for _, os := range []string{"Kylin", "openEuler", "rocky", "centos", "ubuntu", "debian"} {
		for _, arch := range []string{"arm64", "amd64"} {
			t.Run(os+"/"+arch, func(t *testing.T) {
				caps := map[string]api.Capability{}
				for k, v := range map[string]string{"init": "systemd", "systemdVersion": "252", "glibc234": "present", "libsystemd.so.0": "present", "libcrypto.so.3": "present", "libssl.so.3": "present", "packageDB": "rpm"} {
					caps[k] = api.Capability{Value: v}
				}
				f := api.Facts{OS: os, Arch: arch, Capabilities: caps}
				facts := map[string]api.Facts{"a": f, "b": f}
				files := map[string]string{"extra.rpm": "signed"}
				rules, e := policies(d, facts, "demo", files, false)
				if e != nil {
					t.Fatal(e)
				}
				count := 1
				if os == "openEuler" || os == "Kylin" && arch == "amd64" {
					count++
				}
				if len(rules) != count {
					t.Fatal(rules)
				}
				for _, s := range rules {
					if s.Tuning != nil && s.Node == "a" {
						want := 1
						if os == "Kylin" && arch == "amd64" {
							want = 2
						}
						if len(s.Tuning.Claims) != want {
							t.Fatal(s)
						}
					}
				}
				if os == "openEuler" {
					if _, e := policies(d, facts, "demo", nil, false); e == nil {
						t.Fatal("missing offline package")
					}
					caps["packageDB"] = api.Capability{Value: "deb"}
					if _, e := policies(d, facts, "demo", files, false); e == nil {
						t.Fatal("wrong package database")
					}
				}
				delete(caps, "libssl.so.3")
				delete(caps, "glibc234")
				if _, e := policies(d, facts, "demo", files, false); e == nil || !strings.Contains(e.Error(), "libssl.so.3") || !strings.Contains(e.Error(), "glibc234") {
					t.Fatal(e)
				}
				if _, e := policies(d, facts, "demo", files, true); e != nil {
					t.Fatal(e)
				}
			})
		}
	}
}
