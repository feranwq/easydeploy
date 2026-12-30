package main

import (
	"context"
	"crypto/rand"
	"easydeploy/internal/plugins"
	"easydeploy/pkg/api"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"easydeploy/internal/artifact"
	"easydeploy/internal/config"
	"easydeploy/internal/engine"
	"easydeploy/pkg/plugin"
	"github.com/spf13/cobra"
)

func addPlugin(root *cobra.Command) {
	var file, bundle, key, dir, approve string
	var p plugin.Request
	var timeout time.Duration
	cmd := &cobra.Command{Use: "plugin OPERATION", Short: "Plan or execute a built-in component", Args: cobra.ExactArgs(1)}
	f := cmd.Flags()
	f.Bool("offline", true, "use signed local release only")
	home, _ := os.UserHomeDir()
	f.StringVarP(&file, "file", "f", "cluster.yaml", "deployment")
	f.StringVar(&bundle, "bundle", "", "signed component assets")
	f.StringVar(&key, "trust", "", "trusted release public key")
	f.StringVar(&dir, "state-dir", filepath.Join(home, ".easydeploy"), "private state directory")
	f.StringVar(&p.Member, "member", "", "member name")
	f.StringVar(&p.Version, "target-version", "", "upgrade destination")
	f.StringVar(&p.Backup, "backup", "", "backup file")
	f.StringVar(&approve, "approve", "", "digest of the reviewed plan")
	f.DurationVar(&timeout, "timeout", 15*time.Minute, "whole operation timeout")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		raw, e := os.ReadFile(file)
		if e != nil {
			return e
		}
		d, e := config.Parse(strings.NewReader(string(raw)))
		if e != nil {
			return e
		}
		if len(d.Components) != 1 || len(d.Platform)+len(d.Tuning)+len(d.Resources) > 0 {
			return errors.New("use a dedicated single-plugin deployment")
		}
		s, e := engine.Open(dir, d.Name)
		if e != nil {
			return e
		}
		defer s.Close()
		if s.Active != "" || len(s.Owners) > 0 {
			return errors.New("environment already in use")
		}
		cache := filepath.Join(s.Dir, "cache")
		b, e := artifact.Verify(bundle, key, cache)
		if e != nil {
			return e
		}
		name := d.Components[0].Type
		if !plugins.Known(name) {
			return fmt.Errorf("unknown built-in plugin %q", name)
		}
		exe, e := os.Executable()
		if e != nil {
			return e
		}
		if p.Backup != "" {
			p.Backup, e = filepath.Abs(p.Backup)
			if e != nil {
				return e
			}
		}
		p.Operation = args[0]
		p.Deployment = raw
		if name == "helm" {
			p.DeploymentDir, e = filepath.Abs(filepath.Dir(file))
			if e != nil {
				return e
			}
		}
		p.EnvironmentID = s.UUID
		p.State = s.Plugin
		p.Assets = map[string]string{}
		for n, h := range b.Files {
			p.Assets[n] = filepath.Join(cache, h)
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), timeout)
		defer cancel()
		child := exec.CommandContext(ctx, exe, "__plugin", name)
		in, e := child.StdinPipe()
		if e != nil {
			return e
		}
		out, e := child.StdoutPipe()
		if e != nil {
			return e
		}
		if e = child.Start(); e != nil {
			return e
		}
		defer func() { in.Close(); cancel(); child.Wait() }()
		rpc := plugin.New(out, in)
		desc, e := rpc.Call("Describe", p)
		if e != nil {
			return e
		}
		if desc.Name != name {
			return errors.New("component name mismatch")
		}
		printJSON := json.NewEncoder(os.Stdout).Encode
		if p.Operation == "describe" {
			return printJSON(desc)
		}
		validated, e := rpc.Call("Validate", p)
		if e != nil {
			return e
		}
		if p.Operation == "render" && name == "helm" {
			return printJSON(validated.Report)
		}
		if p.Operation == "validate" {
			return printJSON(map[string]bool{"valid": true})
		}
		obs, e := rpc.Call("Observe", p)
		if e != nil {
			return e
		}
		if p.Operation == "status" {
			return printJSON(obs.Report)
		}
		if p.Operation == "verify" {
			v, e := rpc.Call("Verify", p)
			if e != nil {
				return e
			}
			return printJSON(v.Report)
		}
		plan, e := rpc.Call("Plan", p)
		if e != nil {
			return e
		}
		data, _ := json.Marshal([]any{api.Version, p, b.Digest, s.Generation, plan.Actions, plan.Report})
		digest := artifact.Sum(data)
		if approve == "" {
			return printJSON(map[string]any{"digest": digest, "actions": plan.Actions, "changes": len(plan.Actions), "plan": plan.Report, "observed": obs.Report})
		}
		if approve != digest {
			return engine.Stale
		}
		run := d.Name + "~" + rand.Text()
		fmt.Fprintln(os.Stderr, "run", run)
		if e = s.CheckpointPlugin(run, "approved:"+digest, "approved", nil); e != nil {
			return e
		}
		for _, step := range plan.Actions {
			p.Step = step
			if e = s.CheckpointPlugin(run, step, "running", nil); e != nil {
				return e
			}
			r, err := rpc.Call("Action", p)
			if err != nil {
				return errors.Join(fmt.Errorf("%s: %w", step, err), s.CheckpointPlugin(run, step, "failed", nil))
			}
			if e = s.CheckpointPlugin(run, step, "succeeded", r.State); e != nil {
				return e
			}
			p.State = s.Plugin
		}
		v, e := rpc.Call("Verify", p)
		if e != nil {
			return errors.Join(e, s.CheckpointPlugin(run, "verify", "failed", nil))
		}
		if e = s.CheckpointPlugin(run, "verify", "succeeded", v.State); e != nil {
			return e
		}
		return printJSON(map[string]any{"run": run, "changes": len(plan.Actions), "result": v.Report})
	}
	root.AddCommand(cmd)
}
