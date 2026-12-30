package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Only prepare drafts from the reviewed P9 run. Never normalize or redact its reports.
func prepare(src, out, arch string) error {
	runner, ok := map[string]string{"amd64": "ubuntu-24.04", "arm64": "ubuntu-24.04-arm"}[arch]
	if !ok {
		return fmt.Errorf("unsupported architecture %q", arch)
	}
	if _, err := os.Lstat(out); !os.IsNotExist(err) {
		return fmt.Errorf("need a new output directory: %s", out)
	}
	sums, err := os.ReadFile("docs/P9.sha256")
	if err != nil {
		return err
	}
	assets, err := os.ReadFile("docs/cncf/tested/assets.sha256")
	if err != nil {
		return err
	}
	tag, err := os.ReadFile("docs/cncf/tested/tag")
	if err != nil {
		return err
	}
	product := strings.TrimSpace(string(tag))
	stage, err := os.MkdirTemp(filepath.Dir(out), ".p9-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	for _, version := range []string{"1.37.4", "1.38.0"} {
		base := "p9-" + runner + "-" + version
		files := map[string][]byte{}
		for _, name := range []string{"controller.txt", "controller.sha256", "server.json", "node.json", "junit_01.xml", "e2e.log"} {
			path := base + "/" + name
			data, err := os.ReadFile(filepath.Join(src, path))
			if err != nil {
				return err
			}
			line := fmt.Sprintf("\n%x  %s\n", sha256.Sum256(data), path)
			if !strings.Contains("\n"+string(sums)+"\n", line) {
				return fmt.Errorf("unrecognized evidence: %s", path)
			}
			files[name] = data
		}
		if err := verifyController(files, string(assets), product, arch); err != nil {
			return fmt.Errorf("%s: %w", base, err)
		}
		if err := verifyRun(files, version, arch); err != nil {
			return fmt.Errorf("%s: %w", base, err)
		}
		dest := filepath.Join(stage, "v"+version[:strings.LastIndexByte(version, '.')], "easydeploy")
		if err := os.MkdirAll(dest, 0700); err != nil {
			return err
		}
		for name, template := range map[string]string{"README.md": "reproduce.md.tmpl", "PRODUCT.yaml": "PRODUCT.yaml.tmpl"} {
			data, err := os.ReadFile(filepath.Join("docs/cncf", template))
			if err != nil {
				return err
			}
			files[name] = []byte(strings.NewReplacer("@PRODUCT@", product, "@VERSION@", version, "@ARCH@", arch, "@RUNNER@", runner).Replace(string(data)))
		}
		for _, name := range []string{"README.md", "PRODUCT.yaml", "e2e.log", "junit_01.xml"} {
			if err := os.WriteFile(filepath.Join(dest, name), files[name], 0600); err != nil {
				return err
			}
		}
	}
	return os.Rename(stage, out)
}

func verifyRun(files map[string][]byte, version, arch string) error {
	var server struct{ GitVersion, Platform string }
	var nodes []struct{ Architecture, KubeletVersion string }
	if json.Unmarshal(files["server.json"], &server) != nil || server.GitVersion != "v"+version || server.Platform != "linux/"+arch {
		return fmt.Errorf("unexpected API server")
	}
	if json.Unmarshal(files["node.json"], &nodes) != nil || len(nodes) != 2 {
		return fmt.Errorf("expected two nodes")
	}
	for _, node := range nodes {
		if node.Architecture != arch || node.KubeletVersion != "v"+version {
			return fmt.Errorf("unexpected kubelet")
		}
	}
	count, err := check(files["junit_01.xml"], version)
	if err != nil {
		return err
	}
	marker := fmt.Sprintf("SUCCESS! -- %d Passed | 0 Failed | 0 Pending |", count)
	if !bytes.Contains(files["e2e.log"], []byte(marker)) || !bytes.Contains(files["e2e.log"], []byte("Test Suite Passed")) {
		return fmt.Errorf("log does not confirm JUnit results")
	}
	return nil
}

func verifyController(files map[string][]byte, assets, product, arch string) error {
	if !strings.HasPrefix(product, "v") || !strings.HasPrefix(string(files["controller.txt"]), "easydeploy "+strings.TrimPrefix(product, "v")+" protocol=") {
		return fmt.Errorf("unexpected controller version")
	}
	digest := strings.Fields(string(files["controller.sha256"]))
	if len(digest) != 2 || digest[1] != "easydeploy-linux-"+arch || !strings.Contains("\n"+assets+"\n", "\n"+digest[0]+"  "+digest[1]+"\n") {
		return fmt.Errorf("unexpected controller digest or platform")
	}
	return nil
}
