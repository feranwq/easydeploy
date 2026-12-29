package resp

import (
	"bufio"
	"strings"
	"testing"
)

func TestSentinelReply(t *testing.T) {
	for _, b := range []string{"-NOAUTH rejected\r\n", "$-1\r\n", "*3\r\n", "$8000000\r\n", "*2\r\n$3\r\nab"} {
		if _, e := read(bufio.NewReader(strings.NewReader(b)), 0); e == nil {
			t.Fatal("invalid frame")
		}
	}
	v, e := read(bufio.NewReader(strings.NewReader("*2\r\n$9\r\n127.0.0.1\r\n$4\r\n6379\r\n")), 0)
	if e != nil || v != "127.0.0.1:6379" {
		t.Fatal(v, e)
	}
}

func TestSentinelNeedsPromotionCandidate(t *testing.T) {
	servers := []string{"192.0.2.1:6379", "192.0.2.2:6379"}
	good := "*1\r\n*16\r\n+ip\r\n+192.0.2.2\r\n+port\r\n+6379\r\n+master-host\r\n+192.0.2.1\r\n+master-port\r\n+6379\r\n+flags\r\n+slave\r\n+role-reported\r\n+slave\r\n+master-link-status\r\n+ok\r\n+slave-priority\r\n+100\r\n"
	for _, reply := range []string{good, "*0\r\n", strings.Replace(good, "+ok", "+err", 1), strings.Replace(good, "+100", "+0", 1), strings.Replace(good, "192.0.2.2", "192.0.2.3", 1)} {
		if (replicasReady(bufio.NewReader(strings.NewReader(reply)), servers, servers[0]) == nil) != (reply == good) {
			t.Fatal("wrong readiness decision")
		}
	}
}
