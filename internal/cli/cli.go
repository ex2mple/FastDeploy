package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"fastdeploy/internal/agent"
	"fastdeploy/internal/config"
	fdserver "fastdeploy/internal/server"
	"fastdeploy/internal/ssh"
)

func Main(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printHelp(stdout)
		return 0
	}

	switch args[0] {
	case "help", "--help", "-h":
		printHelp(stdout)
		return 0
	case "init":
		if err := runInit(stdin, stdout); err != nil {
			fmt.Fprintf(stderr, "fd init: %v\n", err)
			return 1
		}
		return 0
	case "info":
		if err := runInfo(stdout); err != nil {
			fmt.Fprintf(stderr, "fd info: %v\n", err)
			return 1
		}
		return 0
	case "deploy":
		if err := runDeploy(args[1:], stdout); err != nil {
			fmt.Fprintf(stderr, "fd deploy: %v\n", err)
			return 1
		}
		return 0
	case "list", "status", "logs", "restart", "stop":
		if err := runPlanCommand(args[0], args[1:], stdout); err != nil {
			fmt.Fprintf(stderr, "fd %s: %v\n", args[0], err)
			return 1
		}
		return 0
	case "env":
		if err := runEnv(args[1:], stdout); err != nil {
			fmt.Fprintf(stderr, "fd env: %v\n", err)
			return 1
		}
		return 0
	case "secret":
		if err := runSecret(args[1:], stdin, stdout); err != nil {
			fmt.Fprintf(stderr, "fd secret: %v\n", err)
			return 1
		}
		return 0
	case "server":
		if err := runServer(args[1:], stdout); err != nil {
			fmt.Fprintf(stderr, "fd server: %v\n", err)
			return 1
		}
		return 0
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n", args[0])
		printHelp(stderr)
		return 2
	}
}

func runServer(args []string, stdout io.Writer) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		printServerHelp(stdout)
		return nil
	}

	switch args[0] {
	case "install", "init":
		host, options, agentBinary, acmeEmail, setupSSHKey, err := parseServerInstallArgs(args[1:])
		if err != nil {
			return err
		}
		options.Host = host
		setupPublicKey := ""
		verifyIdentityFile := ""
		if setupSSHKey {
			identityFile, publicKey, err := fdserver.PrepareSetupKey(host, options.IdentityFile)
			if err != nil {
				return err
			}
			setupPublicKey = publicKey
			verifyIdentityFile = identityFile
			if options.IdentityFile == "" {
				options.IdentityFile = identityFile
			}
		}
		output, err := fdserver.Install(context.Background(), fdserver.InstallOptions{
			SSH:                options,
			AgentBinary:        agentBinary,
			ACMEEmail:          acmeEmail,
			SetupPublicKey:     setupPublicKey,
			VerifyIdentityFile: verifyIdentityFile,
		})
		if output != "" {
			fmt.Fprint(stdout, output)
			if !strings.HasSuffix(output, "\n") {
				fmt.Fprintln(stdout)
			}
		}
		return err
	case "info":
		host, options, err := parseServerInfoArgs(args[1:])
		if err != nil {
			return err
		}
		options.Host = host
		output, err := (ssh.Client{Options: options}).Run(context.Background(), []string{"sh", "-lc", "fastdeployd version && docker compose -p fastdeploy-traefik -f /var/lib/fast-deploy/traefik/docker-compose.yml ps"}, nil)
		if output != nil {
			fmt.Fprint(stdout, string(output))
		}
		return err
	case "git-key":
		return runServerGitKey(args[1:], stdout)
	case "git-test":
		return runServerGitTest(args[1:], stdout)
	default:
		return fmt.Errorf("unknown server subcommand %q", args[0])
	}
}

func runServerGitKey(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: fd server git-key <create|show> <host-or-server> --app <app>")
	}
	command := args[0]
	if command != "create" && command != "show" {
		return fmt.Errorf("unknown git-key subcommand %q", command)
	}
	host, options, git, err := parseServerGitArgs(args[1:], false)
	if err != nil {
		return err
	}
	options.Host = host
	agentCommand := "git-key-" + command
	return invokeAgent(stdout, options, agent.Request{Command: agentCommand, Git: &git})
}

func runServerGitTest(args []string, stdout io.Writer) error {
	host, options, git, err := parseServerGitArgs(args, true)
	if err != nil {
		return err
	}
	options.Host = host
	return invokeAgent(stdout, options, agent.Request{Command: "git-test", Git: &git})
}

func parseServerGitArgs(args []string, repoAllowed bool) (string, ssh.Options, agent.GitRequest, error) {
	if len(args) == 0 {
		return "", ssh.Options{}, agent.GitRequest{}, fmt.Errorf("host is required")
	}
	host := ""
	options := ssh.Options{}
	git := agent.GitRequest{}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "--identity-file":
			i++
			if i >= len(args) {
				return "", ssh.Options{}, agent.GitRequest{}, fmt.Errorf("--identity-file requires a path")
			}
			options.IdentityFile = args[i]
		case "--ssh-user":
			i++
			if i >= len(args) {
				return "", ssh.Options{}, agent.GitRequest{}, fmt.Errorf("--ssh-user requires a user")
			}
			options.User = args[i]
		case "--ssh-port":
			i++
			if i >= len(args) {
				return "", ssh.Options{}, agent.GitRequest{}, fmt.Errorf("--ssh-port requires a port")
			}
			port, err := strconv.Atoi(args[i])
			if err != nil || port < 1 || port > 65535 {
				return "", ssh.Options{}, agent.GitRequest{}, fmt.Errorf("--ssh-port must be between 1 and 65535")
			}
			options.Port = port
		case "--ask-pass":
			options.AskPass = true
		case "--app":
			i++
			if i >= len(args) {
				return "", ssh.Options{}, agent.GitRequest{}, fmt.Errorf("--app requires an app name")
			}
			git.App = args[i]
		case "--repo":
			if !repoAllowed {
				return "", ssh.Options{}, agent.GitRequest{}, fmt.Errorf("--repo is not valid for this command")
			}
			i++
			if i >= len(args) {
				return "", ssh.Options{}, agent.GitRequest{}, fmt.Errorf("--repo requires a Git URL")
			}
			git.Repo = args[i]
		default:
			if strings.HasPrefix(arg, "-") {
				return "", ssh.Options{}, agent.GitRequest{}, fmt.Errorf("unknown option %q", arg)
			}
			if host != "" {
				return "", ssh.Options{}, agent.GitRequest{}, fmt.Errorf("expected one host")
			}
			host = arg
		}
	}
	if host == "" {
		return "", ssh.Options{}, agent.GitRequest{}, fmt.Errorf("host is required")
	}
	if git.App == "" || (repoAllowed && git.Repo == "") {
		if cfg, err := config.LoadProject("fast-deploy.yaml"); err == nil {
			if git.App == "" {
				git.App = cfg.App.Name
			}
			if repoAllowed && git.Repo == "" {
				git.Repo = cfg.Source.Repo
			}
		}
	}
	if git.App == "" {
		return "", ssh.Options{}, agent.GitRequest{}, fmt.Errorf("--app is required")
	}
	if repoAllowed && git.Repo == "" {
		return "", ssh.Options{}, agent.GitRequest{}, fmt.Errorf("--repo is required when fast-deploy.yaml is not available")
	}
	return host, options, git, nil
}

func parseServerInstallArgs(args []string) (string, ssh.Options, string, string, bool, error) {
	if len(args) == 0 {
		return "", ssh.Options{}, "", "", false, fmt.Errorf("usage: fd server install <host> [--agent-binary <path>] [--acme-email <email>]")
	}
	host := ""
	options := ssh.Options{}
	agentBinary := ""
	acmeEmail := ""
	setupSSHKey := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "--identity-file":
			i++
			if i >= len(args) {
				return "", ssh.Options{}, "", "", false, fmt.Errorf("--identity-file requires a path")
			}
			options.IdentityFile = args[i]
		case "--ssh-user":
			i++
			if i >= len(args) {
				return "", ssh.Options{}, "", "", false, fmt.Errorf("--ssh-user requires a user")
			}
			options.User = args[i]
		case "--ssh-port":
			i++
			if i >= len(args) {
				return "", ssh.Options{}, "", "", false, fmt.Errorf("--ssh-port requires a port")
			}
			port, err := strconv.Atoi(args[i])
			if err != nil || port < 1 || port > 65535 {
				return "", ssh.Options{}, "", "", false, fmt.Errorf("--ssh-port must be between 1 and 65535")
			}
			options.Port = port
		case "--ask-pass":
			options.AskPass = true
		case "--agent-binary":
			i++
			if i >= len(args) {
				return "", ssh.Options{}, "", "", false, fmt.Errorf("--agent-binary requires a path")
			}
			agentBinary = args[i]
		case "--acme-email":
			i++
			if i >= len(args) {
				return "", ssh.Options{}, "", "", false, fmt.Errorf("--acme-email requires an email address")
			}
			acmeEmail = args[i]
		case "--setup-ssh-key":
			setupSSHKey = true
		default:
			if strings.HasPrefix(arg, "-") {
				return "", ssh.Options{}, "", "", false, fmt.Errorf("unknown option %q", arg)
			}
			if host != "" {
				return "", ssh.Options{}, "", "", false, fmt.Errorf("expected one host")
			}
			host = arg
		}
	}
	if host == "" {
		return "", ssh.Options{}, "", "", false, fmt.Errorf("host is required")
	}
	return host, options, agentBinary, acmeEmail, setupSSHKey, nil
}

func parseServerInfoArgs(args []string) (string, ssh.Options, error) {
	host, options, _, _, _, err := parseServerInstallArgs(args)
	return host, options, err
}

func runDeploy(args []string, stdout io.Writer) error {
	targetName := "production"
	options := ssh.Options{}

	positionals := []string{}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "--identity-file":
			i++
			if i >= len(args) {
				return fmt.Errorf("--identity-file requires a path")
			}
			options.IdentityFile = args[i]
		case "--ssh-user":
			i++
			if i >= len(args) {
				return fmt.Errorf("--ssh-user requires a user")
			}
			options.User = args[i]
		case "--ssh-port":
			i++
			if i >= len(args) {
				return fmt.Errorf("--ssh-port requires a port")
			}
			port, err := strconv.Atoi(args[i])
			if err != nil || port < 1 || port > 65535 {
				return fmt.Errorf("--ssh-port must be between 1 and 65535")
			}
			options.Port = port
		case "--forward-agent":
			options.ForwardAgent = true
		case "--ask-pass":
			options.AskPass = true
		default:
			if strings.HasPrefix(arg, "-") {
				return fmt.Errorf("unknown option %q", arg)
			}
			positionals = append(positionals, arg)
		}
	}
	if len(positionals) > 1 {
		return fmt.Errorf("expected at most one target")
	}
	if len(positionals) == 1 {
		targetName = positionals[0]
	}

	cfg, err := config.LoadProject("fast-deploy.yaml")
	if err != nil {
		return err
	}
	plan, err := cfg.Plan(targetName)
	if err != nil {
		return err
	}

	options.Host = plan.Target.Host
	if options.User == "" {
		options.User = plan.Target.User
	}
	if options.Port == 0 {
		options.Port = plan.Target.Port
	}
	if plan.Source.Auth.Method == "ssh_agent_forwarding" {
		options.ForwardAgent = true
	}

	return invokeAgent(stdout, options, agent.Request{Command: "deploy", Plan: &plan})
}

func runEnv(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("expected subcommand push or list")
	}
	switch args[0] {
	case "push":
		if len(args) != 3 {
			return fmt.Errorf("usage: fd env push <target> <file>")
		}
		plan, options, err := planForTarget(args[1])
		if err != nil {
			return err
		}
		data, err := os.ReadFile(args[2])
		if err != nil {
			return err
		}
		return invokeAgent(stdout, options, agent.Request{
			Command: "env-push",
			Env: &agent.EnvRequest{
				App:     plan.App.Name,
				Profile: plan.Env.Profile,
				Content: string(data),
			},
		})
	case "list":
		if len(args) != 2 {
			return fmt.Errorf("usage: fd env list <target>")
		}
		plan, options, err := planForTarget(args[1])
		if err != nil {
			return err
		}
		return invokeAgent(stdout, options, agent.Request{
			Command: "env-list",
			Env: &agent.EnvRequest{
				App:     plan.App.Name,
				Profile: plan.Env.Profile,
			},
		})
	default:
		return fmt.Errorf("unknown env subcommand %q", args[0])
	}
}

func runPlanCommand(command string, args []string, stdout io.Writer) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: fd %s <target>", command)
	}
	plan, options, err := planForTarget(args[0])
	if err != nil {
		return err
	}
	return invokeAgent(stdout, options, agent.Request{Command: command, Plan: &plan})
}

func runSecret(args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) != 3 || args[0] != "set" {
		return fmt.Errorf("usage: fd secret set <target> <key>")
	}
	plan, options, err := planForTarget(args[1])
	if err != nil {
		return err
	}
	reader := bufio.NewReader(stdin)
	value, err := prompt(reader, stdout, "Value for "+args[2])
	if err != nil {
		return err
	}
	return invokeAgent(stdout, options, agent.Request{
		Command: "secret-set",
		Env: &agent.EnvRequest{
			App:     plan.App.Name,
			Profile: plan.Env.Profile,
			Key:     args[2],
			Value:   value,
		},
	})
}

func planForTarget(targetName string) (config.Plan, ssh.Options, error) {
	cfg, err := config.LoadProject("fast-deploy.yaml")
	if err != nil {
		return config.Plan{}, ssh.Options{}, err
	}
	plan, err := cfg.Plan(targetName)
	if err != nil {
		return config.Plan{}, ssh.Options{}, err
	}
	return plan, ssh.Options{
		Host: plan.Target.Host,
		User: plan.Target.User,
		Port: plan.Target.Port,
	}, nil
}

func invokeAgent(stdout io.Writer, options ssh.Options, req agent.Request) error {
	var request bytes.Buffer
	if err := agent.EncodeRequest(&request, req); err != nil {
		return err
	}

	output, err := (ssh.Client{Options: options}).Run(context.Background(), []string{"fastdeployd"}, request.Bytes())
	if err != nil {
		return err
	}
	response, err := agent.DecodeResponse(bytes.NewReader(output))
	if err != nil {
		return err
	}
	if !response.OK {
		return errors.New(response.Error)
	}
	if response.Message != "" {
		fmt.Fprintln(stdout, response.Message)
	}
	return nil
}

func runInfo(stdout io.Writer) error {
	cfg, err := config.LoadProject("fast-deploy.yaml")
	if err != nil {
		return err
	}

	fmt.Fprintf(stdout, "App: %s\n", cfg.App.Name)
	if cfg.App.Description != "" {
		fmt.Fprintf(stdout, "Description: %s\n", cfg.App.Description)
	}
	fmt.Fprintf(stdout, "Version: %s\n", cfg.Version)
	fmt.Fprintf(stdout, "Targets: %d\n", len(cfg.Targets))

	names := cfg.TargetNames()
	for _, name := range names {
		plan, err := cfg.Plan(name)
		if err != nil {
			return err
		}

		fmt.Fprintf(stdout, "\nTarget: %s\n", plan.Target.Name)
		fmt.Fprintf(stdout, "  Host: %s\n", plan.Target.Host)
		if plan.Target.User != "" {
			fmt.Fprintf(stdout, "  User: %s\n", plan.Target.User)
		}
		fmt.Fprintf(stdout, "  SSH port: %d\n", plan.Target.Port)
		fmt.Fprintf(stdout, "  App dir: %s\n", plan.Target.AppDir)
		fmt.Fprintf(stdout, "  Source: %s", plan.Source.Repo)
		if plan.Source.Ref != "" {
			fmt.Fprintf(stdout, " @ %s", plan.Source.Ref)
		}
		fmt.Fprintln(stdout)
		fmt.Fprintf(stdout, "  Git auth: %s\n", plan.Source.Auth.Method)
		fmt.Fprintf(stdout, "  Compose project: %s\n", plan.Compose.Project)
		fmt.Fprintf(stdout, "  Compose files: %s\n", strings.Join(plan.Compose.Files, ", "))
		fmt.Fprintf(stdout, "  Env profile: %s\n", plan.Env.Profile)
		fmt.Fprintf(stdout, "  Routes: %d\n", len(plan.Routes))
		for _, route := range plan.Routes {
			fmt.Fprintf(stdout, "    - %s: %s -> %s:%d", route.Name, route.Host, route.Service, route.Port)
			if route.PathPrefix != "" {
				fmt.Fprintf(stdout, " path=%s", route.PathPrefix)
			}
			if route.TLS.Enabled {
				fmt.Fprintf(stdout, " tls=%s", route.TLS.CertResolver)
			} else {
				fmt.Fprint(stdout, " tls=false")
			}
			fmt.Fprintln(stdout)
		}
	}

	return nil
}

func runInit(stdin io.Reader, stdout io.Writer) error {
	path := "fast-deploy.yaml"
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s already exists", path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	reader := bufio.NewReader(stdin)
	appName, err := prompt(reader, stdout, "App name")
	if err != nil {
		return err
	}
	host, err := prompt(reader, stdout, "Production SSH host")
	if err != nil {
		return err
	}
	repo, err := prompt(reader, stdout, "Git repository URL")
	if err != nil {
		return err
	}
	composeFile, err := promptDefault(reader, stdout, "Compose file", "docker-compose.yml")
	if err != nil {
		return err
	}
	service, err := prompt(reader, stdout, "HTTP service name")
	if err != nil {
		return err
	}
	port, err := promptDefault(reader, stdout, "HTTP service port", "3000")
	if err != nil {
		return err
	}
	domain, err := prompt(reader, stdout, "Public domain")
	if err != nil {
		return err
	}

	authMethod := "none"
	if strings.HasPrefix(repo, "git@") || strings.HasPrefix(repo, "ssh://") {
		authMethod = "server_ssh_key"
	}

	content := fmt.Sprintf(`version: "1"

app:
  name: %s

targets:
  production:
    host: %s
    compose:
      project: %s-production
    env:
      profile: production
    routes:
      - host: %s
        service: %s
        port: %s
        tls:
          enabled: true
          certResolver: letsencrypt

source:
  type: git
  repo: %s
  ref: main
  auth:
    method: %s

compose:
  project: %s
  files:
    - %s
  pull: missing
  build: false
  remove_orphans: true

env:
  profile: production
`, appName, host, appName, domain, service, port, repo, authMethod, appName, composeFile)

	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Wrote %s\n", filepath.Clean(path))
	return nil
}

func prompt(reader *bufio.Reader, stdout io.Writer, label string) (string, error) {
	for {
		fmt.Fprintf(stdout, "%s: ", label)
		value, err := reader.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		value = strings.TrimSpace(value)
		if value != "" {
			return value, nil
		}
		if errors.Is(err, io.EOF) {
			return "", fmt.Errorf("%s is required", label)
		}
	}
}

func promptDefault(reader *bufio.Reader, stdout io.Writer, label, defaultValue string) (string, error) {
	fmt.Fprintf(stdout, "%s [%s]: ", label, defaultValue)
	value, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return defaultValue, nil
	}
	return value, nil
}

func notImplemented(stderr io.Writer, command string) int {
	fmt.Fprintf(stderr, "fd %s: command stub exists, implementation is pending\n", command)
	return 2
}

func printHelp(stdout io.Writer) {
	fmt.Fprint(stdout, `FastDeploy

Usage:
  fd init
  fd info
  fd deploy [target]
  fd list <target>
  fd status <target>
  fd logs <target>
  fd restart <target>
  fd stop <target>
  fd env push <target> <file>
  fd env list <target>
  fd secret set <target> <key>
  fd server init <host-or-server>
  fd server info <host-or-server>
  fd server install <host>
  fd server git-key create <host-or-server> --app <app>
  fd server git-key show <host-or-server> --app <app>
  fd server git-test <host-or-server> --app <app>

`)
}

func printServerHelp(stdout io.Writer) {
	fmt.Fprint(stdout, `FastDeploy server commands

Usage:
  fd server init <host-or-server>
  fd server info <host-or-server>
  fd server install <host> [--ask-pass] [--setup-ssh-key]
  fd server git-key create <host-or-server> --app <app>
  fd server git-key show <host-or-server> --app <app>
  fd server git-test <host-or-server> --app <app>

`)
}
