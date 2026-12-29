package transport

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"easydeploy/internal/config"
	"easydeploy/pkg/api"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"
	"golang.org/x/term"
)

type SSH struct{ KnownHosts string }

func secret(prompt string) ([]byte, error) {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return nil, errors.New("terminal required")
	}
	fmt.Fprint(os.Stderr, prompt)
	b, e := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	return b, e
}

func auth(ctx context.Context, ref string) (ssh.AuthMethod, func(), error) {
	done := func() {}
	switch {
	case ref == "agent":
		sock, e := (&net.Dialer{}).DialContext(ctx, "unix", os.Getenv("SSH_AUTH_SOCK"))
		if e != nil {
			return nil, done, e
		}
		if t, ok := ctx.Deadline(); ok {
			sock.SetDeadline(t)
		}
		return ssh.PublicKeysCallback(agent.NewClient(sock).Signers), func() { sock.Close() }, nil
	case ref == "prompt":
		return ssh.PasswordCallback(func() (string, error) { b, e := secret("SSH password: "); return string(b), e }), done, nil
	default:
		path := strings.TrimPrefix(ref, "file:")
		if strings.HasPrefix(ref, "ssh/") {
			home, e := os.UserHomeDir()
			if e != nil {
				return nil, done, e
			}
			path = filepath.Join(home, ".ssh", strings.TrimPrefix(ref, "ssh/"))
		}
		b, e := os.ReadFile(path)
		if e != nil {
			return nil, done, e
		}
		key, e := ssh.ParsePrivateKey(b)
		var missing *ssh.PassphraseMissingError
		if errors.As(e, &missing) {
			pw, err := secret("Key passphrase: ")
			if err != nil {
				return nil, done, err
			}
			key, e = ssh.ParsePrivateKeyWithPassphrase(b, pw)
		}
		if e != nil {
			return nil, done, e
		}
		return ssh.PublicKeys(key), done, nil
	}
}

// Dial shares host key verification and authentication with trusted controller plugins.
func (s SSH) Dial(ctx context.Context, c config.Connection, n config.Node) (*ssh.Client, error) {
	client, code := s.connect(ctx, c, n, &Result{})
	if code != "" {
		return nil, errors.New(code)
	}
	return client, nil
}
func (s SSH) connect(ctx context.Context, c config.Connection, n config.Node, r *Result) (*ssh.Client, string) {
	var check ssh.HostKeyCallback
	if n.Fingerprint == "" {
		path := s.KnownHosts
		if path == "" {
			home, e := os.UserHomeDir()
			if e != nil {
				return nil, "host_key_unknown"
			}
			path = filepath.Join(home, ".ssh", "known_hosts")
		}
		var e error
		check, e = knownhosts.New(path)
		if e != nil {
			return nil, "known_hosts_unavailable"
		}
	}
	method, cleanup, e := auth(ctx, c.CredentialRef)
	if e != nil {
		return nil, "credential_unavailable"
	}
	defer cleanup()
	code := "ssh_handshake"
	algorithms := []string{ssh.KeyAlgoED25519}
	for _, k := range ssh.SupportedAlgorithms().HostKeys {
		if k != ssh.KeyAlgoED25519 {
			algorithms = append(algorithms, k)
		}
	}
	cfg := &ssh.ClientConfig{HostKeyAlgorithms: algorithms, User: c.User, Auth: []ssh.AuthMethod{method}, HostKeyCallback: func(host string, addr net.Addr, k ssh.PublicKey) error {
		r.HostKey = ssh.FingerprintSHA256(k)
		if n.Fingerprint != "" {
			if n.Fingerprint != r.HostKey {
				code = "host_key_changed"
				return errors.New(code)
			}
		} else if err := check(host, addr, k); err != nil {
			code = "host_key_changed"
			var ke *knownhosts.KeyError
			if errors.As(err, &ke) && len(ke.Want) == 0 {
				code = "host_key_unknown"
			}
			return err
		}
		code = "ssh_auth_failed"
		return nil
	}}
	addr := net.JoinHostPort(n.Address, strconv.Itoa(c.Port))
	conn, e := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if e != nil {
		return nil, "ssh_unreachable"
	}
	if t, ok := ctx.Deadline(); ok {
		conn.SetDeadline(t)
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	cc, ch, req, e := ssh.NewClientConn(conn, addr, cfg)
	if e != nil {
		conn.Close()
		return nil, code
	}
	return ssh.NewClient(cc, ch, req), ""
}

func run(client *ssh.Client, cmd string, data []byte) ([]byte, int) {
	return stream(client, cmd, bytes.NewReader(data))
}
func stream(client *ssh.Client, cmd string, data io.Reader) ([]byte, int) {
	session, e := client.NewSession()
	if e != nil {
		return nil, -1
	}
	defer session.Close()
	var out bounded
	session.Stdin = data
	session.Stdout = &out
	if e = session.Run(cmd); e != nil {
		var exit *ssh.ExitError
		if errors.As(e, &exit) {
			return out.buf.Bytes(), exit.ExitStatus()
		}
		return nil, -1
	}
	return out.buf.Bytes(), 0
}

const bootstrap = `uname -s; uname -m; uname -r; id -u 2>/dev/null || echo unknown
if [ -r /etc/os-release ]; then
 while IFS= read -r line; do case "$line" in ID=*|VERSION_ID=*) echo "$line";; esac; done < /etc/os-release
fi`

func fallback(b []byte, arch string) (api.Facts, string) {
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	f := api.Facts{UID: -1, OS: "unknown"}
	if len(lines) < 4 || lines[0] != "Linux" {
		return f, "unsupported_os"
	}
	f.Kernel = lines[2]
	if uid, e := strconv.Atoi(lines[3]); e == nil {
		f.UID = uid
	}
	for _, v := range lines[4:] {
		k, val, _ := strings.Cut(v, "=")
		val = strings.Trim(val, "\"'")
		switch k {
		case "ID":
			f.OS = val
		case "VERSION_ID":
			f.Version = val
		}
	}
	switch lines[1] {
	case "x86_64", "amd64":
		f.Arch = "amd64"
	case "aarch64", "arm64":
		f.Arch = "arm64"
	default:
		f.Arch = lines[1]
		return f, "unsupported_arch"
	}
	if arch != "" && arch != f.Arch {
		return f, "arch_mismatch"
	}
	return f, ""
}

// A single shell owns the directory for the entire transfer. Closing stdin
// early fails the checksum; the trap also runs on normal SSH hangup.
const upload = `umask 077
for tool in mktemp cat chmod rm rmdir sha256sum; do command -v "$tool" >/dev/null || exit 40; done
dir=$(mktemp -d '%s/easydeploy.XXXXXXXXXX') || exit 41
trap 'rm -f "$dir/runner"; rmdir "$dir" || exit 47' EXIT
trap 'exit 46' HUP INT TERM
cat > "$dir/runner" || exit 42
sum=$(sha256sum "$dir/runner") || exit 43
[ "${sum%%%% *}" = '%s' ] || exit 43
chmod 700 "$dir/runner" || exit 44
cd "$dir" || exit 41
./runner <<'ED_REQUEST'
%s
ED_REQUEST
rc=$?
case $rc in 0) exit 0;; 126) exit 45;; *) exit 48;; esac`

func transferCode(rc int) string {
	switch rc {
	case 0:
		return ""
	case -1, 46:
		return "ssh_disconnected"
	case 40:
		return "bootstrap_tool_missing"
	case 41:
		return "workdir_denied"
	case 42:
		return "upload_failed"
	case 43:
		return "checksum_failed"
	case 44:
		return "chmod_failed"
	case 45:
		return "runner_noexec"
	case 47:
		return "cleanup_failed"
	default:
		return "runner_failed"
	}
}

func (s SSH) Discover(ctx context.Context, c config.Connection, n config.Node) (r Result) {
	r = Result{ID: n.ID, Node: n.Name, Access: "unknown", Facts: api.Facts{UID: -1}}
	defer func() {
		if ctx.Err() != nil {
			r.ErrorCode = "deadline_exceeded"
		}
	}()
	client, code := s.connect(ctx, c, n, &r)
	if code != "" {
		r.ErrorCode = code
		return
	}
	defer client.Close()
	stop := context.AfterFunc(ctx, func() { client.Close() })
	defer stop()
	b, rc := run(client, bootstrap, nil)
	if rc != 0 {
		r.ErrorCode = "ssh_disconnected"
		return
	}
	r.Facts, r.ErrorCode = fallback(b, n.Arch)
	if r.ErrorCode != "" {
		return
	}
	data, sum, e := binary(r.Facts.Arch)
	if e != nil {
		r.ErrorCode = "runner_missing"
		return
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(time.Minute)
	}
	q := api.Request{Protocol: api.Protocol, RunID: rand.Text(), StepID: n.ID, Attempt: 1, Deadline: deadline.Unix(), Action: "discover"}
	req, _ := json.Marshal(q)
	out, rc := run(client, fmt.Sprintf(upload, c.WorkDir, sum, req), data)
	if r.ErrorCode = transferCode(rc); r.ErrorCode != "" {
		return
	}
	var reply api.Response
	if api.Decode(bytes.NewReader(out), &reply) != nil || reply.RunID != q.RunID || reply.StepID != q.StepID || reply.Protocol != api.Protocol || reply.Version != api.Version || reply.Changed {
		r.ErrorCode = "protocol_mismatch"
		return
	}
	if reply.ErrorCode == "deadline_exceeded" {
		r.ErrorCode = reply.ErrorCode
		return
	}
	if reply.ErrorCode != "" || reply.Observed.Arch != r.Facts.Arch {
		r.ErrorCode = "runner_invalid"
		return
	}
	r.Facts = reply.Observed
	r.Access = "user"
	if r.Facts.UID == 0 {
		r.Access = "root"
	} else if c.Become == "sudo" {
		_, rc = run(client, "sudo -n true", nil)
		if rc == -1 {
			r.ErrorCode = "ssh_disconnected"
		} else if rc != 0 {
			r.ErrorCode = "sudo_denied"
		} else {
			r.Access = "sudo"
		}
	}
	return
}
