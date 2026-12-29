package mysql

import (
	"bytes"
	"easydeploy/internal/mysqlrouter"
	"easydeploy/internal/transport"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"strings"
)

func (c *cluster) external() error {
	n := c.names[0]
	addr := fmt.Sprintf("%s:%d", c.nodes[n].Address, c.opts.Port)
	db := mysqlrouter.Connect(addr, c.opts.User, c.admin, c.opts.TLSCertSHA256)
	if db == nil {
		return errors.New("external configuration invalid")
	}
	defer db.Close()
	var o observation
	if e := db.QueryRow("SELECT @@server_id,@@server_uuid,@@version,@@read_only").Scan(&o.ID, &o.UUID, &o.Version, &o.ReadOnly); e != nil {
		return errors.New("external TLS or read-only probe failed")
	}
	o.State = "external"
	c.obs = map[string]observation{n: o}
	return nil
}
func (c *cluster) installProxy(n string) error {
	r := mysqlrouter.Config{Pins: map[string]string{}, Port: c.opts.ProxyPort, Password: c.monitor}
	if c.item.Mode == "mgr" {
		r.Group = c.group
	}
	for _, m := range c.names {
		addr := fmt.Sprint(c.nodes[m].Address, ":", c.opts.Port)
		data, e := c.run(m, "cat "+c.dbdir+"/server-cert.pem")
		if e != nil {
			return e
		}
		block, _ := pem.Decode([]byte(data))
		if block == nil {
			return errors.New("missing server certificate")
		}
		r.Pins[addr] = sum(string(block.Bytes))
		r.Hosts = append(r.Hosts, addr)
	}
	body, _ := json.Marshal(r)
	bin := c.base + "/proxy"
	unit := c.unit + "-proxy.service"
	data, hash, err := transport.Runner(c.nodes[n].Arch)
	if err != nil {
		return err
	}
	if e := c.stream(n, "set -eu; umask 077; cat >"+bin+".new; echo '"+hash+"  "+bin+".new' | sha256sum -c - >/dev/null", bytes.NewReader(data), io.Discard); e != nil {
		return e
	}
	_, e := c.run(n, fmt.Sprintf(`cd %[1]s
chmod 755 proxy.new
mv proxy.new proxy
echo '%[2]s' >proxy.json
cat >watch.cnf <<'WATCH'
[client]
user=ed_watch
password=%[4]s
protocol=tcp
host=127.0.0.1
port=%[5]d
ssl-mode=REQUIRED
WATCH
if ! test -e /etc/systemd/system/%[3]s;then
set -C
cat >/etc/systemd/system/%[3]s <<'END'
[Unit]
After=network-online.target
[Service]
DynamicUser=yes
StandardInput=file:%[1]s/proxy.json
ExecStart=%[1]s/proxy proxy -
Restart=on-failure
NoNewPrivileges=true
[Install]
WantedBy=multi-user.target
END
chmod 644 /etc/systemd/system/%[3]s
else grep -Fx 'ExecStart=%[1]s/proxy proxy -' /etc/systemd/system/%[3]s;fi
systemctl daemon-reload
systemctl enable --now %[3]s`, c.base, strings.TrimSpace(string(body)), unit, c.monitor, c.opts.ProxyPort))
	return e
}
