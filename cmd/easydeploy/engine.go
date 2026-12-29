package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"easydeploy/internal/artifact"
	"easydeploy/internal/config"
	"easydeploy/internal/engine"
	"github.com/spf13/cobra"
)

func addEngine(root *cobra.Command, structured *bool) {
	bundle := &cobra.Command{Use: "bundle", Short: "Sign and verify local bundles"}
	bundle.AddCommand(
		imageCommand(),
		&cobra.Command{Use: "keygen KEY", Args: cobra.ExactArgs(1), RunE: func(_ *cobra.Command, a []string) error { return artifact.Keygen(a[0]) }},
		&cobra.Command{Use: "build INPUT_DIR OUTPUT_DIR KEY", Args: cobra.ExactArgs(3), RunE: func(_ *cobra.Command, a []string) error { return artifact.Build(a[0], a[1], a[2]) }},
		&cobra.Command{Use: "verify DIR PUBLIC_KEY", Args: cobra.ExactArgs(2), RunE: func(_ *cobra.Command, a []string) error {
			b, e := artifact.Verify(a[0], a[1], "")
			if e != nil {
				return e
			}
			return json.NewEncoder(os.Stdout).Encode(b)
		}})
	root.AddCommand(bundle)
	home, _ := os.UserHomeDir()
	for _, op := range []string{"plan", "apply", "resume", "logs", "abandon"} {
		var in engine.Inputs
		var output, state, approval string
		var timeout time.Duration
		var parallel int
		cmd := &cobra.Command{Use: op + " RUN_ID", Args: cobra.ExactArgs(1)}
		flags := cmd.Flags()
		flags.StringVar(&state, "state-dir", filepath.Join(home, ".easydeploy"), "private state root")
		if op != "logs" && op != "abandon" {
			flags.DurationVar(&timeout, "timeout", 30*time.Second, "timeout per operation")
		}
		if op == "plan" {
			cmd.Use = "plan"
			cmd.Args = cobra.NoArgs
			flags.StringVarP(&in.Config, "file", "f", "cluster.yaml", "deployment file")
			flags.StringVarP(&output, "out", "o", "site.plan", "new plan file")
			flags.StringVar(&in.Bundle, "bundle", "", "signed local bundle")
			flags.StringVar(&in.Trust, "trust", "", "trusted public key")
		}
		if op == "abandon" {
			flags.StringVar(&approval, "approve", "", "original digest after manual review")
		}
		if op == "apply" {
			cmd.Use = "apply PLAN"
			flags.StringVar(&approval, "approve", "", "reviewed plan SHA-256")
		}
		if op == "apply" || op == "resume" {
			flags.IntVar(&parallel, "parallel", 4, "maximum concurrent nodes")
		}
		cmd.RunE = func(cmd *cobra.Command, a []string) error {
			var p engine.Plan
			var env string
			switch op {
			case "plan":
				d, e := config.Load(in.Config)
				if e != nil {
					return e
				}
				env = d.Name
			case "apply":
				b, e := os.ReadFile(a[0])
				if e != nil {
					return e
				}
				if e = json.Unmarshal(b, &p); e != nil {
					return errors.New("invalid plan")
				}
				env = p.Environment
			default:
				env, _, _ = strings.Cut(a[0], "~")
			}
			if (op != "logs" && op != "abandon" && timeout <= 0) || ((op == "apply" || op == "resume") && (parallel < 1 || parallel > 64)) {
				return errors.New("invalid timeout or concurrency")
			}
			store, e := engine.Open(state, env)
			if e != nil {
				return e
			}
			defer store.Close()
			s := engine.Session{Store: store, Timeout: timeout, Parallel: parallel}
			enc := json.NewEncoder(os.Stdout)
			ctx := cmd.Context()
			if op == "abandon" {
				return store.Abandon(a[0], approval)
			}
			if op == "logs" {
				list, e := store.Logs(a[0])
				if e != nil {
					return e
				}
				for _, ev := range list {
					if e = enc.Encode(ev); e != nil {
						return e
					}
				}
				return nil
			}
			if op == "plan" {
				if store.Active != "" {
					return fmt.Errorf("resume unfinished run %s", store.Active)
				}
				if e = s.Prepare(ctx, in); e != nil {
					return e
				}
				if e = s.Diff(ctx); e != nil {
					return e
				}
				p = s.Plan
				if e = store.Register(p, output); e != nil {
					return e
				}
				if *structured {
					return enc.Encode(map[string]any{"digest": p.Digest(), "changes": p.Changes(), "plan": p})
				}
				for _, st := range p.Steps {
					fmt.Printf("%-9s %-18s %-12s %s%s %s -> %s drift=%t\n", st.Action, st.Node, st.ID, st.Path, st.Unit, st.Before, st.Target, st.Drift)
				}
				for _, k := range p.Orphans {
					fmt.Println("retained", k)
				}
				fmt.Printf("%d changes, approve with --approve %s\n", p.Changes(), p.Digest())
				return nil
			}
			var run engine.Run
			if op == "apply" {
				if e = store.Validate(p); e != nil {
					return e
				}
				if approval != p.Digest() {
					return errors.New("approval must match the plan digest")
				}
				if e = s.Restore(ctx, p); e != nil {
					return e
				}
				run, e = s.Start(ctx, approval, func(id string) { fmt.Fprintln(os.Stderr, "run", id) })
			} else {
				run, e = store.LoadRun(a[0])
				if e != nil {
					return e
				}
				if store.Active != run.ID {
					return engine.Stale
				}
				if e = s.Restore(ctx, run.Plan); e != nil {
					return e
				}
				e = s.Resume(ctx, &run)
			}
			if e != nil {
				if errors.Is(e, engine.Stale) || errors.Is(e, engine.Manual) {
					return e
				}
				return fmt.Errorf("%w: %w", errExecute, e)
			}
			return enc.Encode(map[string]any{"run": run.ID, "status": run.Status, "steps": run.Steps})
		}
		root.AddCommand(cmd)
	}
}

var errExecute = errors.New("execution failed")
