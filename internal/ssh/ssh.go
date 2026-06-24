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
		if stderr.Len() > 0 {
			return stdout.Bytes(), fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
		}
		return stdout.Bytes(), err
	}
	return stdout.Bytes(), nil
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
