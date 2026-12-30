package main

import (
	"easydeploy/internal/prepare"

	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"easydeploy/internal/artifact"
	"github.com/spf13/cobra"
)

type lockedImage struct{ key, tag, id string }

func checkArchive(src io.Reader, img lockedImage) error {
	return prepare.CheckImage(src, img.tag, img.id, runtime.GOARCH)
}
func imageCommand() *cobra.Command {
	var approve string
	cmd := &cobra.Command{Use: "load-images DIR PUBLIC_KEY", Short: "Check signed offline image archives and import into local containerd", Args: cobra.ExactArgs(2)}
	cmd.Flags().StringVar(&approve, "approve", "", "reviewed bundle digest")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {

		// Verify in a private cache to keep source changes out of the import.
		tmp, e := os.MkdirTemp("", "ed-images-")
		if e != nil {
			return e
		}
		defer os.RemoveAll(tmp)
		b, e := artifact.Verify(args[0], args[1], tmp)
		if e != nil {
			return e
		}
		lock := b.Files["images-"+runtime.GOARCH+".lock"]
		if lock == "" {
			return errors.New("missing platform image lock")
		}
		f, e := b.Open(lock)
		if e != nil {
			return e
		}
		defer f.Close()
		data, e := io.ReadAll(f)
		if e != nil {
			return e
		}
		if len(data) == 0 && b.Files["charts.json"] != "" {
			fmt.Println("no images required")
			return nil
		}
		var images []lockedImage
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			p := strings.Fields(line)
			if len(p) != 3 || strings.HasPrefix(p[1], "-") || b.Files[p[0]+".tar"] == "" {
				return errors.New("invalid offline image lock")
			}
			img := lockedImage{p[0] + ".tar", p[1], p[2]}
			file, e := b.Open(b.Files[img.key])
			if e != nil {
				return e
			}
			e = checkArchive(file, img)
			file.Close()
			if e != nil {
				return fmt.Errorf("%s: %w", img.key, e)
			}
			images = append(images, img)
			fmt.Println(img.tag, img.id)
		}
		if approve == "" {
			fmt.Println("approve with --approve", b.Digest)
			return nil
		}
		if approve != b.Digest || runtime.GOOS != "linux" {
			return errors.New("stale approval or not Linux")
		}
		if e := exec.CommandContext(cmd.Context(), "crictl", "--runtime-endpoint", "unix:///run/containerd/containerd.sock", "info").Run(); e != nil {
			return errors.New("containerd CRI unavailable")
		}
		inspect := func(img lockedImage) string {
			out, _ := exec.CommandContext(cmd.Context(), "crictl", "--runtime-endpoint", "unix:///run/containerd/containerd.sock", "inspecti", "-o", "go-template", "--template", "{{.status.id}}", img.tag).Output()
			return strings.TrimSpace(string(out))
		}
		for _, img := range images {
			if old := inspect(img); old != "" && old != img.id {
				return fmt.Errorf("conflicting tag %s", img.tag)
			}
		}
		for _, img := range images {
			if inspect(img) == img.id {
				continue
			}
			file, e := b.Open(b.Files[img.key])
			if e != nil {
				return e
			}
			run := exec.CommandContext(cmd.Context(), "ctr", "--address", "/run/containerd/containerd.sock", "-n", "k8s.io", "images", "import", "-")
			run.Stdin = file
			run.Stderr = os.Stderr
			e = run.Run()
			file.Close()
			// CRI receives containerd's image events asynchronously.
			if e != nil {
				return fmt.Errorf("%s import: %w", img.tag, e)
			}
			for i := 0; i < 40 && inspect(img) != img.id; i++ {
				select {
				case <-cmd.Context().Done():
					return cmd.Context().Err()
				case <-time.After(250 * time.Millisecond):
				}
			}
			if inspect(img) != img.id {
				return fmt.Errorf("%s import failed", img.tag)
			}
		}
		return nil
	}
	return cmd
}
