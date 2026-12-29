// ed-proxy routes each new loopback connection to the elected primary.
package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"time"

	"easydeploy/internal/resp"
)

func valkeyProxy() {
	var config struct {
		Listen string
		Group  resp.Group
	}
	b, e := os.ReadFile("runtime.conf")
	if e != nil || json.Unmarshal(b, &config) != nil {
		os.Exit(1)
	}
	l, e := net.Listen("tcp", config.Listen)
	if e != nil {
		os.Exit(1)
	}
	slots := make(chan struct{}, 256)
	for {
		c, e := l.Accept()
		if e != nil {
			return
		}
		select {
		case slots <- struct{}{}:
			go func() { defer func() { <-slots }(); relay(c, config.Group) }()
		default:
			c.Close()
		}
	}
}
func relay(c net.Conn, g resp.Group) {
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	p, e := g.Primary(ctx)
	if e != nil {
		return
	}
	server, e := (&net.Dialer{}).DialContext(ctx, "tcp", p)
	if e != nil {
		return
	}
	defer server.Close()
	go func() { io.Copy(server, c); server.Close() }()
	io.Copy(c, server)
}
