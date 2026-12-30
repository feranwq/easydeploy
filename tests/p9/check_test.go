package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestReport(t *testing.T) {
	var cases strings.Builder
	for i := 0; i < 462; i++ {
		fmt.Fprintf(&cases, `<testcase name="[Conformance] %d"/>`, i)
	}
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
		if _, e := check(data, "1.37.4"); (e == nil) != tc.ok {
			t.Fatal(tc, e)
		}
		if _, e := check(data, "1.38.0"); e == nil {
			t.Fatal("wrong version")
		}
	}
}
