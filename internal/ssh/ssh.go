package ssh

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
)

type Options struct {
	Host         string
	User         string
	Port         int
	IdentityFile string
	ForwardAgent bool
	AskPass      bool
}

type Client struct {
	Options Options
	Binary  string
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
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if stderr.Len() > 0 {
			return stdout.Bytes(), fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
		}
		return stdout.Bytes(), err
	}
	return stdout.Bytes(), nil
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
	if !options.AskPass {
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
