// Validate the certified subset separately from Ginkgo's suite hooks and other e2e tests.
package main

import (
	"crypto/sha256"
	"encoding/xml"
	"fmt"
	"os"
	"sort"
	"strings"
)

type test struct {
	Name    string    `xml:"name,attr"`
	Skipped *struct{} `xml:"skipped"`
	Failure *struct{} `xml:"failure"`
	Error   *struct{} `xml:"error"`
}

func check(report []byte, version string) (int, error) {
	// SHA-256 of sorted upstream conformance.yaml codename values, one LF per name.
	digest := map[string]string{
		"1.37.4": "6dd5298020fe708ea64cb4b8c03147b028beb0169710528f6eded8b843b6454e",
		"1.38.0": "8fc8dacc66ff2d18cf8f87e6ff3b187f6b1ef5f0bd035ac51262ba1e2bfe00e0",
	}[version]
	return checkBaseline(report, version, digest)
}

func checkBaseline(report []byte, version, digest string) (int, error) {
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
	var names []string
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
		names = append(names, strings.TrimPrefix(t.Name, "[It] "))
	}
	if len(seen) != expected {
		return 0, fmt.Errorf("found %d conformance tests, expected %d", len(seen), expected)
	}
	sort.Strings(names)
	if fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(names, "\n")+"\n"))) != digest {
		return 0, fmt.Errorf("conformance names differ from upstream %s", version)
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
