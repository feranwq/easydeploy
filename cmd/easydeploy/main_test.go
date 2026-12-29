package main

import (
	"easydeploy/internal/transport"
	"easydeploy/pkg/api"
	"testing"
)

func TestPreflight(t *testing.T) {
	r := transport.Result{Facts: api.Facts{Kernel: "6.1", CPU: 1, MemoryMiB: 512, WorkFreeMiB: 100}, Access: "user"}
	if preflight(r) != "privilege_required" {
		t.Fatal("missing privilege")
	}
	r.Access = "sudo"
	if preflight(r) != "" {
		t.Fatal("unexpected check failure")
	}
	r.ErrorCode = "ssh_disconnected"
	if preflight(r) != r.ErrorCode {
		t.Fatal("lost original error")
	}
}
