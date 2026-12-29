package api

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestServe(t *testing.T) {
	for _, tc := range []struct {
		protocol int
		action   string
		ttl      int64
		want     string
	}{{1, "discover", 60, ""}, {2, "discover", 60, "protocol_mismatch"}, {1, "install", 60, "request_invalid"}, {1, "discover", -1, "deadline_exceeded"}} {
		b, _ := json.Marshal(Request{Protocol: tc.protocol, Action: tc.action, Deadline: time.Now().Unix() + tc.ttl, RunID: "r", StepID: "s", Attempt: 1})
		var out bytes.Buffer
		err := Serve(bytes.NewReader(b), &out, func() Facts {
			if tc.want != "" {
				t.Fatal("unexpected call")
			}
			return Facts{CPU: 2}
		})
		var got Response
		if err != nil || Decode(&out, &got) != nil || got.ErrorCode != tc.want || got.Changed || got.StepID != "s" {
			t.Fatal(got, err)
		}
	}
}

func TestFrameLimit(t *testing.T) {
	if Decode(strings.NewReader("{}"+strings.Repeat(" ", Limit)), new(Request)) == nil {
		t.Fatal("oversized")
	}
}
