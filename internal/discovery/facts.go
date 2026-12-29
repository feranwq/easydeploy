// Package discovery collects Linux facts without installing or invoking tools.
package discovery

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"net"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"easydeploy/pkg/api"
)

func read(path string) string { b, _ := os.ReadFile(path); return strings.TrimSpace(string(b)) }
func exists(path string) bool { _, err := os.Stat(path); return err == nil }
func fields(data string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(data, "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			out[k] = strings.Trim(v, "\"'")
		}
	}
	return out
}

func mem(data, key string) uint64 {
	for _, line := range strings.Split(data, "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && f[0] == key+":" {
			v, _ := strconv.ParseUint(f[1], 10, 64)
			return v / 1024
		}
	}
	return 0
}

func Probe(work string) api.Facts {
	release := read("/etc/os-release")
	if release == "" {
		release = read("/usr/lib/os-release")
	}
	osInfo := fields(release)
	memory := read("/proc/meminfo")
	f := api.Facts{OS: osInfo["ID"], Version: osInfo["VERSION_ID"], Arch: runtime.GOARCH, Kernel: read("/proc/sys/kernel/osrelease"), UID: os.Geteuid(), CPU: runtime.NumCPU(), MemoryMiB: mem(memory, "MemTotal"), AvailableMiB: mem(memory, "MemAvailable"), WorkFreeMiB: free(work), Capabilities: map[string]api.Capability{}}
	applyLimits(&f, read("/proc/self/cgroup"), read)
	if f.OS == "" {
		f.OS = "unknown"
	}
	if id := read("/etc/machine-id"); id != "" && id != "uninitialized" {
		f.MachineHash = fmt.Sprintf("%x", sha256.Sum256([]byte(id)))
	}
	set := func(k, v, src string) {
		if v == "" {
			v = "unknown"
		}
		f.Capabilities[k] = api.Capability{Value: v, Source: src}
	}
	selectPath := func(k string, choices ...string) {
		for i := 0; i < len(choices); i += 2 {
			if exists(choices[i+1]) {
				set(k, choices[i], choices[i+1])
				return
			}
		}
		set(k, "unknown", "filesystem")
	}
	selectPath("packageManager", "dnf", "/usr/bin/dnf", "yum", "/usr/bin/yum", "apt", "/usr/bin/apt-get", "apk", "/sbin/apk", "zypper", "/usr/bin/zypper")
	set("init", read("/proc/1/comm"), "/proc/1/comm")
	selectPath("cgroup", "v2", "/sys/fs/cgroup/cgroup.controllers", "v1", "/sys/fs/cgroup/cpu", "v1", "/sys/fs/cgroup/memory")
	selectPath("libc", "glibc", "/lib64/libc.so.6", "glibc", "/lib/x86_64-linux-gnu/libc.so.6", "glibc", "/lib/aarch64-linux-gnu/libc.so.6", "musl", "/lib/ld-musl-aarch64.so.1", "musl", "/lib/ld-musl-x86_64.so.1")
	selectPath("firewallTool", "firewalld", "/usr/bin/firewall-cmd", "ufw", "/usr/sbin/ufw", "nft", "/usr/sbin/nft", "iptables", "/usr/sbin/iptables")
	selectPath("packageDB", "deb", "/var/lib/dpkg/status", "rpm", "/usr/bin/rpm")
	selectPath("clockService", "chronyd", "/usr/lib/systemd/system/chronyd.service", "chrony", "/lib/systemd/system/chrony.service", "timesyncd", "/lib/systemd/system/systemd-timesyncd.service")
	selectPath("journal", "present", "/run/systemd/journal/socket")
	selectPath("sysctlDropIn", "present", "/etc/sysctl.d")
	set("hostsNSS", "unknown", "/etc/nsswitch.conf")
	for _, line := range strings.Split(read("/etc/nsswitch.conf"), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "hosts:") {
			set("hostsNSS", strings.TrimSpace(strings.SplitN(line, "#", 2)[0]), "/etc/nsswitch.conf")
		}
	}
	for _, lib := range []string{"libssl.so.3", "libcrypto.so.3", "libsystemd.so.0", "libc.so.6"} {
		selectPath(lib, "present", "/lib64/"+lib, "present", "/lib/aarch64-linux-gnu/"+lib, "present", "/lib/x86_64-linux-gnu/"+lib)
	}
	libc := f.Capabilities["libc.so.6"].Source
	set("glibc234", "unknown", libc)
	if libc != "filesystem" {
		if data, err := os.ReadFile(libc); err == nil && bytes.Contains(data, []byte("GLIBC_2.34\x00")) {
			set("glibc234", "present", libc)
		}
	}
	for _, pattern := range []string{"/usr/lib64/systemd/libsystemd-shared-*.so", "/usr/lib/*/systemd/libsystemd-shared-*.so", "/usr/lib/systemd/libsystemd-shared-*.so"} {
		matches, _ := filepath.Glob(pattern)
		for _, file := range matches {
			var v int
			if _, e := fmt.Sscanf(path.Base(file), "libsystemd-shared-%d.so", &v); e == nil {
				set("systemdVersion", strconv.Itoa(v), file)
			}
		}
	}
	set("selinuxEnforce", read("/sys/fs/selinux/enforce"), "/sys/fs/selinux/enforce")
	for _, mod := range []string{"overlay", "br_netfilter"} {
		selectPath(mod, "loaded", "/sys/module/"+mod)
	}
	for _, line := range strings.Split(read("/proc/net/route"), "\n") {
		p := strings.Fields(line)
		if len(p) > 2 && p[1] == "00000000" {
			set("defaultInterface", p[0], "/proc/net/route")
			break
		}
	}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if ip, ok := a.(*net.IPNet); ok && ip.IP.IsGlobalUnicast() {
			f.Addresses = append(f.Addresses, a.String())
		}
	}
	sort.Strings(f.Addresses)
	return f
}

// Linux containers may see host-wide /proc values. Every ancestor of the
// process cgroup can impose a tighter limit than the leaf.
func applyLimits(f *api.Facts, group string, load func(string) string) {
	for _, line := range strings.Split(group, "\n") {
		rel, ok := strings.CutPrefix(line, "0::/")
		if !ok {
			continue
		}
		dir := path.Clean("/" + rel)
		for {
			base := "/sys/fs/cgroup" + strings.TrimSuffix(dir, "/")
			cpu := strings.Fields(load(base + "/cpu.max"))
			if len(cpu) == 2 {
				quota, _ := strconv.ParseInt(cpu[0], 10, 64)
				period, _ := strconv.ParseInt(cpu[1], 10, 64)
				if quota > 0 && period > 0 {
					slots := int(1 + (quota-1)/period)
					f.CPU = min(f.CPU, slots)
				}
			}
			if limit, err := strconv.ParseUint(load(base+"/memory.max"), 10, 64); err == nil {
				f.MemoryMiB = min(f.MemoryMiB, limit>>20)
				used, _ := strconv.ParseUint(load(base+"/memory.current"), 10, 64)
				f.AvailableMiB = min(f.AvailableMiB, (limit-min(limit, used))>>20)
			}
			if dir == "/" {
				break
			}
			dir = path.Dir(dir)
		}
		break
	}
}
