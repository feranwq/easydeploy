// Package resp implements the bounded read-only probes used by the runner and proxy.
package resp

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

type Group struct {
	Servers   []string
	Sentinels []string
	Name      string
	Password  string
	Version   string
}

var offline = errors.New("endpoint unavailable or authentication failed")

func read(r *bufio.Reader, depth int) (string, error) {
	line, e := r.ReadString('\n')
	if e != nil || len(line) < 3 || depth > 2 {
		return "", offline
	}
	s := strings.TrimSuffix(line[1:], "\r\n")
	switch line[0] {
	case '+', ':':
		return s, nil
	case '$':
		n, e := strconv.Atoi(s)
		if e != nil || n < 0 || n > 65536 {
			return "", offline
		}
		b := make([]byte, n+2)
		_, e = io.ReadFull(r, b)
		if e != nil || string(b[n:]) != "\r\n" {
			return "", offline
		}
		return string(b[:n]), nil
	case '*':
		n, e := strconv.Atoi(s)
		if e != nil || n != 2 {
			return "", offline
		}
		a, e := read(r, depth+1)
		if e != nil {
			return "", e
		}
		p, e := read(r, depth+1)
		return net.JoinHostPort(a, p), e
	}
	return "", offline
}
func query(ctx context.Context, addr, pw string, words ...string) (string, error) {
	return request(ctx, addr, pw, func(r *bufio.Reader) (string, error) { return read(r, 0) }, words...)
}
func request(ctx context.Context, addr, pw string, parse func(*bufio.Reader) (string, error), words ...string) (string, error) {
	c, e := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", addr)
	if e != nil {
		return "", offline
	}
	defer c.Close()
	deadline := time.Now().Add(2 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	c.SetDeadline(deadline)
	r := bufio.NewReader(io.LimitReader(c, 128<<10))
	for _, args := range [][]string{{"AUTH", pw}, words} {
		var b strings.Builder
		fmt.Fprintf(&b, "*%d\r\n", len(args))
		for _, a := range args {
			fmt.Fprintf(&b, "$%d\r\n%s\r\n", len(a), a)
		}
		if _, e = io.WriteString(c, b.String()); e != nil {
			return "", offline
		}
		if args[0] != "AUTH" {
			return parse(r)
		}
		v, e := read(r, 0)
		if e != nil {
			return "", offline
		}

		if v != "OK" {
			return "", offline
		}
	}
	return "", offline
}
func field(info, key string) string {
	for _, s := range strings.Split(info, "\r\n") {
		k, v, _ := strings.Cut(s, ":")
		if k == key {
			return v
		}
	}
	return ""
}
func (g Group) Role(ctx context.Context, addr string) string {
	info, e := query(ctx, addr, g.Password, "INFO", "replication")
	if e != nil {
		return "unavailable"
	}
	switch field(info, "role") {
	case "master":
		return "primary"
	case "slave", "replica":
		if field(info, "master_link_status") != "up" {
			return "syncing"
		}
		return "replica:" + net.JoinHostPort(field(info, "master_host"), field(info, "master_port"))
	}
	return "unknown"
}
func (g Group) Vote(ctx context.Context, addr string) string {
	a, e := query(ctx, addr, g.Password, "SENTINEL", "get-master-addr-by-name", g.Name)
	if e != nil {
		return "unavailable"
	}
	return a
}
func (g Group) Primary(ctx context.Context) (string, error) {
	if len(g.Sentinels) > 0 {
		votes := map[string]int{}
		ch := make(chan string, len(g.Sentinels))
		for _, a := range g.Sentinels {
			go func() { ch <- g.Vote(ctx, a) }()
		}
		for range g.Sentinels {
			votes[<-ch]++
		}
		for _, a := range g.Servers {
			if votes[a] > len(g.Sentinels)/2 && g.Role(ctx, a) == "primary" {
				return a, nil
			}
		}
		return "", offline
	}
	var primary string
	for _, a := range g.Servers {
		if g.Role(ctx, a) == "primary" {
			if primary != "" {
				return "", offline
			}
			primary = a
		}
	}
	if primary == "" {
		return "", offline
	}
	return primary, nil
}
func (g Group) Healthy(ctx context.Context) bool {
	p, e := g.Primary(ctx)
	if e != nil {
		return false
	}
	for _, a := range g.Servers {
		if a != p && g.Role(ctx, a) != "replica:"+p {
			return false
		}
		info, e := query(ctx, a, g.Password, "INFO", "server")
		if e != nil || field(info, "valkey_version") != g.Version {
			return false
		}
	}
	for _, a := range g.Sentinels {
		if g.Vote(ctx, a) != p {
			return false
		}
		if _, e = query(ctx, a, g.Password, "SENTINEL", "ckquorum", g.Name); e != nil {
			return false
		}
		if _, e = request(ctx, a, g.Password, func(r *bufio.Reader) (string, error) { return "", replicasReady(r, g.Servers, p) }, "SENTINEL", "replicas", g.Name); e != nil {
			return false
		}
	}
	return true
}

func arrayLen(r *bufio.Reader) (int, error) {
	line, e := r.ReadString('\n')
	if e != nil || len(line) < 4 || line[0] != '*' {
		return 0, offline
	}
	n, e := strconv.Atoi(strings.TrimSuffix(line[1:], "\r\n"))
	if e != nil || n < 0 || n > 512 {
		return 0, offline
	}
	return n, nil
}

// CKQUORUM only assesses votes. Immediately after startup a Sentinel may
// have peers but no promotion candidates. Require its own replication view.
func replicasReady(r *bufio.Reader, servers []string, primary string) error {
	n, e := arrayLen(r)
	if e != nil || n == 0 || n != len(servers)-1 {
		return offline
	}
	pending := map[string]bool{}
	for _, a := range servers {
		if a != primary {
			pending[a] = true
		}
	}
	for range n {
		size, e := arrayLen(r)
		if e != nil || size%2 != 0 {
			return offline
		}
		row := map[string]string{}
		for range size / 2 {
			k, e := read(r, 0)
			if e != nil {
				return offline
			}
			v, e := read(r, 0)
			if e != nil {
				return offline
			}
			row[k] = v
		}
		addr := net.JoinHostPort(row["ip"], row["port"])
		parent := net.JoinHostPort(row["master-host"], row["master-port"])
		priority, _ := strconv.Atoi(row["slave-priority"])
		if !pending[addr] || parent != primary || row["flags"] != "slave" || row["master-link-status"] != "ok" || row["role-reported"] != "slave" || priority < 1 {
			return offline
		}
		delete(pending, addr)
	}
	if len(pending) != 0 {
		return offline
	}
	return nil
}
