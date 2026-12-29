package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"easydeploy/internal/config"
	"easydeploy/pkg/plugin"
	"golang.org/x/crypto/ssh"
)

type options struct {
	Port, GroupPort, ProxyPort, BufferMiB, ReserveMiB int
	TLSCertSHA256                                     string `json:"tlsCertSHA256,omitempty"`
	PasswordRef, AppPasswordRef, Database, User       string
	ServerIDs                                         map[string]uint32
}
type binding struct {
	UUID, Address, Machine, Version string
	ID                              uint32
	Left                            bool
}
type backup struct {
	Path, SHA, GTID, Version string
	Created                  int64
}
type state struct {
	Identity string
	Members  map[string]binding
	Formed   bool
	Backup   backup
	Restored string
}
type observation struct {
	State, UUID, Version, Role, Source, GTID, Group, Machine string
	ID                                                       uint32
	Online, AvailableMiB                                     int
	ReadOnly, Replicating                                    bool
}
type cluster struct {
	opts                                                          options
	item                                                          config.Component
	deployment                                                    config.Deployment
	req                                                           plugin.Request
	state                                                         state
	nodes                                                         map[string]config.Node
	clients                                                       map[string]*ssh.Client
	obs                                                           map[string]observation
	names                                                         []string
	base, dbdir, unit, admin, app, repl, monitor, group, identity string
	actions                                                       []string
	primary                                                       string
	ctx                                                           context.Context
}

var label = regexp.MustCompile("^[a-z][a-z0-9-]{0,22}$")
var secretRE = regexp.MustCompile("^[A-Za-z0-9_-]{24,128}$")
var dbRE = regexp.MustCompile("^[a-z][a-z0-9_]{0,47}$")

func secret(ref string) (string, error) {
	path, ok := strings.CutPrefix(ref, "file:")
	st, e := os.Lstat(path)
	if !ok || e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() > 256 {
		return "", errors.New("private passwordRef file required")
	}
	data, e := os.ReadFile(path)
	v := strings.TrimSpace(string(data))
	if e != nil || !secretRE.MatchString(v) {
		return "", errors.New("invalid credential format")
	}
	return v, nil
}
func sum(v string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(v))) }
func derive(k, v string) string {
	m := hmac.New(sha256.New, []byte(k))
	m.Write([]byte(v))
	return fmt.Sprintf("%x", m.Sum(nil))
}
func (c *cluster) validate(p plugin.Request) error {
	d, e := config.Parse(strings.NewReader(string(p.Deployment)))
	if e != nil {
		return e
	}
	if len(d.Components) != 1 {
		return errors.New("one instance required")
	}
	x := d.Components[0]
	if !label.MatchString(d.Name) || !label.MatchString(x.Name) || x.Type != "mysql" || len(x.DependsOn) > 0 {
		return errors.New("invalid instance")
	}
	c.item = x
	c.deployment = d
	c.req = p
	c.names = x.Nodes
	c.opts = options{Port: 3306, GroupPort: 33061, ReserveMiB: 256, BufferMiB: 256, Database: "app", User: "ed_app"}
	raw, _ := json.Marshal(x.Config)
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if e = dec.Decode(&c.opts); e != nil {
		return errors.New("invalid MySQL options")
	}
	o := c.opts
	if strings.Contains(o.Database, "_") || !dbRE.MatchString(o.Database) || !dbRE.MatchString(o.User) || slices.Contains([]string{"mysql", "sys", "performance_schema", "information_schema"}, o.Database) || o.Port < 1024 || o.Port > 65535 {
		return errors.New("invalid database, user or port")
	}
	c.admin, e = secret(o.PasswordRef)
	if e != nil {
		return e
	}
	c.nodes = map[string]config.Node{}
	c.clients = map[string]*ssh.Client{}
	for _, n := range d.Nodes {
		c.nodes[n.Name] = n
	}
	if x.Mode == "external" {
		if o.TLSCertSHA256 != "" && !regexp.MustCompile("^[0-9a-f]{64}$").MatchString(o.TLSCertSHA256) {
			return errors.New("invalid TLS certificate SHA256")
		}
		if len(x.Nodes) != 1 || !slices.Contains([]string{"validate", "verify", "status"}, p.Operation) {
			return errors.New("external databases are read-only")
		}
		return nil
	}
	if o.TLSCertSHA256 != "" || o.User != "ed_app" || x.Method != "" && x.Method != "binary" || x.LogRateBurst != 0 || x.LimitNOFILE != 0 {
		return errors.New("unsupported managed instance override")
	}
	if x.Version != "8.4.8" && x.Version != "8.4.9" {
		return errors.New("supported versions: 8.4.8 and 8.4.9")
	}
	if !(x.Mode == "standalone" && len(x.Nodes) == 1 || x.Mode == "replication" && len(x.Nodes) == 2 || x.Mode == "mgr" && len(x.Nodes) == 3) {
		return errors.New("use one standalone, two replication or three mgr nodes")
	}
	if d.Connection.User != "root" || o.BufferMiB < 128 || o.BufferMiB > 1048576 || o.ReserveMiB < 128 || o.ReserveMiB > 1048576 || o.GroupPort < 1024 || o.GroupPort > 65535 || o.GroupPort == o.Port || o.ProxyPort != 0 && (o.ProxyPort < 1024 || o.ProxyPort > 65535 || o.ProxyPort == o.Port || o.ProxyPort == o.GroupPort) {
		return errors.New("invalid root connection, ports or memory budget")
	}
	c.app, e = secret(o.AppPasswordRef)
	if e != nil || c.app == c.admin {
		return errors.New("distinct appPasswordRef required")
	}
	if len(p.State) > 0 {
		if e = json.Unmarshal(p.State, &c.state); e != nil {
			return e
		}
	}
	if c.state.Members == nil {
		c.state.Members = map[string]binding{}
	}
	c.unit = "edmy-" + d.Name + "-" + x.Name
	c.base = "/opt/" + c.unit
	c.dbdir = "/var/lib/" + c.unit
	hash := sum(p.EnvironmentID + "/" + c.unit)
	c.group = fmt.Sprintf("%s-%s-4%s-8%s-%s", hash[:8], hash[8:12], hash[13:16], hash[17:20], hash[20:32])
	c.repl = derive(c.admin, "replication/"+hash)[:32]
	c.monitor = derive(c.admin, "monitor/"+hash)
	ids := map[uint32]bool{}
	for _, name := range x.Nodes {
		n := c.nodes[name]
		if n.Transport != "ssh" || net.ParseIP(n.Address).To4() == nil || !label.MatchString(name) || n.Arch != "amd64" && n.Arch != "arm64" {
			return fmt.Errorf("%s requires SSH, explicit architecture and IPv4", name)
		}
		id := o.ServerIDs[name]
		if id == 0 || ids[id] {
			return fmt.Errorf("missing or duplicate server_id at %s", name)
		}
		ids[id] = true
		if b, ok := c.state.Members[name]; ok && (id != b.ID || n.Address != b.Address) {
			return fmt.Errorf("binding changed for %s", name)
		}
	}
	if len(o.ServerIDs) != len(x.Nodes) {
		return errors.New("unexpected server_id mapping")
	}
	identity, _ := json.Marshal([]any{c.unit, x.Mode, x.Nodes, o, sum(c.admin), sum(c.app)})
	c.identity = sum(string(identity))
	if c.state.Identity != "" && c.state.Identity != c.identity {
		return errors.New("instance settings or credentials changed")
	}
	c.state.Identity = c.identity
	return nil
}
func (c *cluster) handle(method string, p plugin.Request) (plugin.Result, error) {
	r := plugin.Result{Name: "mysql"}
	var e error
	switch method {
	case "Describe":
		r.Actions = []string{"install", "status", "verify", "backup", "restore", "switch", "leave", "join", "rejoin", "upgrade"}
	case "Validate":
		e = c.validate(p)
	case "Observe":
		e = c.observe()
		r.Report = c.obs
	case "Plan":
		e = c.plan()
		r.Actions = c.actions
		hosts := map[string]string{}
		for n, o := range c.obs {
			hosts[n] = o.Machine
		}
		r.Report = map[string]any{"hosts": hosts, "operation": p.Operation, "member": p.Member, "targetVersion": p.Version, "backupFile": p.Backup, "primary": c.primary, "bindings": c.state.Members, "bufferMiB": c.opts.BufferMiB, "reserveMiB": c.opts.ReserveMiB, "backup": c.state.Backup, "identity": c.identity}
	case "Action":
		if len(c.actions) == 0 || p.Step != c.actions[0] {
			return r, errors.New("action not planned")
		}
		e = c.apply(p.Step)
		c.actions = c.actions[1:]
	case "Verify":
		e = c.observe()
		if e == nil && c.item.Mode != "external" {
			e = c.healthy()
			if e == nil && c.opts.ProxyPort > 0 {
				for _, n := range c.names {
					if c.state.Members[n].Left {
						continue
					}
					v, err := c.run(n, c.env()+c.base+"/current/usr/bin/mysql --defaults-file="+c.base+"/watch.cnf -BN -e 'SELECT @@server_uuid'")
					if err != nil || v != c.obs[c.primary].UUID {
						e = fmt.Errorf("%s proxy does not route to writer", n)
						break
					}
				}
			}
		}
		r.Report = map[string]any{"members": c.obs, "backup": c.state.Backup, "isolatedRestore": c.state.Restored}
	}
	if e == nil && (method == "Action" || method == "Verify") {
		r.State, _ = json.Marshal(c.state)
	}
	return r, e
}
func main() {
	if len(os.Args) == 3 && os.Args[1] == "proxy" {
		if proxy() != nil {
			os.Exit(1)
		}
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	c := cluster{ctx: ctx}
	if plugin.Serve(os.Stdin, os.Stdout, c.handle) != nil {
		os.Exit(1)
	}
}
