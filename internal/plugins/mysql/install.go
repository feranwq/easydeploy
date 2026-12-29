package mysql

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

func (c *cluster) config(n, dir string, isolated bool) string {
	o := c.opts
	cfg := fmt.Sprintf(`[mysqld]
basedir=%[1]s/current/usr
plugin-dir=%[1]s/current/usr/lib64/mysql/plugin
lc-messages-dir=%[1]s/current/usr/share/mysql-8.4
datadir=%[2]s
socket=%[2]s/mysql.sock
pid-file=%[2]s/mysql.pid
log-error=%[2]s/mysql.log
secure-file-priv=NULL
mysqlx=OFF
skip-name-resolve
innodb-buffer-pool-size=%[3]dM
innodb-redo-log-capacity=64M
max-connections=60
performance-schema=ON
server-id=%[4]d
gtid-mode=ON
enforce-gtid-consistency=ON
binlog-format=ROW
log-replica-updates=ON
binlog-expire-logs-seconds=604800
require-secure-transport=ON
`, c.base, dir, o.BufferMiB, o.ServerIDs[n])
	if isolated {
		return cfg + "skip-networking\nskip-log-bin\nevent-scheduler=OFF\n"
	}
	cfg += fmt.Sprintf("bind-address=%s\nreport-host=%s\nreport-port=%d\nport=%d\nlog-bin=binlog\nsuper-read-only=ON\n", c.nodes[n].Address, c.nodes[n].Address, o.Port, o.Port)
	if c.item.Mode == "mgr" {
		var peers, allow []string
		for _, m := range c.names {
			ip := c.nodes[m].Address
			peers = append(peers, fmt.Sprintf("%s:%d", ip, o.GroupPort))
			allow = append(allow, ip)
		}
		cfg += fmt.Sprintf(`plugin-load-add=group_replication.so
group-replication-group-name=%s
group-replication-start-on-boot=OFF
group-replication-local-address=%s:%d
group-replication-group-seeds=%s
group-replication-ip-allowlist=%s
group-replication-ssl-mode=REQUIRED
group-replication-recovery-use-ssl=ON
group-replication-single-primary-mode=ON
group-replication-unreachable-majority-timeout=15
group-replication-exit-state-action=READ_ONLY
`, c.group, c.nodes[n].Address, o.GroupPort, strings.Join(peers, ","), strings.Join(allow, ","))
	}
	return cfg
}
func (c *cluster) prepare(n string, isolated bool) (string, error) {
	base, dir, unit := c.base, c.dbdir, c.unit
	if isolated {
		base += "-restore"
		dir += "-restore"
		unit += "-restore"
	}
	user := "my" + sum(unit)[:18]
	// Claim empty paths atomically. Even a partially initialized instance requires review.
	_, e := c.run(n, fmt.Sprintf(`test ! -e /etc/systemd/system/%[1]s.service
mkdir -m755 %[2]s
echo %[3]s >%[2]s/owner
mkdir -m700 %[4]s
useradd --system --user-group --home-dir %[4]s --no-create-home --shell /usr/sbin/nologin %[5]s
chown %[5]s:%[5]s %[4]s`, unit, base, c.req.EnvironmentID, dir, user))
	if e != nil {
		return "", e
	}
	if !isolated {
		if e = c.version(n, c.item.Version); e != nil {
			return "", fmt.Errorf("stage: %w", e)
		}
		if _, e = c.run(n, "ln -s v"+c.item.Version+" "+base+"/current"); e != nil {
			return "", e
		}
	}
	bin := c.base + "/current/usr"
	sql := "SET SESSION sql_log_bin=0;ALTER USER 'root'@'localhost' IDENTIFIED BY '" + c.admin + "';"
	if !isolated {
		sql += fmt.Sprintf(`CREATE USER 'ed_repl'@'%%' IDENTIFIED BY '%s' REQUIRE SSL;
GRANT REPLICATION SLAVE,CONNECTION_ADMIN ON *.* TO 'ed_repl'@'%%';
CREATE USER 'ed_app'@'%%' IDENTIFIED BY '%s' REQUIRE SSL;
GRANT ALL ON %s.* TO 'ed_app'@'%%';
CREATE USER 'ed_watch'@'%%' IDENTIFIED BY '%s' REQUIRE SSL;
GRANT SELECT ON performance_schema.replication_group_members TO 'ed_watch'@'%%';`, c.repl, c.app, c.opts.Database, c.monitor)
	}
	_, e = c.run(n, fmt.Sprintf(`cd %[1]s
cat >my.cnf <<'EDCONF'
%[2]s
EDCONF
chmod 644 my.cnf
cat >client.cnf <<'EDCLIENT'
[client]
user=root
password=%[3]s
socket=%[4]s/mysql.sock
EDCLIENT
%[5]s
sed '/^plugin-load-add=/,$d' my.cnf >init.cnf
chmod 644 init.cnf
%[6]s/sbin/mysqld --defaults-file=%[1]s/init.cnf --user=%[7]s --initialize-insecure
%[6]s/sbin/mysqld --defaults-file=%[1]s/init.cnf --user=%[7]s --skip-networking --super-read-only=OFF --daemonize
%[6]s/bin/mysql --no-defaults --protocol=socket -uroot -S %[4]s/mysql.sock <<'EDSQL'
%[8]s
SHUTDOWN;
EDSQL
for i in $(seq 1 60);do test -e %[4]s/mysql.pid || break;sleep 1;done
test ! -e %[4]s/mysql.pid
set -C
cat >/etc/systemd/system/%[9]s.service <<'EDUNIT'
[Unit]
Description=EasyDeploy MySQL %[9]s
After=network-online.target
Wants=network-online.target
[Service]
User=%[7]s
Environment=LD_LIBRARY_PATH=%[6]s/lib64/mysql/private:%[6]s/lib64/mysql
ExecStart=%[6]s/sbin/mysqld --defaults-file=%[1]s/my.cnf
TimeoutStopSec=180
LimitNOFILE=65536
Restart=on-failure
NoNewPrivileges=yes
PrivateTmp=yes
[Install]
WantedBy=multi-user.target
EDUNIT
chmod 644 /etc/systemd/system/%[9]s.service
systemctl daemon-reload
systemctl start %[9]s`, base, c.config(n, dir, isolated), c.admin, dir, c.env(), bin, user, sql, unit))
	if e != nil {
		return "", fmt.Errorf("initialize %s (check %s/mysql.log): %w", unit, dir, e)
	}
	var uuid string
	e = waitFor(func() bool {
		var err error
		uuid, err = c.run(n, c.cli(base, "mysql")+" -BN -e 'SELECT @@server_uuid'")
		return err == nil && len(uuid) == 36
	})
	if e == nil && !isolated {
		_, e = c.run(n, "systemctl enable "+unit)
	}
	return uuid, e
}
func (c *cluster) init(n string) error {
	o, e := c.inspect(n)
	if e != nil {
		return e
	}
	if o.State != "absent" || o.AvailableMiB < c.required() {
		return errors.New("no longer empty or insufficient memory")
	}
	uuid, e := c.prepare(n, false)
	if e != nil {
		return e
	}
	c.state.Members[n] = binding{UUID: uuid, Machine: o.Machine, Version: c.item.Version, Address: c.nodes[n].Address, ID: c.opts.ServerIDs[n]}
	return nil
}
func (c *cluster) startGroup(n string, first bool) error {
	q := "CHANGE REPLICATION SOURCE TO SOURCE_USER='ed_repl',SOURCE_PASSWORD='" + c.repl + "' FOR CHANNEL 'group_replication_recovery';"
	if first {
		if c.state.Formed {
			return errors.New("refusing second bootstrap")
		}
		if _, e := c.run(n, "mkdir "+c.base+"/bootstrap-once"); e != nil {
			return errors.New("bootstrap already attempted; manual review required")
		}
		q += "SET GLOBAL group_replication_bootstrap_group=ON;"
		defer c.sql(n, "SET GLOBAL group_replication_bootstrap_group=OFF")
	}
	_, e := c.sql(n, q+"START GROUP_REPLICATION;")
	if e != nil {
		return e
	}
	e = waitFor(func() bool { o, err := c.inspect(n); return err == nil && o.State == "ONLINE" && o.Group == c.group })
	if e != nil {
		return e
	}
	_, e = c.sql(n, "SET PERSIST group_replication_start_on_boot=ON;")
	return e
}
func (c *cluster) follow(n, source string) error {
	_, e := c.sql(n, fmt.Sprintf("CHANGE REPLICATION SOURCE TO SOURCE_HOST='%s', SOURCE_PORT=%d,SOURCE_USER='ed_repl', SOURCE_PASSWORD='%s',SOURCE_AUTO_POSITION=1,SOURCE_SSL=1,SOURCE_CONNECT_RETRY=2; START REPLICA;", c.nodes[source].Address, c.opts.Port, c.repl))
	if e != nil {
		return e
	}
	return waitFor(func() bool {
		o, err := c.inspect(n)
		return err == nil && o.Replicating && strings.HasSuffix(o.Source, "/"+c.state.Members[source].UUID)
	})
}
func (c *cluster) fence(n string, on bool) error {
	_, e := c.sql(n, "SET PERSIST super_read_only="+strconv.FormatBool(on))
	if e == nil && !on {
		_, e = c.sql(n, "SET PERSIST read_only=OFF")
	}
	return e
}
func (c *cluster) promote(n string) error {
	old := c.primary
	if old == "" || old == n {
		return errors.New("invalid writer")
	}
	if c.item.Mode == "mgr" {
		if _, e := c.sql(old, "SELECT group_replication_set_as_primary('"+c.obs[n].UUID+"')"); e != nil {
			return e
		}
	} else {
		if e := c.fence(old, true); e != nil {
			return e
		}
		if e := c.sync(old, n); e != nil {
			return e
		}
		if _, e := c.sql(n, "STOP REPLICA;RESET REPLICA ALL;"); e != nil {
			return e
		}
		if e := c.follow(old, n); e != nil {
			return e
		}
		if e := c.fence(n, false); e != nil {
			return e
		}
	}
	return waitFor(func() bool { return c.observe() == nil && c.primary == n && c.healthy() == nil })
}
func (c *cluster) sync(source, target string) error {
	g, e := c.sql(source, "SELECT REPLACE(@@GLOBAL.gtid_executed,CHAR(10),'')")
	if e != nil {
		return e
	}
	if g == "" {
		return errors.New("empty GTID history")
	}
	v, e := c.sql(target, "SELECT WAIT_FOR_EXECUTED_GTID_SET('"+g+"',30), GTID_SUBSET(@@GLOBAL.gtid_executed,'"+g+"')")
	if e != nil || v != "0\t1" {
		return errors.New("replication lag or errant GTIDs")
	}
	return nil
}
