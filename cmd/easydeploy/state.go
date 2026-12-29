package main

import (
	"easydeploy/internal/engine"
	"encoding/json"
	"github.com/spf13/cobra"
	"os"
	"path/filepath"
)

func addState(root *cobra.Command) {
	cmd := &cobra.Command{Use: "state", Short: "Encrypted controller migration and redacted diagnostics"}
	home, _ := os.UserHomeDir()
	dir := cmd.PersistentFlags().String("state-dir", filepath.Join(home, ".easydeploy"), "private state root")
	cmd.AddCommand(&cobra.Command{Use: "keygen KEY", Args: cobra.ExactArgs(1), RunE: func(_ *cobra.Command, a []string) error { return engine.NewTransferKey(a[0]) }},
		&cobra.Command{Use: "diagnose ENV", Args: cobra.ExactArgs(1), RunE: func(_ *cobra.Command, a []string) error {
			d, e := engine.Diagnose(*dir, a[0])
			if e != nil {
				return e
			}
			return json.NewEncoder(os.Stdout).Encode(d)
		}})
	for _, op := range []string{"export", "import"} {
		cmd.AddCommand(&cobra.Command{Use: op + " ENV SNAPSHOT KEY", Args: cobra.ExactArgs(3), RunE: func(_ *cobra.Command, a []string) error {
			return engine.Transfer(*dir, a[0], a[1], a[2], op == "import")
		}})
	}
	root.AddCommand(cmd)
}
