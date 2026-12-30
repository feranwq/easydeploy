// Package plugin defines the versioned, controller-only JSON-RPC contract.
// An SDK server lives for one command. Only Action may change managed systems.
package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

const Version = "easydeploy.plugin/v1"

type Request struct {
	DeploymentDir                                               string `json:",omitempty"`
	Protocol, EnvironmentID, Operation, Member, Backup, Version string
	Deployment                                                  []byte
	Assets                                                      map[string]string
	State                                                       json.RawMessage
	Step                                                        string
}
type Result struct {
	Protocol, Name string
	Actions        []string
	Report         any
	State          json.RawMessage
}
type Handler func(string, Request) (Result, error)
type message struct {
	JSONRPC string   `json:"jsonrpc"`
	ID      int      `json:"id"`
	Method  string   `json:"method,omitempty"`
	Params  *Request `json:"params,omitempty"`
	Result  *Result  `json:"result,omitempty"`
	Error   *fault   `json:"error,omitempty"`
}
type fault struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func Serve(in io.Reader, out io.Writer, fn Handler) error {
	dec, enc := json.NewDecoder(in), json.NewEncoder(out)
	for {
		var m message
		if e := dec.Decode(&m); e != nil {
			if e == io.EOF {
				return nil
			}
			return e
		}
		reply := message{JSONRPC: "2.0", ID: m.ID}
		if m.JSONRPC != "2.0" || m.Params == nil || m.Params.Protocol != Version || m.ID < 1 {
			reply.Error = &fault{-32600, "invalid protocol"}
		} else {
			switch m.Method {
			case "Describe", "Validate", "Observe", "Plan", "Action", "Verify":
				r, e := fn(m.Method, *m.Params)
				if e != nil {
					reply.Error = &fault{-32000, e.Error()}
				} else {
					r.Protocol = Version
					reply.Result = &r
				}
			default:
				reply.Error = &fault{-32601, "unknown method"}
			}
		}
		if e := enc.Encode(reply); e != nil {
			return e
		}
	}
}

type Client struct {
	in  *json.Decoder
	out *json.Encoder
	id  int
}

func New(in io.Reader, out io.Writer) *Client {
	return &Client{in: json.NewDecoder(io.LimitReader(in, 16<<20)), out: json.NewEncoder(out)}
}
func (c *Client) Call(method string, p Request) (Result, error) {
	c.id++
	p.Protocol = Version
	var r message
	if e := c.out.Encode(message{JSONRPC: "2.0", ID: c.id, Method: method, Params: &p}); e != nil {
		return Result{}, e
	}
	if e := c.in.Decode(&r); e != nil {
		return Result{}, fmt.Errorf("plugin transport: %w", e)
	}
	if r.ID != c.id || r.JSONRPC != "2.0" {
		return Result{}, errors.New("plugin response mismatch")
	}
	if r.Error != nil {
		return Result{}, errors.New(r.Error.Message)
	}
	if r.Result == nil || r.Result.Protocol != Version {
		return Result{}, errors.New("plugin version mismatch")
	}
	return *r.Result, nil
}
