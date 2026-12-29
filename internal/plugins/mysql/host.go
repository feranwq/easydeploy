package mysql

import (
	"bytes"
	"easydeploy/internal/transport"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func (c *cluster) stream(n, cmd string, in io.Reader, out io.Writer) error {
	client := c.clients[n]
	if client == nil {
		var e error
		client, e = (transport.SSH{}).Dial(c.ctx, c.deployment.Connection, c.nodes[n])
		if e != nil {
			return fmt.Errorf("%s: %w", n, e)
		}
		c.clients[n] = client
	}
	s, e := client.NewSession()
	if e != nil {
		return e
	}
	defer s.Close()
	var stderr bytes.Buffer
	s.Stdin = in
	s.Stdout = out
	s.Stderr = &stderr
	if e = s.Run(cmd); e != nil {
		// SQL errors may include credentials. Only expose stable diagnostic codes.
		code := regexp.MustCompile("ERROR [0-9]+").FindString(stderr.String())
		return fmt.Errorf("%s remote operation failed %s (%w)", n, code, e)
	}
	return nil
}
func (c *cluster) run(n, cmd string) (string, error) {
	var out bytes.Buffer
	e := c.stream(n, "sh -se", strings.NewReader("umask 077\n"+cmd+"\n"), &out)
	return strings.TrimSpace(out.String()), e
}
func (c *cluster) asset(n, file, remote string) error {
	path := c.req.Assets[file]
	if path == "" {
		return errors.New("missing " + file)
	}
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	return c.stream(n, "set -eu; umask 077; cat >"+remote+"; echo '"+filepath.Base(path)+"  "+remote+"' | sha256sum -c - >/dev/null", f, io.Discard)
}
func (c *cluster) version(n, v string) error {
	path := c.base + "/v" + v
	archive := "mysql-" + v + "-" + c.nodes[n].Arch + ".tgz"
	hash := filepath.Base(c.req.Assets[archive])
	if c.req.Assets[archive] == "" {
		return errors.New("missing signed payload")
	}
	check, e := c.run(n, "if test -d "+path+";then cat "+path+"/.sha;fi")
	if e != nil {
		return e
	}
	if check == hash {
		return nil
	}
	if check != "" {
		return errors.New("release identity mismatch")
	}
	if e = c.asset(n, archive, path+".tmp"); e != nil {
		return e
	}
	_, e = c.run(n, fmt.Sprintf("mkdir -m755 %[1]s;umask 022;tar -xzf %[1]s.tmp --no-same-owner -C %[1]s;rm %[1]s.tmp;export LD_LIBRARY_PATH=%[1]s/usr/lib64/mysql/private:%[1]s/usr/lib64/mysql; %[1]s/usr/sbin/mysqld --no-defaults --version|grep -F 'Ver %[2]s '; %[1]s/usr/bin/mysql --no-defaults --version; %[1]s/usr/bin/mysqldump --no-defaults --version;echo %[3]s >%[1]s/.sha", path, v, hash))
	return e
}
func (c *cluster) env() string {
	p := c.base + "/current/usr/lib64/mysql"
	return "export LD_LIBRARY_PATH=" + p + "/private:" + p + "; "
}
func (c *cluster) cli(base, bin string) string {
	return c.env() + c.base + "/current/usr/bin/" + bin + " --defaults-file=" + base + "/client.cnf "
}
func (c *cluster) sql(n, q string) (string, error) {
	var out bytes.Buffer
	e := c.stream(n, c.cli(c.base, "mysql")+" -BNr", strings.NewReader(q+"\n"), &out)
	return strings.TrimSpace(out.String()), e
}
func waitFor(test func() bool) error {
	for i := 0; i < 90; i++ {
		if test() {
			return nil
		}
		time.Sleep(time.Second)
	}
	return errors.New("database readiness timeout")
}
func (c *cluster) inspect(n string) (observation, error) {
	var o observation
	b, known := c.state.Members[n]
	cmd := fmt.Sprintf(`test "$(uname -m)" = %s
cat /etc/machine-id
awk '/^MemAvailable:/{print int($2/1024)}' /proc/meminfo
if test -r /sys/fs/cgroup/memory.max && test "$(cat /sys/fs/cgroup/memory.max)" != max;then echo $(( ($(cat /sys/fs/cgroup/memory.max) - $(cat /sys/fs/cgroup/memory.current)) / 1048576 ));else echo 2147483647;fi
if test -f %s/owner;then cat %s/owner; elif test -e %s || test -L %s || test -e %s || test -L %s || test -e /etc/systemd/system/%s.service;then echo occupied;else echo absent;fi`, map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[c.nodes[n].Arch], c.base, c.base, c.base, c.base, c.dbdir, c.dbdir, c.unit)
	v, e := c.run(n, cmd)
	if e != nil {
		return o, e
	}
	rows := strings.Split(v, "\n")
	if len(rows) != 4 || len(rows[0]) != 32 {
		return o, errors.New("missing host facts")
	}
	o.Machine = sum(rows[0])
	mem, _ := strconv.Atoi(rows[1])
	cg, _ := strconv.Atoi(rows[2])
	o.AvailableMiB = min(mem, cg)
	if !known {
		if rows[3] != "absent" {
			return o, errors.New("existing installation or data directory, refusing initialization")
		}
		if c.req.Operation == "install" {
			ports := []int{c.opts.Port}
			if c.opts.ProxyPort > 0 {
				ports = append(ports, c.opts.ProxyPort)
			}
			if c.item.Mode == "mgr" {
				ports = append(ports, c.opts.GroupPort)
			}
			var checks []string
			for _, port := range ports {
				checks = append(checks, fmt.Sprintf("$2 ~ /:%04X$/", port))
			}
			cmd := "test -d /run/systemd/system; for util in useradd sha256sum tar gzip systemctl sed;do command -v $util >/dev/null;done; test ! -e /etc/systemd/system/" + c.unit + "-proxy.service; awk '$4==\"0A\" && (" + strings.Join(checks, " || ") + "){exit 1}' /proc/net/tcp"
			if _, e := c.run(n, cmd); e != nil {
				return o, errors.New("missing tools, occupied port or existing proxy unit")
			}
		}
		o.State = "absent"
		return o, nil
	}
	if rows[3] != c.req.EnvironmentID || b.Machine != o.Machine {
		return o, errors.New("owner or host identity mismatch")
	}
	active, e := c.run(n, "systemctl is-active "+c.unit+" || true")
	if e != nil {
		return o, e
	}
	if active != "active" {
		o.State = "down"
		return o, nil
	}
	info, e := c.sql(n, "SELECT @@server_id,@@server_uuid,@@version,@@super_read_only,REPLACE(@@GLOBAL.gtid_executed,CHAR(10),''),@@read_only")
	if e != nil {
		return o, e
	}
	fields := strings.Split(info, "\t")
	if len(fields) != 6 {
		return o, errors.New("invalid server observation")
	}
	id, _ := strconv.ParseUint(fields[0], 10, 32)
	o.ID = uint32(id)
	o.UUID = fields[1]
	o.Version = strings.Split(fields[2], "-")[0]
	o.ReadOnly = fields[3] == "1" || fields[5] == "1"
	o.GTID = fields[4]
	if b.ID != o.ID || b.UUID != o.UUID || b.Version != o.Version {
		return o, errors.New("server_id, UUID or version mismatch")
	}
	o.State = "running"
	o.Role = "primary"
	if o.ReadOnly {
		o.Role = "replica"
	}
	switch c.item.Mode {
	case "mgr":
		result, e := c.sql(n, "SELECT @@group_replication_group_name, MEMBER_STATE,MEMBER_ROLE,(SELECT COUNT(*) FROM performance_schema.replication_group_members WHERE MEMBER_STATE='ONLINE') FROM performance_schema.replication_group_members WHERE MEMBER_ID=@@server_uuid OR MEMBER_ID='' LIMIT 1")
		if e != nil {
			return o, e
		}
		f := strings.Split(result, "\t")
		o.State = "OFFLINE"
		o.Role = ""
		if len(f) == 4 {
			o.Group = f[0]
			o.State = f[1]
			o.Role = strings.ToLower(f[2])
			o.Online, _ = strconv.Atoi(f[3])
		}
	case "replication":
		v, e := c.sql(n, "SELECT c.HOST,s.SERVICE_STATE,a.SERVICE_STATE,s.SOURCE_UUID FROM performance_schema.replication_connection_configuration c JOIN performance_schema.replication_connection_status s USING(CHANNEL_NAME) JOIN performance_schema.replication_applier_status a USING(CHANNEL_NAME) WHERE CHANNEL_NAME=''")
		if e != nil {
			return o, e
		}
		if f := strings.Split(v, "\t"); len(f) == 4 {
			o.Source = f[0] + "/" + f[3]
			o.Replicating = f[1] == "ON" && f[2] == "ON"
		}
	}
	return o, nil
}
func (c *cluster) observe() error {
	if c.item.Mode == "external" {
		return c.external()
	}
	c.obs = map[string]observation{}
	c.primary = ""
	machines := map[string]bool{}
	for _, n := range c.names {
		o, e := c.inspect(n)
		if e != nil {
			return fmt.Errorf("%s: %w", n, e)
		}
		if machines[o.Machine] {
			return errors.New("duplicate machine")
		}
		machines[o.Machine] = true
		c.obs[n] = o
		if o.Role == "primary" && !o.ReadOnly && (o.State == "running" || o.State == "ONLINE") {
			if c.primary != "" {
				return errors.New("multiple writers")
			}
			c.primary = n
		}
	}
	return nil
}
func (c *cluster) healthy() error {
	if c.primary == "" {
		return errors.New("no writable primary or quorum")
	}
	count := 0
	for _, n := range c.names {
		if !c.state.Members[n].Left {
			count++
		}
	}
	if c.item.Mode == "mgr" && count < 2 {
		return errors.New("quorum lost")
	}
	for _, n := range c.names {
		if c.state.Members[n].Left {
			if c.obs[n].State != "down" {
				return errors.New("retired member active")
			}
			continue
		}
		o := c.obs[n]
		if c.item.Mode == "mgr" {
			if o.State != "ONLINE" || o.Group != c.group || o.Online != count || n != c.primary && (o.Role != "secondary" || !o.ReadOnly) {
				return fmt.Errorf("%s: MGR quorum or member health invalid", n)
			}
		} else if o.State != "running" || n != c.primary && (!o.Replicating || !o.ReadOnly || o.Source != c.nodes[c.primary].Address+"/"+c.obs[c.primary].UUID) || n == c.primary && o.Source != "" {
			return fmt.Errorf("%s: replication unhealthy", n)
		}
	}
	return nil
}
