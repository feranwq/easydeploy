package main

import (
	"bufio"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"easydeploy/internal/artifact"
	"easydeploy/internal/config"
	"easydeploy/internal/engine"
	"github.com/spf13/cobra"
	"golang.org/x/term"
	"gopkg.in/yaml.v3"
)

func addComponents(root *cobra.Command, structured *bool) {
	var hosts, mode, path, account, secret, name string
	initCmd := &cobra.Command{Use: "init", Short: "Create a Valkey deployment and private password file", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if hosts == "" {
			if !term.IsTerminal(int(os.Stdin.Fd())) {
				return errors.New("--hosts required")
			}
			fmt.Fprint(os.Stderr, "Valkey IPv4 hosts (comma separated): ")
			line, e := bufio.NewReader(os.Stdin).ReadString('\n')
			if e != nil {
				return e
			}
			hosts = strings.TrimSpace(line)
		}
		var nodes []map[string]string
		var ids []string
		for i, h := range strings.Split(hosts, ",") {
			ip := strings.TrimSpace(h)
			if net.ParseIP(ip).To4() == nil {
				return errors.New("IPv4 required")
			}
			id := fmt.Sprintf("node-%03d", i+1)
			nodes = append(nodes, map[string]string{"name": id, "address": ip})
			ids = append(ids, id)
		}
		if mode == "" {
			mode = "standalone"
			if len(ids) == 2 {
				mode = "replication"
			} else if len(ids) > 2 {
				mode = "sentinel"
			}
		}
		if !(mode == "standalone" && len(ids) == 1 || mode == "replication" && len(ids) >= 2 || mode == "sentinel" && len(ids) >= 3) {
			return errors.New("invalid mode or node count")
		}
		file, e := filepath.Abs(secret)
		if e != nil {
			return e
		}
		connection := map[string]any{"user": account, "credentialRef": "agent"}
		if account != "root" {
			connection["become"] = "sudo"
		}
		doc := map[string]any{"apiVersion": "easydeploy.io/v1alpha1", "kind": "Deployment", "metadata": map[string]string{"name": name}, "spec": map[string]any{"connection": connection, "nodes": nodes, "components": []any{map[string]any{"name": "cache", "type": "valkey", "method": "binary", "mode": mode, "nodes": ids, "config": map[string]string{"passwordRef": "file:" + file}}}}}
		raw, e := yaml.Marshal(doc)
		if e != nil {
			return e
		}
		if _, e = config.Parse(strings.NewReader(string(raw))); e != nil {
			return e
		}
		if _, e = os.Lstat(path); !os.IsNotExist(e) {
			return errors.New("output exists or is inaccessible")
		}
		if e = artifact.WriteNew(file, []byte(rand.Text()+rand.Text())); e != nil {
			return e
		}
		if e = artifact.WriteNew(path, raw); e != nil {
			return e
		}
		return json.NewEncoder(os.Stdout).Encode(map[string]string{"deployment": path, "mode": mode})
	}}
	f := initCmd.Flags()
	f.StringVar(&hosts, "hosts", "", "comma-separated IPv4 addresses")
	f.StringVar(&mode, "mode", "", "standalone, replication, sentinel")
	f.StringVar(&account, "user", "root", "SSH account")
	f.StringVar(&name, "name", "site", "environment")
	f.StringVar(&secret, "password-file", "valkey.password", "new private credential file")
	f.StringVarP(&path, "out", "o", "cluster.yaml", "new YAML file")
	root.AddCommand(initCmd)
	home, _ := os.UserHomeDir()
	for _, op := range []string{"install", "status", "uninstall"} {
		var in engine.Inputs
		var state, approval string
		var parallel int
		var timeout time.Duration
		cmd := &cobra.Command{Use: op, Args: cobra.NoArgs, Short: "Component " + op}
		f := cmd.Flags()
		f.StringVarP(&in.Config, "file", "f", "cluster.yaml", "deployment file")
		f.Bool("offline", true, "local bundles only (no network fallback)")
		f.StringVar(&in.Bundle, "bundle", "", "signed component bundle")
		f.StringVar(&in.Trust, "trust", "", "trusted public key")
		f.StringVar(&state, "state-dir", filepath.Join(home, ".easydeploy"), "private state root")
		f.DurationVar(&timeout, "timeout", 60*time.Second, "per-operation deadline")
		if op != "status" {
			f.StringVar(&approval, "approve", "", "reviewed digest")
			f.IntVar(&parallel, "parallel", 4, "parallel nodes")
		}
		cmd.RunE = func(cmd *cobra.Command, _ []string) error {
			if timeout <= 0 || op != "status" && (parallel < 1 || parallel > 64) {
				return errors.New("invalid timeout or concurrency")
			}
			d, e := config.Load(in.Config)
			if e != nil {
				return e
			}
			if len(d.Components)+len(d.Tuning)+len(d.Platform) == 0 || len(d.Resources) > 0 {
				return errors.New("components or policies required without raw resources")
			}
			store, e := engine.Open(state, d.Name)
			if e != nil {
				return e
			}
			defer store.Close()
			s := engine.Session{Store: store, Parallel: parallel, Timeout: timeout}
			in.Remove = op == "uninstall"
			if e = s.Prepare(cmd.Context(), in); e != nil {
				return e
			}
			if op == "status" {
				results, healthy := s.Status(cmd.Context())
				if *structured {
					return json.NewEncoder(os.Stdout).Encode(map[string]any{"healthy": healthy, "services": results})
				}
				for _, r := range results {
					fmt.Printf("%-36s %-22s %-10s %s\n", r.ID, r.Address, r.State, r.Role)
				}
				fmt.Println("healthy:", healthy)
				return nil
			}
			if store.Active != "" {
				return fmt.Errorf("resume unfinished run %s", store.Active)
			}
			if e = s.Diff(cmd.Context()); e != nil {
				return e
			}
			p := s.Plan
			if approval == "" {
				if *structured {
					return json.NewEncoder(os.Stdout).Encode(map[string]any{"digest": p.Digest(), "changes": p.Changes(), "plan": p})
				}
				for _, st := range p.Steps {
					fmt.Printf("%-12s %-16s %s %s\n", st.Action, st.Node, st.ID, st.Note)
					if st.Tuning != nil || st.Platform != nil {
						fmt.Printf("  %s → %s\n", st.Before, st.Target)
						if st.Platform != nil {
							fmt.Printf("  %+v\n", *st.Platform)
						}
					}
				}
				fmt.Printf("%d changes, approve with --approve %s\n", p.Changes(), p.Digest())
				if !term.IsTerminal(int(os.Stdin.Fd())) {
					return nil
				}
				fmt.Fprintf(os.Stderr, "Type %s to confirm: ", op)
				line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
				if strings.TrimSpace(line) != op {
					return nil
				}
				approval = p.Digest()
			}
			if approval != p.Digest() {
				return engine.Stale
			}
			if e = store.Register(p, ""); e != nil {
				return e
			}
			run, e := s.Start(cmd.Context(), approval, func(id string) { fmt.Fprintln(os.Stderr, "run", id) })
			if e != nil {
				return fmt.Errorf("%w: %w", errExecute, e)
			}
			return json.NewEncoder(os.Stdout).Encode(map[string]any{"run": run.ID, "status": run.Status, "changes": p.Changes()})
		}
		root.AddCommand(cmd)
	}
}
