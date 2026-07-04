package ssh

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// AskPassEnv marks the current process as the SSH_ASKPASS helper. When set to
// "1", the binary must print AskPassValueEnv and exit instead of running its
// normal command surface. This lets a single in-memory password be reused for
// every SSH connection FastDeploy opens without re-prompting the operator.
const (
	AskPassEnv      = "FASTDEPLOY_ASKPASS"
	AskPassValueEnv = "FASTDEPLOY_ASKPASS_VALUE"
)

type Options struct {
	Host         string
	User         string
	Port         int
	IdentityFile string
	ForwardAgent bool
	AskPass      bool
	// Password, when set, is supplied to ssh through an SSH_ASKPASS helper so it
	// is reused across connections. It is held in memory only and never written
	// to disk or logged.
	Password string
	// AcceptNewHostKey relaxes strict host key checking to accept-new, so ssh
	// records an unknown host's key instead of failing in BatchMode. Set it only
	// after the operator explicitly trusted the host — e.g. confirmed a host key
	// change after a server reinstall.
	AcceptNewHostKey bool
}

type Client struct {
	Options Options
	Binary  string
	Stderr  io.Writer
}

func (c Client) Run(ctx context.Context, remoteArgs []string, stdin []byte) ([]byte, error) {
	binary := c.Binary
	if binary == "" {
		binary = "ssh"
	}

	args, err := BuildArgs(c.Options, remoteArgs)
	if err != nil {
		return nil, err
	}

	cmd := exec.CommandContext(ctx, binary, args...)
	if len(stdin) > 0 {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	env, err := askPassEnv(c.Options.Password)
	if err != nil {
		return nil, err
	}
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	if c.Stderr != nil {
		cmd.Stderr = io.MultiWriter(&stderr, c.Stderr)
	} else {
		cmd.Stderr = &stderr
	}

	if err := cmd.Run(); err != nil {
		if changed := hostKeyChangedError(c.Options, stderr.String(), err); changed != nil {
			return stdout.Bytes(), changed
		}
		if strings.Contains(stderr.String(), "Permission denied (") {
			return stdout.Bytes(), &AuthFailedError{Dest: destination(c.Options), cause: err}
		}
		if stderr.Len() > 0 {
			return stdout.Bytes(), fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
		}
		return stdout.Bytes(), err
	}
	return stdout.Bytes(), nil
}

// HostKeyChangedError reports that the server presented a different host key
// than the one recorded in known_hosts. That is routine after a server
// reinstall, but it is also the symptom of a man-in-the-middle attack, so fd
// never removes the old key without an explicit operator decision.
type HostKeyChangedError struct {
	Host        string // bare host without user@, as recorded in known_hosts
	Port        int
	Fingerprint string // fingerprint of the new key ssh reported, if present
	cause       error
}

func (e *HostKeyChangedError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "the host key for %s has changed since the last connection", e.Host)
	if e.Fingerprint != "" {
		fmt.Fprintf(&b, " (new key: %s)", e.Fingerprint)
	}
	fmt.Fprintf(&b, ". If the server was reinstalled this is expected: run `ssh-keygen -R %s` to remove the old key, then retry. "+
		"If not, someone may be intercepting the connection — do not proceed.", knownHostsTarget(e.Host, e.Port))
	return b.String()
}

func (e *HostKeyChangedError) Unwrap() error { return e.cause }

// AuthFailedError reports that the server rejected every credential ssh
// offered ("Permission denied"). The most common cause in practice is a wrong
// SSH user — connecting as the local username to a fresh server that only has
// root — so the message points there first.
type AuthFailedError struct {
	Dest  string // user@host the connection was attempted as
	cause error
}

func (e *AuthFailedError) Error() string {
	return fmt.Sprintf("the server rejected the SSH login for %s. "+
		"Check the SSH user — fresh cloud servers usually accept only root — "+
		"and that a matching key is installed on the server (or retry with a password).", e.Dest)
}

func (e *AuthFailedError) Unwrap() error { return e.cause }

// hostKeyChangedError detects OpenSSH's host-key-mismatch failure in stderr
// and converts it to a typed error. OpenSSH does not localize this message.
func hostKeyChangedError(options Options, stderr string, cause error) *HostKeyChangedError {
	if !strings.Contains(stderr, "REMOTE HOST IDENTIFICATION HAS CHANGED") {
		return nil
	}
	changed := &HostKeyChangedError{
		Host:  bareHost(options),
		Port:  options.Port,
		cause: cause,
	}
	// "The fingerprint for the ED25519 key sent by the remote host is\nSHA256:…."
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "SHA256:") {
			changed.Fingerprint = strings.TrimSuffix(line, ".")
			break
		}
	}
	return changed
}

// bareHost strips a user@ prefix so the result matches known_hosts entries.
func bareHost(options Options) string {
	host := options.Host
	if i := strings.LastIndex(host, "@"); i >= 0 {
		host = host[i+1:]
	}
	return host
}

// knownHostsTarget is the key ssh files a host under in known_hosts: the bare
// host for the default port, [host]:port otherwise. It is what ssh-keygen -R
// expects.
func knownHostsTarget(host string, port int) string {
	if i := strings.LastIndex(host, "@"); i >= 0 {
		host = host[i+1:]
	}
	if port > 0 && port != 22 {
		return fmt.Sprintf("[%s]:%d", host, port)
	}
	return host
}

// keygenBinary is a package variable so tests can substitute a recording stub.
var keygenBinary = "ssh-keygen"

// ForgetHost removes the host's entry from the user's known_hosts via
// ssh-keygen -R, which also handles hashed entries. Call it only after the
// operator confirmed the key change is expected.
func ForgetHost(host string, port int) error {
	cmd := exec.Command(keygenBinary, "-R", knownHostsTarget(host, port))
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if stderr.Len() > 0 {
			return fmt.Errorf("remove old host key: %w: %s", err, strings.TrimSpace(stderr.String()))
		}
		return fmt.Errorf("remove old host key: %w", err)
	}
	return nil
}

// askPassEnv returns the environment to run ssh with. When a password is
// present it points SSH_ASKPASS back at this binary (in askpass mode) and forces
// ssh to use it, so the operator is never prompted on the terminal and the same
// password serves every connection in a flow.
func askPassEnv(password string) ([]string, error) {
	env := os.Environ()
	if password == "" {
		return env, nil
	}
	self, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("locate fastdeploy binary for password auth: %w", err)
	}
	filtered := env[:0:0]
	for _, kv := range env {
		switch {
		case strings.HasPrefix(kv, "SSH_ASKPASS="),
			strings.HasPrefix(kv, "SSH_ASKPASS_REQUIRE="),
			strings.HasPrefix(kv, AskPassEnv+"="),
			strings.HasPrefix(kv, AskPassValueEnv+"="):
			continue
		}
		filtered = append(filtered, kv)
	}
	filtered = append(filtered,
		"SSH_ASKPASS="+self,
		"SSH_ASKPASS_REQUIRE=force",
		AskPassEnv+"=1",
		AskPassValueEnv+"="+password,
	)
	if os.Getenv("DISPLAY") == "" {
		filtered = append(filtered, "DISPLAY=:0")
	}
	return filtered, nil
}

func BuildArgs(options Options, remoteArgs []string) ([]string, error) {
	if options.Host == "" {
		return nil, fmt.Errorf("ssh host is required")
	}
	if len(remoteArgs) == 0 {
		return nil, fmt.Errorf("remote command is required")
	}

	args := []string{}
	if options.Port > 0 && options.Port != 22 {
		args = append(args, "-p", fmt.Sprint(options.Port))
	}
	if options.IdentityFile != "" {
		args = append(args, "-i", options.IdentityFile)
	}
	if options.ForwardAgent {
		args = append(args, "-A")
	}
	if !options.AskPass && options.Password == "" {
		args = append(args, "-o", "BatchMode=yes")
	}
	if options.AcceptNewHostKey {
		args = append(args, "-o", "StrictHostKeyChecking=accept-new")
	}

	args = append(args, destination(options))
	args = append(args, shellJoin(remoteArgs))
	return args, nil
}

func destination(options Options) string {
	if options.User == "" || strings.Contains(options.Host, "@") {
		return options.Host
	}
	return options.User + "@" + options.Host
}

func shellJoin(args []string) string {
	quoted := make([]string, 0, len(args))
	for _, arg := range args {
		quoted = append(quoted, shellQuote(arg))
	}
	return strings.Join(quoted, " ")
}

func shellQuote(arg string) string {
	if arg == "" {
		return "''"
	}
	if strings.IndexFunc(arg, func(r rune) bool {
		return !((r >= 'a' && r <= 'z') ||
			(r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') ||
			r == '_' || r == '-' || r == '.' || r == '/' || r == ':' || r == '=')
	}) == -1 {
		return arg
	}
	return "'" + strings.ReplaceAll(arg, "'", "'\"'\"'") + "'"
}
