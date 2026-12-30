package main

import (
	"crypto/sha256"
	"fmt"
	"sort"
	"strings"
	"testing"
)

func TestReport(t *testing.T) {
	var cases strings.Builder
	var names []string
	for i := 0; i < 462; i++ {
		names = append(names, fmt.Sprintf("[Conformance] %d", i))
		fmt.Fprintf(&cases, `<testcase name="[Conformance] %d"/>`, i)
	}
	sort.Strings(names)
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(names, "\n")+"\n")))
	for _, tc := range []struct {
		extra string
		ok    bool
	}{
		{`<testcase name="outside"><skipped/></testcase>`, true},
		{`<testcase name="[Conformance] 1"/>`, false},
		{`<testcase name="[Conformance] missing"><skipped/></testcase>`, false},
		{`<testcase name="after"><failure/></testcase>`, false},
	} {
		data := []byte("<testsuites><testsuite>" + cases.String() + tc.extra + "</testsuite></testsuites>")
		if _, e := checkBaseline(data, "1.37.4", digest); (e == nil) != tc.ok {
			t.Fatal(tc, e)
		}
		if _, e := check(data, "1.37.4"); e == nil {
			t.Fatal("accepted synthetic cases with matching count")
		}
		if _, e := check(data, "1.38.0"); e == nil {
			t.Fatal("wrong version")
		}
	}
}

func TestWrongPlatform(t *testing.T) {
	files := map[string][]byte{
		"server.json": []byte(`{"gitVersion":"v1.38.0","platform":"linux/amd64"}`),
		"node.json":   []byte(`[{"architecture":"amd64","kubeletVersion":"v1.38.0"},{"architecture":"arm64","kubeletVersion":"v1.38.0"}]`),
	}
	for _, tc := range []struct{ version, arch, reason string }{
		{"1.38.0", "amd64", "unexpected kubelet"},
		{"1.37.4", "amd64", "unexpected API server"},
		{"1.38.0", "arm64", "unexpected API server"},
	} {
		if err := verifyRun(files, tc.version, tc.arch); err == nil || err.Error() != tc.reason {
			t.Errorf("%v: got %v", tc, err)
		}
	}
}

func TestReleaseController(t *testing.T) {
	assets := "abc  easydeploy-linux-amd64\ndef  easydeploy-linux-arm64\n"
	files := map[string][]byte{"controller.txt": []byte("easydeploy 0.9.0-rc.1 protocol=1\n"), "controller.sha256": []byte("abc  easydeploy-linux-amd64\n")}
	const tag = "v0.9.0-rc.1"
	if err := verifyController(files, assets, tag, "amd64"); err != nil {
		t.Fatal(err)
	}
	if verifyController(files, assets, tag, "arm64") == nil || verifyController(files, assets, "v0.9.0", "amd64") == nil || verifyController(files, "", tag, "amd64") == nil {
		t.Fatal("accepted different controller")
	}
}
