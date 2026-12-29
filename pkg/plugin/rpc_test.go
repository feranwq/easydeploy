package plugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestRPC(t *testing.T) {
	input, rw := io.Pipe()
	output, ww := io.Pipe()
	finished := make(chan error, 1)
	go func() {
		defer ww.Close()
		finished <- Serve(input, ww, func(method string, p Request) (Result, error) {
			if method == "Action" && p.Step != "allowed" {
				return Result{}, errors.New("action denied")
			}
			return Result{Name: "fixture", State: p.State}, nil
		})
	}()
	client := New(output, rw)
	p := Request{State: json.RawMessage(`{"id":2}`)}
	for _, method := range []string{"Describe", "Validate", "Observe", "Plan", "Verify"} {
		r, e := client.Call(method, p)
		if e != nil || r.Name != "fixture" || !bytes.Equal(r.State, p.State) {
			t.Fatalf("%s: %v", method, e)
		}
	}
	for _, method := range []string{"Action", "Exec"} {
		if _, e := client.Call(method, p); e == nil {
			t.Fatal(method)
		}
	}
	p.Step = "allowed"
	if _, e := client.Call("Action", p); e != nil {
		t.Fatal(e)
	}
	rw.Close()
	if e := <-finished; e != nil {
		t.Fatal(e)
	}
}
func TestRejectInvalidMessage(t *testing.T) {
	var out bytes.Buffer
	e := Serve(strings.NewReader(`{"jsonrpc":"2.0","id":1,"params":{"Protocol":"v99"}}`), &out, func(string, Request) (Result, error) { t.Fatal("called"); return Result{}, nil })
	if e != nil || !strings.Contains(out.String(), "-32600") {
		t.Fatal(e)
	}
	if _, e := New(strings.NewReader(`{"jsonrpc":"2.0","id":2}`), io.Discard).Call("Plan", Request{}); e == nil {
		t.Fatal("accepted mismatched response")
	}
}
