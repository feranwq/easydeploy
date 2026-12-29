package discovery

import (
	"testing"

	"easydeploy/pkg/api"
)

func TestNestedCgroup(t *testing.T) {
	files := map[string]string{
		"/sys/fs/cgroup/cpu.max":         "200000 100000",
		"/sys/fs/cgroup/memory.max":      "1073741824",
		"/sys/fs/cgroup/memory.current":  "268435456",
		"/sys/fs/cgroup/user/cpu.max":    "max 100000",
		"/sys/fs/cgroup/user/memory.max": "max"}
	f := api.Facts{CPU: 18, MemoryMiB: 16037, AvailableMiB: 14000}
	applyLimits(&f, "0::/user/session", func(k string) string { return files[k] })
	if f.CPU != 2 || f.MemoryMiB != 1024 || f.AvailableMiB != 768 {
		t.Fatal(f)
	}
}

func TestRelease(t *testing.T) {
	if fields("ID=\"kylin\"\nVERSION_ID='V10'")["VERSION_ID"] != "V10" || mem("MemTotal:   4096 kB", "MemTotal") != 4 {
		t.Fatal("parser")
	}
}
