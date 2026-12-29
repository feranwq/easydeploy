package main

import (
	"bufio"
	"context"
	"easydeploy/internal/mysqlrouter"
	"easydeploy/internal/resource"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"time"

	"easydeploy/internal/discovery"
	"easydeploy/pkg/api"
)

func main() {
	// These argument lists match the installed Valkey and MySQL service units.
	if len(os.Args) == 2 && os.Args[1] == "runtime.conf" {
		valkeyProxy()
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "proxy" && os.Args[2] == "-" {
		if mysqlrouter.Serve() != nil {
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "version" {
		fmt.Printf("runner %s protocol=%d linux/%s\n", api.Version, api.Protocol, runtime.GOARCH)
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "task" {
		r := bufio.NewReaderSize(os.Stdin, api.Limit)
		line, e := r.ReadSlice('\n')
		var task resource.Task
		if e != nil || json.Unmarshal(line, &task) != nil || task.Protocol != api.Protocol {
			os.Exit(2)
		}
		ctx, cancel := context.WithDeadline(context.Background(), time.UnixMilli(task.Deadline))
		defer cancel()
		var reply resource.Reply
		reply.Value, e = resource.Execute(ctx, task, r)
		if e != nil {
			reply.Error = e.Error()
		}
		if json.NewEncoder(os.Stdout).Encode(reply) != nil {
			os.Exit(1)
		}
		return
	}
	if api.Serve(os.Stdin, os.Stdout, func() api.Facts { return discovery.Probe(".") }) != nil {
		os.Exit(1)
	}
}
