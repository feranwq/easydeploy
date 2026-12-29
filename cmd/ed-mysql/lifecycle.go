package main

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
)

func (c *cluster) required() int { return c.opts.BufferMiB + c.opts.ReserveMiB + 384 }
func (c *cluster) budget(n string) error {
	if m := c.required() - c.obs[n].AvailableMiB; m > 0 {
		return fmt.Errorf("%s memory shortfall %d MiB", n, m)
	}
	return nil
}
func (c *cluster) checkBackup() error {
	b := c.state.Backup
	if b.Created > time.Now().Unix() || b.Created == 0 || time.Now().Unix()-b.Created > 86400 || b.GTID != c.obs[c.primary].GTID {
		return errors.New("fresh backup matching current GTIDs required")
	}
	return checkFile(b)
}
func (c *cluster) plan() error {
	p := c.req
	n := p.Member
	if n != "" && !slices.Contains(c.names, n) {
		return errors.New("unknown member")
	}
	if p.Operation == "install" {
		if c.state.Formed {
			return c.healthy()
		}
		for _, m := range c.names {
			if c.obs[m].State == "absent" {
				if e := c.budget(m); e != nil {
					return e
				}
				arch := c.nodes[m].Arch
				if c.req.Assets["mysql-"+c.item.Version+"-"+arch+".tgz"] == "" || c.opts.ProxyPort > 0 && c.req.Assets["mysql-plugin-linux-"+arch] == "" {
					return errors.New("incomplete offline bundle")
				}
				c.actions = append(c.actions, "initialize:"+m)
			} else if c.obs[m].State == "down" {
				return errors.New("bound instance offline")
			}
		}
		first := c.names[0]
		if c.item.Mode == "mgr" {
			if c.primary == "" {
				for _, v := range c.obs {
					if v.State == "ONLINE" {
						return errors.New("refusing bootstrap without known primary")
					}
				}
				c.actions = append(c.actions, "bootstrap:"+first)
			}
			for _, m := range c.names[1:] {
				if c.obs[m].State != "ONLINE" {
					c.actions = append(c.actions, "join:"+m)
				}
			}
		} else {
			if c.primary == "" {
				c.actions = append(c.actions, "writer:"+first)
			}
			if c.item.Mode == "replication" && !c.obs[c.names[1]].Replicating {
				c.actions = append(c.actions, "follow:"+c.names[1])
			}
		}
		c.actions = append(c.actions, "schema")
		if c.opts.ProxyPort > 0 {
			for _, m := range c.names {
				c.actions = append(c.actions, "proxy:"+m)
			}
		}
		c.actions = append(c.actions, "commit")
		return nil
	}
	if !c.state.Formed {
		return errors.New("install the instance first")
	}
	if p.Operation == "rejoin" {
		if n == "" || c.item.Mode != "mgr" || c.state.Members[n].Left || c.primary == "" || c.obs[c.primary].Online < 2 || c.obs[n].State == "ONLINE" {
			return errors.New("rejoin requires failed member and surviving quorum")
		}
		c.actions = []string{"rejoin:" + n}
		return nil
	}
	if p.Operation == "restore" {
		if n == "" || p.Backup != c.state.Backup.Path || c.state.Restored != "" {
			return errors.New("specify member and registered backup for a new isolated instance")
		}
		if e := checkFile(c.state.Backup); e != nil {
			return e
		}
		if e := c.budget(n); e != nil {
			return e
		}
		if _, e := c.run(n, "test ! -e "+c.base+"-restore && test ! -e "+c.dbdir+"-restore"); e != nil {
			return errors.New("restore destination occupied")
		}
		c.actions = []string{"restore:" + n}
		return nil
	}
	if e := c.healthy(); e != nil {
		return e
	}
	if p.Operation == "backup" {
		if _, e := os.Lstat(p.Backup); p.Backup == "" || !os.IsNotExist(e) {
			return errors.New("new backup file required")
		}
		c.actions = []string{"backup:" + c.primary}
		return nil
	}
	if e := c.checkBackup(); e != nil {
		return e
	}
	switch p.Operation {
	case "switch":
		if n == "" || n == c.primary || c.state.Members[n].Left {
			return errors.New("choose a healthy secondary")
		}
		c.actions = []string{"switch:" + n}
	case "leave", "join":
		if c.item.Mode != "mgr" || n == "" || c.primary == n || c.state.Members[n].Left != (p.Operation == "join") {
			return errors.New("expected non-primary member with correct membership")
		}
		if p.Operation == "leave" && c.obs[c.primary].Online < 3 {
			return errors.New("cannot reduce below two voters")
		}
		c.actions = []string{p.Operation + ":" + n}
	case "upgrade":
		if p.Version != "8.4.9" || c.item.Mode != "mgr" || c.obs[c.primary].Online != 3 {
			return errors.New("rolling upgrade requires full MGR and supported target 8.4.9")
		}

		for _, m := range c.names {
			if c.req.Assets["mysql-"+p.Version+"-"+c.nodes[m].Arch+".tgz"] == "" {
				return errors.New("missing upgrade payload")
			}
			if m != c.primary && c.obs[m].Version == "8.4.8" {
				c.actions = append(c.actions, "upgrade:"+m)
			}
		}
		if c.obs[c.primary].Version == "8.4.8" {
			c.actions = append(c.actions, "upgrade-writer:"+c.primary)
		}
	default:
		return errors.New("unsupported operation")
	}
	return nil
}
func (c *cluster) apply(step string) error {
	op, n, _ := strings.Cut(step, ":")
	if e := c.observe(); e != nil {
		return e
	}
	if c.state.Formed && op != "rejoin" && op != "restore" {
		if e := c.healthy(); e != nil {
			return e
		}
		if op != "backup" {
			if e := c.checkBackup(); e != nil {
				return e
			}
			for _, m := range c.names {
				if m != c.primary && !c.state.Members[m].Left {
					if e := c.sync(c.primary, m); e != nil {
						return e
					}
				}
			}
		}
	}
	switch op {
	case "initialize":
		return c.init(n)
	case "bootstrap":
		return c.startGroup(n, true)
	case "writer":
		return c.fence(n, false)
	case "follow":
		return c.follow(n, c.names[0])
	case "schema":
		if e := c.healthy(); e != nil {
			return e
		}
		_, e := c.sql(c.primary, "CREATE DATABASE IF NOT EXISTS "+c.opts.Database)
		return e
	case "proxy":
		return c.installProxy(n)
	case "commit":
		if e := c.healthy(); e != nil {
			return e
		}
		c.state.Formed = true
		return nil
	case "backup":
		if n != c.primary {
			return errors.New("primary changed")
		}
		return c.backup(n)
	case "restore":
		return c.restore(n)
	case "switch":
		return c.promote(n)
	case "leave":
		if c.primary == n || c.obs[c.primary].Online != 3 {
			return errors.New("primary changed or missing voter")
		}
		if _, e := c.sql(n, "SET PERSIST group_replication_start_on_boot=OFF; STOP GROUP_REPLICATION"); e != nil {
			return e
		}
		if c.opts.ProxyPort != 0 {
			if _, e := c.run(n, "systemctl disable --now "+c.unit+"-proxy"); e != nil {
				return e
			}
		}
		if _, e := c.run(n, "systemctl disable --now "+c.unit); e != nil {
			return e
		}
		b := c.state.Members[n]
		b.Left = true
		c.state.Members[n] = b
	case "join", "rejoin":
		if !c.state.Formed {
			return c.startGroup(n, false)
		}
		if c.primary == "" || c.obs[c.primary].Online < 2 {
			return errors.New("missing quorum")
		}
		if c.obs[n].State == "down" {
			if _, e := c.run(n, "systemctl enable --now "+c.unit); e != nil {
				return e
			}
			if e := waitFor(func() bool { _, e := c.sql(n, "SELECT 1"); return e == nil }); e != nil {
				return e
			}
		}
		if op == "join" {
			if e := c.startGroup(n, false); e != nil {
				return e
			}
		} else {
			v, e := c.sql(n, "SELECT @@group_replication_start_on_boot")
			if e != nil {
				return e
			}
			if v == "0" {
				if e = c.startGroup(n, false); e != nil {
					return e
				}
			}
		}
		b := c.state.Members[n]
		if c.opts.ProxyPort != 0 {
			if _, e := c.run(n, "systemctl enable --now "+c.unit+"-proxy"); e != nil {
				return e
			}
		}
		b.Left = false
		c.state.Members[n] = b
	case "upgrade", "upgrade-writer":
		if (op == "upgrade-writer") != (c.primary == n) || c.obs[c.primary].Online != 3 || c.obs[n].Version != "8.4.8" {
			return errors.New("refusing unsafe rolling step")
		}
		if e := c.version(n, c.req.Version); e != nil {
			return e
		}
		if op == "upgrade-writer" {
			// Mixed-version MGR rejects explicit promotion to a newer release.
			// Drain the old primary and let both upgraded voters elect its successor.
			for _, peer := range c.names {
				if peer != n && c.obs[peer].Version != c.req.Version {
					return errors.New("upgrade both secondaries first")
				}
			}
			if _, e := c.sql(n, "SET GLOBAL super_read_only=ON"); e != nil {
				return e
			}
			for _, peer := range c.names {
				if peer != n {
					if e := c.sync(n, peer); e != nil {
						return e
					}
				}
			}
			if _, e := c.sql(n, "STOP GROUP_REPLICATION"); e != nil {
				return e
			}
			if e := waitFor(func() bool {
				return c.observe() == nil && c.primary != "" && c.primary != n && c.obs[c.primary].Online == 2
			}); e != nil {
				return errors.New("no new majority writer after draining old version")
			}
		}
		if _, e := c.run(n, fmt.Sprintf("cd %s;systemctl stop %s;ln -s v%s next;mv -Tf next current;systemctl start %s", c.base, c.unit, c.req.Version, c.unit)); e != nil {
			return e
		}
		b := c.state.Members[n]
		b.Version = c.req.Version
		c.state.Members[n] = b
	default:
		return errors.New("unplanned action")
	}
	return waitFor(func() bool { return c.observe() == nil && c.healthy() == nil })
}
