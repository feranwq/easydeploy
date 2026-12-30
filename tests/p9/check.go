// Validate the certified subset separately from Ginkgo's suite hooks and other e2e tests.
package main

import (
	"encoding/xml"
	"fmt"
	"os"
	"strings"
)

type test struct {
	Name    string    `xml:"name,attr"`
	Skipped *struct{} `xml:"skipped"`
	Failure *struct{} `xml:"failure"`
	Error   *struct{} `xml:"error"`
}

func check(report []byte, version string) (int, error) {
	var suites struct {
		Tests []test `xml:"testsuite>testcase"`
	}
	if err := xml.Unmarshal(report, &suites); err != nil {
		return 0, err
	}
	expected := map[string]int{"1.37.4": 462, "1.38.0": 467}[version]
	if expected == 0 {
		return 0, fmt.Errorf("unknown test baseline %q", version)
	}
	seen := map[string]bool{}
	for _, t := range suites.Tests {
		if t.Failure != nil || t.Error != nil {
			return 0, fmt.Errorf("failed: %s", t.Name)
		}
		if !strings.Contains(t.Name, "[Conformance]") {
			continue
		}
		if t.Skipped != nil || seen[t.Name] {
			return 0, fmt.Errorf("skipped or duplicate: %s", t.Name)
		}
		seen[t.Name] = true
	}
	if len(seen) != expected {
		return 0, fmt.Errorf("found %d conformance tests, expected %d", len(seen), expected)
	}
	return len(seen), nil
}

func main() {
	if len(os.Args) == 5 && os.Args[1] == "prepare" {
		if err := prepare(os.Args[2], os.Args[3], os.Args[4]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: check VERSION junit_01.xml | check prepare RESULTS NEW_DIR amd64|arm64")
		os.Exit(2)
	}
	data, err := os.ReadFile(os.Args[2])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	count, err := check(data, os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("Kubernetes %s: %d conformance tests passed, no failures or skips\n", os.Args[1], count)
}
