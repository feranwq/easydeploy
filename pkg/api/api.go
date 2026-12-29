// Package api contains the wire contract shared by the controller and runner.
package api

import (
	"encoding/json"
	"errors"
	"io"
	"time"
)

const Protocol = 1
const Limit = 128 << 10

var Version = "dev"

type Request struct {
	Protocol int    `json:"protocol"`
	RunID    string `json:"runID"`
	StepID   string `json:"stepID"`
	Attempt  int    `json:"attempt"`
	Deadline int64  `json:"deadline"`
	Action   string `json:"action"`
}

type Capability struct {
	Value  string `json:"value"`
	Source string `json:"source"`
}

type Facts struct {
	OS           string                `json:"os"`
	Version      string                `json:"version"`
	Arch         string                `json:"arch"`
	Kernel       string                `json:"kernel"`
	MachineHash  string                `json:"machineHash,omitempty"`
	CPU          int                   `json:"cpu"`
	MemoryMiB    uint64                `json:"memoryMiB"`
	AvailableMiB uint64                `json:"availableMiB"`
	WorkFreeMiB  uint64                `json:"workFreeMiB"`
	UID          int                   `json:"uid"`
	Addresses    []string              `json:"addresses,omitempty"`
	Capabilities map[string]Capability `json:"capabilities"`
}

type Response struct {
	Protocol  int    `json:"protocol"`
	Version   string `json:"version"`
	RunID     string `json:"runID"`
	StepID    string `json:"stepID"`
	Changed   bool   `json:"changed"`
	Observed  Facts  `json:"observed"`
	ErrorCode string `json:"errorCode,omitempty"`
}

func Decode(r io.Reader, v any) error {
	b, e := io.ReadAll(io.LimitReader(r, Limit+1))
	if e != nil || len(b) > Limit {
		return errors.New("invalid frame size")
	}
	return json.Unmarshal(b, v)
}

func Serve(r io.Reader, w io.Writer, probe func() Facts) error {
	var q Request
	s := Response{Protocol: Protocol, Version: Version}
	err := Decode(r, &q)
	s.RunID = q.RunID
	s.StepID = q.StepID
	switch {
	case err != nil || q.Action != "discover" || q.RunID == "" || q.StepID == "" || q.Attempt < 1:
		s.ErrorCode = "request_invalid"
	case q.Protocol != Protocol:
		s.ErrorCode = "protocol_mismatch"
	case q.Deadline < time.Now().Unix():
		s.ErrorCode = "deadline_exceeded"
	default:
		s.Observed = probe()
	}
	return json.NewEncoder(w).Encode(s)
}
