package main

import (
	"context"
	"easydeploy/internal/engine"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"text/tabwriter"
	"time"

	"easydeploy/internal/config"
	"easydeploy/internal/plugins"
	"easydeploy/internal/transport"
	"easydeploy/pkg/api"

	"github.com/spf13/cobra"
)

type report struct {
	Environment string             `json:"environment"`
	Scope       string             `json:"scope"`
	Results     []transport.Result `json:"results"`
}

func preflight(r transport.Result) string {
	if r.ErrorCode != "" {
		return r.ErrorCode
	}
	if r.Access != "root" && r.Access != "sudo" {
		return "privilege_required"
	}
	if r.Facts.Kernel == "" || r.Facts.MemoryMiB == 0 || r.Facts.CPU == 0 {
		return "system_facts_incomplete"
	}
	if r.Facts.WorkFreeMiB == 0 {
		return "workdir_space_unknown_or_full"
	}
	return ""
}

func execute(ctx context.Context) int {
	var path, known string
	var asJSON bool
	var timeout time.Duration
	exit := 0
	root := &cobra.Command{Use: "easydeploy", Short: "Linux discovery and resource deployment", SilenceErrors: true, SilenceUsage: true}
	addEngine(root, &asJSON)
	addPlugin(root)
	addState(root)
	addRelease(root)
	addPackage(root)
	addComponents(root, &asJSON)
	var offline bool
	var input engine.Inputs
	root.CompletionOptions.DisableDefaultCmd = true
	root.PersistentFlags().BoolVar(&asJSON, "json", false, "structured output")
	root.AddCommand(&cobra.Command{Use: "version", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, args []string) {
		sums := transport.Digests()
		if asJSON {
			json.NewEncoder(os.Stdout).Encode(map[string]any{"version": api.Version, "protocol": api.Protocol, "runners": sums})
			return
		}
		fmt.Printf("easydeploy %s protocol=%d\n", api.Version, api.Protocol)
		for _, a := range []string{"amd64", "arm64"} {
			fmt.Printf("linux/%s sha256=%s\n", a, sums[a])
		}
	}})
	for _, op := range []string{"validate", "discover", "check"} {
		cmd := &cobra.Command{Use: op, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
			d, e := config.Load(path)
			if e != nil {
				return e
			}
			if len(d.Resources) > 0 {
				if _, err := engine.Order(d); err != nil {
					return err
				}
			}
			if op == "check" && len(d.Components)+len(d.Platform)+len(d.Tuning) == 0 && (offline || input.Bundle != "" || input.Trust != "") {
				if err := engine.CheckBundle(d, input); err != nil {
					return err
				}
			}
			if op == "validate" {
				if asJSON {
					d.Connection.CredentialRef = "[redacted]"
					return json.NewEncoder(os.Stdout).Encode(d)
				}
				fmt.Printf("valid %s: %d nodes, %d components, %d resources\n", d.Name, len(d.Nodes), len(d.Components), len(d.Resources))
				return nil
			}
			if timeout <= 0 {
				return fmt.Errorf("timeout must be positive")
			}
			rep := report{Environment: d.Name, Scope: "host-" + op}
			for _, node := range d.Nodes {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				var t transport.Transport = transport.SSH{KnownHosts: known}
				if node.Transport == "local" {
					t = transport.Local{}
				}
				child, cancel := context.WithTimeout(ctx, timeout)
				r := t.Discover(child, d.Connection, node)
				cancel()
				if op == "check" {
					r.ErrorCode = preflight(r)
				}
				if r.ErrorCode != "" {
					exit = 2
				}
				rep.Results = append(rep.Results, r)
			}
			if op == "check" && exit == 0 && (len(d.Platform)+len(d.Tuning) > 0 || len(d.Components) > 0 && (offline || input.Bundle != "" || input.Trust != "")) {
				if e := engine.CheckComponents(ctx, timeout, d, input, rep.Results); e != nil {
					return e
				}
			}
			if asJSON {
				return json.NewEncoder(os.Stdout).Encode(rep)
			}
			w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "NODE\tOS\tVERSION\tARCH\tKERNEL\tPACKAGES\tCPU\tRAM(MiB)\tFREE(MiB)\tACCESS\tHOST STATUS")
			for _, r := range rep.Results {
				f := r.Facts
				status := r.ErrorCode
				if status == "" {
					status = "ok"
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%d\t%d\t%d\t%s\t%s\n", r.Node, f.OS, f.Version, f.Arch, f.Kernel, f.Capabilities["packageManager"].Value, f.CPU, f.MemoryMiB, f.WorkFreeMiB, r.Access, status)
			}
			return w.Flush()
		}}
		cmd.Flags().StringVarP(&path, "file", "f", "cluster.yaml", "deployment YAML")
		if op != "validate" {
			cmd.Flags().StringVar(&known, "known-hosts", "", "OpenSSH known_hosts file")
			cmd.Flags().DurationVar(&timeout, "timeout", 30*time.Second, "per-node timeout")
		}
		if op == "check" {
			cmd.Flags().BoolVar(&offline, "offline", false, "verify all local artifacts")
			cmd.Flags().StringVar(&input.Bundle, "bundle", "", "signed directory")
			cmd.Flags().StringVar(&input.Trust, "trust", "", "trusted public key")
		}
		root.AddCommand(cmd)
	}
	if err := root.ExecuteContext(ctx); err != nil {
		if asJSON {
			json.NewEncoder(os.Stdout).Encode(map[string]string{"error": err.Error()})
		} else {
			fmt.Fprintln(os.Stderr, err)
		}
		switch {
		case errors.Is(err, engine.Manual):
			return 4
		case errors.Is(err, engine.Stale):
			return 3
		case errors.Is(err, errExecute):
			return 1
		}
		return 2
	}
	return exit
}

func main() {
	// Isolate plugin state and enforce the command deadline using this same executable.
	if len(os.Args) == 3 && os.Args[1] == "__plugin" {
		if plugins.Serve(os.Args[2], os.Stdin, os.Stdout) != nil {
			os.Exit(1)
		}
		return
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	os.Exit(execute(ctx))
}
