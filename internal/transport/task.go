package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"

	"easydeploy/internal/config"
	"easydeploy/internal/resource"
	"easydeploy/pkg/api"
)

// The fixed-size executable prefix is followed by one line of task metadata
// and the optional artifact stream. Neither contents nor paths enter argv.
const taskShell = `set -eu
umask 077
dir=$(mktemp -d '%s/easydeploy.XXXXXXXXXX') || exit 41
trap 'rm -f "$dir/runner"; rmdir "$dir" || exit 47' EXIT
trap 'exit 46' HUP INT TERM
head -c %d > "$dir/runner" || exit 42
sum=$(sha256sum "$dir/runner") || exit 43
[ "${sum%%%% *}" = '%s' ] || exit 43
chmod 700 "$dir/runner" || exit 44
"$dir/runner" task`

func Task(ctx context.Context, c config.Connection, n config.Node, t resource.Task, body io.Reader) (string, error) {
	if n.Transport == "local" {
		if runtime.GOOS != "linux" {
			return "", errors.New("local execution requires Linux")
		}
		return resource.Execute(ctx, t, body)
	}
	client, code := (SSH{}).connect(ctx, c, n, &Result{})
	if code != "" {
		return "", errors.New(code)
	}
	defer client.Close()
	stop := context.AfterFunc(ctx, func() { client.Close() })
	defer stop()
	data, sum, e := binary(n.Arch)
	if e != nil {
		return "", e
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		return "", errors.New("deadline required")
	}
	t.Protocol = api.Protocol
	t.Deadline = deadline.UnixMilli()
	header, e := json.Marshal(t)
	if e != nil || len(header) >= api.Limit {
		return "", errors.New("task too large")
	}
	cmd := fmt.Sprintf(taskShell, c.WorkDir, len(data), sum)
	if c.Become == "sudo" {
		if c.WorkDir != "/tmp" {
			return "", errors.New("sudo runner requires /tmp")
		}
		cmd = "sudo -n sh -c '" + strings.ReplaceAll(cmd, "'", "'\\''") + "'"
	}
	out, rc := stream(client, cmd, io.MultiReader(bytes.NewReader(data), bytes.NewReader(append(header, '\n')), body))
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if rc != 0 {
		return "", errors.New(transferCode(rc))
	}
	var reply resource.Reply
	if api.Decode(bytes.NewReader(out), &reply) != nil {
		return "", errors.New("invalid runner response")
	}
	if reply.Error != "" {
		return "", errors.New(reply.Error)
	}
	return reply.Value, nil
}
