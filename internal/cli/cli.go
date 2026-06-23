package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"fastdeploy/internal/agent"
	"fastdeploy/internal/config"
	fdserver "fastdeploy/internal/server"
	"fastdeploy/internal/ssh"
)

func Main(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	// When invoked as the SSH_ASKPASS helper, print the password supplied through
	// the environment and exit. ssh calls this binary with the prompt text as an
	// argument, which we intentionally ignore.
	if os.Getenv(ssh.AskPassEnv) == "1" {
		fmt.Fprintln(stdout, os.Getenv(ssh.AskPassValueEnv))
		return 0
	}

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
		if err := runServer(args[1:], stdin, stdout); err != nil {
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

func runServer(args []string, stdin io.Reader, stdout io.Writer) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		printServerHelp(stdout)
		return nil
	}

	switch args[0] {
	case "init":
		return runServerInit(args[1:], stdin, stdout)
	case "install":
		host, options, agentBinary, acmeEmail, setupSSHKey, err := parseServerInstallArgs(args[1:])
		if err != nil {
			return err
		}
		options.Host = host
		if err := ensurePassword(&options); err != nil {
			return err
		}
		output, err := runInstall(options, agentBinary, acmeEmail, setupSSHKey)
		writeInstallOutput(stdout, output)
		return err
	case "info":
		host, options, err := parseServerInfoArgs(args[1:])
		if err != nil {
			return err
		}
		options.Host = host
		if err := ensurePassword(&options); err != nil {
			return err
		}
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

// runInstall performs the lower-level server bootstrap. It is a package
// variable so the wizard's flow can be unit-tested without a live SSH server.
var runInstall = func(options ssh.Options, agentBinary, acmeEmail string, setupSSHKey bool) (string, error) {
	setupPublicKey := ""
	verifyIdentityFile := ""
	if setupSSHKey {
		identityFile, publicKey, err := fdserver.PrepareSetupKey(options.Host, options.IdentityFile)
		if err != nil {
			return "", err
		}
		setupPublicKey = publicKey
		verifyIdentityFile = identityFile
		if options.IdentityFile == "" {
			options.IdentityFile = identityFile
		}
	}
	return fdserver.Install(context.Background(), fdserver.InstallOptions{
		SSH:                options,
		AgentBinary:        agentBinary,
		ACMEEmail:          acmeEmail,
		SetupPublicKey:     setupPublicKey,
		VerifyIdentityFile: verifyIdentityFile,
	})
}

func writeInstallOutput(stdout io.Writer, output string) {
	if output == "" {
		return
	}
	fmt.Fprint(stdout, output)
	if !strings.HasSuffix(output, "\n") {
		fmt.Fprintln(stdout)
	}
}

// runServerInit is the interactive server wizard. It wraps the lower-level
// bootstrap so an operator never has to remember the advanced flag sequence:
// it resolves the host, picks an auth method, optionally installs an SSH key
// for future passwordless access, runs the install, and — when invoked inside a
// project — offers to wire up the Git deploy key and prints the next command.
func runServerInit(args []string, stdin io.Reader, stdout io.Writer) error {
	host, options, agentBinary, acmeEmail, setupSSHKey, err := parseInstallFlags(args)
	if err != nil {
		return err
	}
	reader := bufio.NewReader(stdin)

	fmt.Fprintln(stdout, "FastDeploy server setup wizard")
	fmt.Fprintln(stdout, "------------------------------")

	if host == "" {
		host, err = prompt(reader, stdout, "Server SSH host or alias")
		if err != nil {
			return err
		}
	}
	options.Host = host

	if options.User == "" && !strings.Contains(host, "@") {
		user, err := promptOptional(reader, stdout, "SSH user (blank for your SSH config default)")
		if err != nil {
			return err
		}
		options.User = user
	}
	if options.Port == 0 {
		portStr, err := promptOptional(reader, stdout, "SSH port (blank for 22 / SSH config)")
		if err != nil {
			return err
		}
		if portStr != "" {
			port, err := strconv.Atoi(portStr)
			if err != nil || port < 1 || port > 65535 {
				return fmt.Errorf("SSH port must be between 1 and 65535")
			}
			options.Port = port
		}
	}

	if !options.AskPass && options.IdentityFile == "" {
		usePassword, err := promptYesNo(reader, stdout, "Use a password for this first connection?", false)
		if err != nil {
			return err
		}
		options.AskPass = usePassword
	}
	if err := ensurePassword(&options); err != nil {
		return err
	}

	if !setupSSHKey {
		setupSSHKey, err = promptYesNo(reader, stdout, "Install an SSH key for passwordless access from now on?", options.AskPass)
		if err != nil {
			return err
		}
	}

	if acmeEmail == "" {
		acmeEmail, err = promptOptional(reader, stdout, "Email for Let's Encrypt TLS (blank to skip)")
		if err != nil {
			return err
		}
	}

	fmt.Fprintln(stdout, "\nInstalling FastDeploy runtime (Docker, Traefik, agent)...")
	output, err := runInstall(options, agentBinary, acmeEmail, setupSSHKey)
	writeInstallOutput(stdout, output)
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, "Server is ready.")

	cfg, cfgErr := config.LoadProject(config.DefaultConfigFilename)
	if cfgErr != nil {
		fmt.Fprintln(stdout, "\nNext: run `fd init` to create a project, then `fd deploy <target>`.")
		return nil
	}
	return wizardProjectFollowUp(reader, stdout, cfg, options)
}

// wizardProjectFollowUp runs the in-project portion of the wizard: it notes
// which target maps to this server and, for private repositories, creates and
// verifies a server-side Git deploy key.
func wizardProjectFollowUp(reader *bufio.Reader, stdout io.Writer, cfg *config.Config, options ssh.Options) error {
	app := cfg.App.Name

	matched := ""
	for _, name := range cfg.TargetNames() {
		plan, err := cfg.Plan(name)
		if err != nil {
			return err
		}
		if plan.Target.Host == options.Host {
			matched = name
			break
		}
	}
	if matched != "" {
		fmt.Fprintf(stdout, "\nTarget %q is configured for this server.\n", matched)
	} else {
		fmt.Fprintf(stdout, "\nNo target points at %s yet. Set targets.<name>.host: %s in fast-deploy.yaml to deploy here.\n", options.Host, options.Host)
	}

	privateDefault := strings.HasPrefix(cfg.Source.Repo, "git@") || strings.HasPrefix(cfg.Source.Repo, "ssh://")
	private, err := promptYesNo(reader, stdout, fmt.Sprintf("Is the Git repository for %q private?", app), privateDefault)
	if err != nil {
		return err
	}
	if !private {
		fmt.Fprintln(stdout, "Public repository: no deploy key needed.")
		if matched != "" {
			fmt.Fprintf(stdout, "Next: run `fd deploy %s`.\n", matched)
		}
		return nil
	}

	fmt.Fprintln(stdout, "\nCreating server-side Git deploy key...")
	if err := invokeAgent(stdout, options, agent.Request{Command: "git-key-create", Git: &agent.GitRequest{App: app}}); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "\nAdd the public key above as a deploy key in your Git host, then press Enter to verify access.")
	if _, err := reader.ReadString('\n'); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if err := invokeAgent(stdout, options, agent.Request{Command: "git-test", Git: &agent.GitRequest{App: app, Repo: cfg.Source.Repo}}); err != nil {
		fmt.Fprintf(stdout, "Git access not verified yet: %v\n", err)
		fmt.Fprintf(stdout, "After adding the key, run `fd server git-test %s --app %s`.\n", options.Host, app)
		return nil
	}
	if matched != "" {
		fmt.Fprintf(stdout, "Git access verified. Next: run `fd deploy %s`.\n", matched)
	} else {
		fmt.Fprintln(stdout, "Git access verified.")
	}
	return nil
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
	host, options, agentBinary, acmeEmail, setupSSHKey, err := parseInstallFlags(args)
	if err != nil {
		return "", ssh.Options{}, "", "", false, err
	}
	if host == "" {
		return "", ssh.Options{}, "", "", false, fmt.Errorf("host is required")
	}
	return host, options, agentBinary, acmeEmail, setupSSHKey, nil
}

// parseInstallFlags parses install/init flags without requiring a host, so the
// interactive wizard can prompt for anything the operator omitted.
func parseInstallFlags(args []string) (string, ssh.Options, string, string, bool, error) {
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
	return host, options, agentBinary, acmeEmail, setupSSHKey, nil
}

func parseServerInfoArgs(args []string) (string, ssh.Options, error) {
	host, options, _, _, _, err := parseServerInstallArgs(args)
	return host, options, err
}

// parseSSHFlags extracts the common SSH connection flags shared by deploy and
// every target command, returning the parsed options and the remaining
// positional arguments (typically the target name).
func parseSSHFlags(args []string) (ssh.Options, []string, error) {
	options := ssh.Options{}
	positionals := []string{}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch arg {
		case "--identity-file":
			i++
			if i >= len(args) {
				return ssh.Options{}, nil, fmt.Errorf("--identity-file requires a path")
			}
			options.IdentityFile = args[i]
		case "--ssh-user":
			i++
			if i >= len(args) {
				return ssh.Options{}, nil, fmt.Errorf("--ssh-user requires a user")
			}
			options.User = args[i]
		case "--ssh-port":
			i++
			if i >= len(args) {
				return ssh.Options{}, nil, fmt.Errorf("--ssh-port requires a port")
			}
			port, err := strconv.Atoi(args[i])
			if err != nil || port < 1 || port > 65535 {
				return ssh.Options{}, nil, fmt.Errorf("--ssh-port must be between 1 and 65535")
			}
			options.Port = port
		case "--forward-agent":
			options.ForwardAgent = true
		case "--ask-pass":
			options.AskPass = true
		default:
			if strings.HasPrefix(arg, "-") {
				return ssh.Options{}, nil, fmt.Errorf("unknown option %q", arg)
			}
			positionals = append(positionals, arg)
		}
	}
	return options, positionals, nil
}

// applyPlanToOptions fills connection details from the resolved plan when they
// were not supplied on the command line, so flags win over config.
func applyPlanToOptions(options ssh.Options, plan config.Plan) ssh.Options {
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
	return options
}

func runDeploy(args []string, stdout io.Writer) error {
	options, positionals, err := parseSSHFlags(args)
	if err != nil {
		return err
	}
	if len(positionals) > 1 {
		return fmt.Errorf("expected at most one target")
	}
	targetName := "production"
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

	options = applyPlanToOptions(options, plan)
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
	options, positionals, err := parseSSHFlags(args)
	if err != nil {
		return err
	}
	if len(positionals) != 1 {
		return fmt.Errorf("usage: fd %s <target> [--ssh-user U] [--ssh-port N] [--identity-file F] [--ask-pass]", command)
	}
	cfg, err := config.LoadProject("fast-deploy.yaml")
	if err != nil {
		return err
	}
	plan, err := cfg.Plan(positionals[0])
	if err != nil {
		return err
	}
	options = applyPlanToOptions(options, plan)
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
	return plan, applyPlanToOptions(ssh.Options{}, plan), nil
}

func invokeAgent(stdout io.Writer, options ssh.Options, req agent.Request) error {
	if err := ensurePassword(&options); err != nil {
		return err
	}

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

// readPassword reads a secret from the controlling terminal with echo
// disabled. It is a package variable so tests can substitute a fake reader.
var readPassword = func(label string) (string, error) {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return "", fmt.Errorf("password auth needs an interactive terminal: %w", err)
	}
	defer tty.Close()

	fmt.Fprintf(tty, "%s: ", label)
	off := exec.Command("stty", "-echo")
	off.Stdin = tty
	echoDisabled := off.Run() == nil
	if echoDisabled {
		defer func() {
			on := exec.Command("stty", "echo")
			on.Stdin = tty
			_ = on.Run()
			fmt.Fprintln(tty)
		}()
	}

	line, err := bufio.NewReader(tty).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// ensurePassword prompts once for an SSH password when the operator requested
// password auth, then reuses it for every subsequent connection in the flow.
func ensurePassword(options *ssh.Options) error {
	if !options.AskPass || options.Password != "" {
		return nil
	}
	password, err := readPassword(fmt.Sprintf("Password for %s", destinationLabel(*options)))
	if err != nil {
		return err
	}
	if password == "" {
		return fmt.Errorf("password is required for --ask-pass")
	}
	options.Password = password
	return nil
}

func destinationLabel(options ssh.Options) string {
	if options.User != "" && !strings.Contains(options.Host, "@") {
		return options.User + "@" + options.Host
	}
	return options.Host
}

func promptOptional(reader *bufio.Reader, stdout io.Writer, label string) (string, error) {
	fmt.Fprintf(stdout, "%s: ", label)
	value, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimSpace(value), nil
}

func promptYesNo(reader *bufio.Reader, stdout io.Writer, label string, def bool) (bool, error) {
	suffix := " [y/N]"
	if def {
		suffix = " [Y/n]"
	}
	fmt.Fprintf(stdout, "%s%s: ", label, suffix)
	value, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "y", "yes":
		return true, nil
	case "n", "no":
		return false, nil
	default:
		return def, nil
	}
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
  fd server init <host-or-server>     # interactive server setup wizard
  fd server info <host-or-server>
  fd server install <host>
  fd server git-key create <host-or-server> --app <app>
  fd server git-key show <host-or-server> --app <app>
  fd server git-test <host-or-server> --app <app>

Target commands (deploy, status, logs, restart, stop, list) accept:
  --ssh-user <user>  --ssh-port <port>  --identity-file <path>
  --ask-pass         (prompt once for a password, reused per command)
  --forward-agent

`)
}

func printServerHelp(stdout io.Writer) {
	fmt.Fprint(stdout, `FastDeploy server commands

Usage:
  fd server init <host-or-server>     # interactive wizard: prompts for auth,
                                      # installs the runtime, optionally sets up
                                      # an SSH key and the Git deploy key
  fd server info <host-or-server>
  fd server install <host> [--ask-pass] [--setup-ssh-key] [--ssh-user U]
                           [--ssh-port N] [--identity-file F] [--acme-email E]
  fd server git-key create <host-or-server> --app <app>
  fd server git-key show <host-or-server> --app <app>
  fd server git-test <host-or-server> --app <app>

`)
}
