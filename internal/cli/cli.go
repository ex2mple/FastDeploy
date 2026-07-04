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
	"sort"
	"strconv"
	"strings"

	"github.com/ex2mple/FastDeploy/internal/agent"
	"github.com/ex2mple/FastDeploy/internal/config"
	fdserver "github.com/ex2mple/FastDeploy/internal/server"
	"github.com/ex2mple/FastDeploy/internal/ssh"
	"github.com/ex2mple/FastDeploy/internal/version"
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

	errs := newStyler(stderr)
	switch args[0] {
	case "help", "--help", "-h":
		if len(args) > 1 {
			if !printCommandHelp(stdout, args[1]) {
				fmt.Fprintf(stderr, "unknown help topic %q\n\navailable: %s\n", args[1], strings.Join(helpTopics(), ", "))
				return 2
			}
			return 0
		}
		printHelp(stdout)
		return 0
	case "version", "--version":
		fmt.Fprintf(stdout, "fd %s protocol=%d\n", version.Build(), agent.ProtocolVersion)
		return 0
	case "init":
		if err := runInit(args[1:], stdin, stdout); err != nil {
			fmt.Fprintln(stderr, errs.fail(fmt.Sprintf("fd init: %v", err)))
			return 1
		}
		return 0
	case "info":
		if err := runInfo(stdout); err != nil {
			fmt.Fprintln(stderr, errs.fail(fmt.Sprintf("fd info: %v", err)))
			return 1
		}
		return 0
	case "deploy":
		if err := runDeploy(args[1:], stdout); err != nil {
			fmt.Fprintln(stderr, errs.fail(fmt.Sprintf("fd deploy: %v", err)))
			return 1
		}
		return 0
	case "list", "status", "logs", "restart", "stop":
		if err := runPlanCommand(args[0], args[1:], stdout); err != nil {
			fmt.Fprintln(stderr, errs.fail(fmt.Sprintf("fd %s: %v", args[0], err)))
			return 1
		}
		return 0
	case "env":
		if err := runEnv(args[1:], stdout); err != nil {
			fmt.Fprintln(stderr, errs.fail(fmt.Sprintf("fd env: %v", err)))
			return 1
		}
		return 0
	case "secret":
		if err := runSecret(args[1:], stdin, stdout); err != nil {
			fmt.Fprintln(stderr, errs.fail(fmt.Sprintf("fd secret: %v", err)))
			return 1
		}
		return 0
	case "server":
		if err := runServer(args[1:], stdin, stdout); err != nil {
			fmt.Fprintln(stderr, errs.fail(fmt.Sprintf("fd server: %v", err)))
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
		output, err := runInstall(options, agentBinary, acmeEmail, setupSSHKey, stdout)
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
		newStyler(stdout).stepf(stdout, "server info: connecting to %s", destinationLabel(options))
		output, err := (ssh.Client{Options: options, Stderr: stdout}).Run(context.Background(), []string{"sh", "-lc", "fastdeployd version && docker compose -p fastdeploy-traefik -f /var/lib/fast-deploy/traefik/docker-compose.yml ps"}, nil)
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
	if command != "create" {
		return invokeAgent(stdout, options, agent.Request{Command: agentCommand, Git: &git})
	}
	if git.Repo == "" {
		if cfg, err := config.LoadProject(config.DefaultConfigFilename); err == nil && cfg.App.Name == git.App {
			git.Repo = cfg.Source.Repo
		}
	}

	resp, err := invokeAgentResponseWithTrace(options, agent.Request{Command: agentCommand, Git: &git}, stdout)
	if err != nil {
		return err
	}
	if !resp.OK {
		return errors.New(resp.Error)
	}
	printGitDeployKeyInstructions(stdout, host, git, strings.TrimSpace(resp.Message))
	return nil
}

func runServerGitTest(args []string, stdout io.Writer) error {
	host, options, git, err := parseServerGitArgs(args, true)
	if err != nil {
		return err
	}
	options.Host = host
	resp, err := invokeAgentResponseWithTrace(options, agent.Request{Command: "git-test", Git: &git}, stdout)
	if err != nil {
		return err
	}
	if !resp.OK {
		return fmt.Errorf("%s\n\n%s", resp.Error, gitAccessFailureHelp(host, git))
	}
	fmt.Fprintf(stdout, "Git access verified for %s.\n", git.App)
	if target := deployTargetForHost(host); target != "" {
		fmt.Fprintf(stdout, "Next: run `fd deploy %s`.\n", target)
	} else {
		fmt.Fprintln(stdout, "Next: run `fd deploy <target>` from the project directory.")
	}
	return nil
}

// deployTargetForHost reports the first target in the local fast-deploy.yaml
// whose host matches, so git-test output can suggest the exact next command.
// Empty when there is no local config or no target points at the host.
func deployTargetForHost(host string) string {
	if i := strings.LastIndex(host, "@"); i >= 0 {
		host = host[i+1:]
	}
	cfg, err := config.LoadProject(config.DefaultConfigFilename)
	if err != nil {
		return ""
	}
	for _, name := range cfg.TargetNames() {
		plan, err := cfg.Plan(name)
		if err != nil {
			continue
		}
		if plan.Target.Host == host {
			return name
		}
	}
	return ""
}

// runInstall performs the lower-level server bootstrap. It is a package
// variable so the wizard's flow can be unit-tested without a live SSH server.
var runInstall = func(options ssh.Options, agentBinary, acmeEmail string, setupSSHKey bool, trace io.Writer) (string, error) {
	installOptions, err := buildServerInstallOptions(options, agentBinary, acmeEmail, setupSSHKey, trace)
	if err != nil {
		return "", err
	}
	return fdserver.Install(context.Background(), installOptions)
}

func buildServerInstallOptions(options ssh.Options, agentBinary, acmeEmail string, setupSSHKey bool, trace io.Writer) (fdserver.InstallOptions, error) {
	setupPublicKey := ""
	verifyIdentityFile := ""
	if setupSSHKey {
		identityFile, publicKey, err := fdserver.PrepareSetupKey(options.Host, options.IdentityFile)
		if err != nil {
			return fdserver.InstallOptions{}, err
		}
		setupPublicKey = publicKey
		verifyIdentityFile = identityFile
	}
	return fdserver.InstallOptions{
		SSH:                options,
		AgentBinary:        agentBinary,
		ACMEEmail:          acmeEmail,
		SetupPublicKey:     setupPublicKey,
		VerifyIdentityFile: verifyIdentityFile,
		Trace:              trace,
		Dim:                newStyler(trace).dim,
		Step:               newStyler(trace).step,
	}, nil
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
	st := newStyler(stdout)

	fmt.Fprintln(stdout, st.heading("FastDeploy server setup wizard"))

	if host == "" {
		fmt.Fprintln(stdout, st.note("The server's SSH address, e.g. root@203.0.113.4 or a Host alias from ~/.ssh/config."))
		host, err = prompt(reader, stdout, "Server SSH host or alias")
		if err != nil {
			return err
		}
	}
	options.Host = host

	if options.User == "" && !strings.Contains(host, "@") {
		fmt.Fprintln(stdout, st.note("The Linux user to log in as; fresh servers usually accept only root."))
		user, err := promptOptional(reader, stdout, "SSH user (blank for root)")
		if err != nil {
			return err
		}
		if user == "" {
			user = "root"
		}
		options.User = user
	}
	if options.Port == 0 {
		fmt.Fprintln(stdout, st.note("The SSH port to connect on; blank uses the standard port 22."))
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
		fmt.Fprintln(stdout, st.note("Password auth is used only for this first connection; a key is installed next."))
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
		fmt.Fprintln(stdout, st.note("Installs your public key on the server so future connections need no password."))
		setupSSHKey, err = promptYesNo(reader, stdout, "Install an SSH key for passwordless access from now on?", options.AskPass)
		if err != nil {
			return err
		}
	}

	if acmeEmail == "" {
		fmt.Fprintln(stdout, st.note("Let's Encrypt uses this address for certificate expiry notices; blank skips it."))
		acmeEmail, err = promptOptional(reader, stdout, "Email for Let's Encrypt TLS (blank to skip)")
		if err != nil {
			return err
		}
	}

	fmt.Fprintln(stdout)
	fmt.Fprintln(stdout, st.step("Installing the FastDeploy runtime"))
	fmt.Fprintln(stdout, st.note("Installs Docker (runs your app in containers), Traefik (routes web traffic and issues HTTPS certificates)"))
	fmt.Fprintln(stdout, st.note("and the FastDeploy agent. Takes a few minutes on a fresh server."))
	output, err := runInstall(options, agentBinary, acmeEmail, setupSSHKey, stdout)
	var hostKeyChanged *ssh.HostKeyChangedError
	if errors.As(err, &hostKeyChanged) {
		writeInstallOutput(stdout, output)
		options.AcceptNewHostKey, err = wizardHandleHostKeyChange(reader, stdout, hostKeyChanged)
		if err != nil {
			return err
		}
		output, err = runInstall(options, agentBinary, acmeEmail, setupSSHKey, stdout)
	}
	writeInstallOutput(stdout, output)
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, st.ok("Server is ready"))

	cfg, cfgErr := config.LoadProject(config.DefaultConfigFilename)
	if cfgErr != nil {
		fmt.Fprintln(stdout, "\nNext: run `fd init` to create a project, then `fd deploy <target>`.")
		return nil
	}
	return wizardProjectFollowUp(reader, stdout, cfg, options)
}

// forgetHostKey removes a stale known_hosts entry. It is a package variable so
// wizard tests can observe the removal without touching the user's known_hosts.
var forgetHostKey = ssh.ForgetHost

// wizardHandleHostKeyChange explains a host key mismatch (typical after a
// server reinstall, but also the symptom of an intercepted connection) and asks
// the operator whether to drop the old key and reconnect. It returns true when
// the retry may trust the server's new key; declining keeps the mismatch error
// so the wizard fails safely.
func wizardHandleHostKeyChange(reader *bufio.Reader, stdout io.Writer, changed *ssh.HostKeyChangedError) (bool, error) {
	st := newStyler(stdout)
	fmt.Fprintln(stdout)
	fmt.Fprintln(stdout, st.fail(fmt.Sprintf("The server at %s presented a different host key than the one saved in known_hosts.", changed.Host)))
	fmt.Fprintln(stdout, st.note("If you reinstalled or replaced the server, this is expected and safe to fix."))
	fmt.Fprintln(stdout, st.note("If you did not, someone may be intercepting the connection — answer No and investigate."))
	if changed.Fingerprint != "" {
		fmt.Fprintln(stdout, st.note("New host key fingerprint: "+changed.Fingerprint))
	}
	removeOld, err := promptYesNo(reader, stdout, "Remove the old key and reconnect?", false)
	if err != nil {
		return false, err
	}
	if !removeOld {
		return false, changed
	}
	if err := forgetHostKey(changed.Host, changed.Port); err != nil {
		return false, err
	}
	return true, nil
}

// wizardProjectFollowUp runs the in-project portion of the wizard: it notes
// which target maps to this server and, for private repositories, creates and
// verifies a server-side Git deploy key.
func wizardProjectFollowUp(reader *bufio.Reader, stdout io.Writer, cfg *config.Config, options ssh.Options) error {
	app := cfg.App.Name
	st := newStyler(stdout)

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
	fmt.Fprintln(stdout, st.note("A private repo needs a server-side deploy key so the server can clone it."))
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
		fmt.Fprintf(stdout, "Next: point targets.<name>.host at %s in fast-deploy.yaml, then run `fd deploy <name>`.\n", options.Host)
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
	response, err := invokeAgentResponseWithTrace(options, agent.Request{Command: "deploy", Plan: &plan}, stdout)
	if err != nil {
		return err
	}
	if !response.OK {
		return errors.New(response.Error)
	}
	if response.Message != "" {
		fmt.Fprintln(stdout, newStyler(stdout).ok(response.Message))
	}
	printRouteURLs(stdout, plan.Routes)
	return nil
}

// printRouteURLs prints the public URL of each configured route so the
// operator can open the deployed app right away.
func printRouteURLs(w io.Writer, routes []config.NormalizedRoute) {
	first := true
	for _, route := range routes {
		if route.Host == "" {
			continue
		}
		if first {
			fmt.Fprintln(w)
			first = false
		}
		fmt.Fprintf(w, "  App is live at: %s\n", routeURL(route))
	}
}

func routeURL(route config.NormalizedRoute) string {
	scheme := "http"
	if route.TLS.Enabled {
		scheme = "https"
	}
	path := route.PathPrefix
	if path == "/" {
		path = ""
	}
	return scheme + "://" + route.Host + path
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
	response, err := invokeAgentResponseWithTrace(options, req, stdout)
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

func invokeAgentResponse(options ssh.Options, req agent.Request) (agent.Response, error) {
	return invokeAgentResponseWithTrace(options, req, nil)
}

func invokeAgentResponseWithTrace(options ssh.Options, req agent.Request, trace io.Writer) (agent.Response, error) {
	if err := ensurePassword(&options); err != nil {
		return agent.Response{}, err
	}

	var request bytes.Buffer
	if err := agent.EncodeRequest(&request, req); err != nil {
		return agent.Response{}, err
	}

	var stderr io.Writer
	var progress *collapsingWriter
	if trace != nil {
		newStyler(trace).stepf(trace, "%s: connecting to %s", req.Command, destinationLabel(options))
		progress = newCollapsingWriter(trace)
		stderr = progress
	}
	output, err := (ssh.Client{Options: options, Stderr: stderr}).Run(context.Background(), []string{"fastdeployd"}, request.Bytes())
	response, err := decodeAgentResponse(output, err)
	if progress != nil {
		progress.finish()
		if err != nil || !response.OK {
			progress.replayOnFailure()
		}
	}
	return response, err
}

func decodeAgentResponse(output []byte, runErr error) (agent.Response, error) {
	response, decodeErr := agent.DecodeResponse(bytes.NewReader(output))
	if decodeErr == nil {
		return response, nil
	}
	if runErr != nil {
		return agent.Response{}, runErr
	}
	return agent.Response{}, decodeErr
}

func printGitDeployKeyInstructions(stdout io.Writer, host string, git agent.GitRequest, publicKey string) {
	fmt.Fprintf(stdout, "Server-side Git deploy key created for app %q on %s.\n\n", git.App, host)
	fmt.Fprintln(stdout, "Add this public key to the repository as a Deploy key:")
	fmt.Fprintln(stdout)
	fmt.Fprintln(stdout, publicKey)
	fmt.Fprintln(stdout)
	if url := gitDeployKeySettingsURL(git.Repo); url != "" {
		fmt.Fprintf(stdout, "GitHub shortcut: %s\n", url)
	} else {
		fmt.Fprintln(stdout, "GitHub: open the repository, then Settings -> Deploy keys -> Add deploy key.")
	}
	fmt.Fprintln(stdout, "Use read-only access unless this server must push to the repository.")
	fmt.Fprintln(stdout)
	fmt.Fprintln(stdout, "Then verify access:")
	if git.Repo != "" {
		fmt.Fprintf(stdout, "  fd server git-test %s --app %s --repo %s\n", host, git.App, git.Repo)
	} else {
		fmt.Fprintf(stdout, "  fd server git-test %s --app %s --repo <git-url>\n", host, git.App)
	}
}

func gitAccessFailureHelp(host string, git agent.GitRequest) string {
	var builder strings.Builder
	fmt.Fprintln(&builder, "Git access is not verified yet.")
	fmt.Fprintln(&builder, "Check these items:")
	fmt.Fprintf(&builder, "- Add the public key from `fd server git-key show %s --app %s` to the repository Deploy keys.\n", host, git.App)
	fmt.Fprintf(&builder, "- Confirm the repo URL is correct: %s\n", git.Repo)
	fmt.Fprintln(&builder, "- For GitHub, use repository Settings -> Deploy keys -> Add deploy key.")
	if url := gitDeployKeySettingsURL(git.Repo); url != "" {
		fmt.Fprintf(&builder, "- GitHub shortcut: %s\n", url)
	}
	fmt.Fprintf(&builder, "- The private key on the server is %s.\n", filepath.Join(config.DefaultServerRoot, "secrets", "git", git.App, "id_ed25519"))
	fmt.Fprintf(&builder, "After fixing access, rerun: fd server git-test %s --app %s --repo %s", host, git.App, git.Repo)
	return builder.String()
}

func gitDeployKeySettingsURL(repo string) string {
	repo = strings.TrimSpace(repo)
	repo = strings.TrimSuffix(repo, ".git")
	switch {
	case strings.HasPrefix(repo, "git@github.com:"):
		path := strings.TrimPrefix(repo, "git@github.com:")
		if strings.Count(path, "/") == 1 {
			return "https://github.com/" + path + "/settings/keys"
		}
	case strings.HasPrefix(repo, "ssh://git@github.com/"):
		path := strings.TrimPrefix(repo, "ssh://git@github.com/")
		if strings.Count(path, "/") == 1 {
			return "https://github.com/" + path + "/settings/keys"
		}
	case strings.HasPrefix(repo, "https://github.com/"):
		path := strings.TrimPrefix(repo, "https://github.com/")
		if strings.Count(path, "/") == 1 {
			return "https://github.com/" + path + "/settings/keys"
		}
	}
	return ""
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

func runInit(args []string, stdin io.Reader, stdout io.Writer) error {
	options, err := parseInitArgs(args)
	if err != nil {
		return err
	}

	path := "fast-deploy.yaml"
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s already exists", path)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if options.Template != "" {
		if err := ensureTemplateFilesCanBeWritten(frontendTemplateFiles(options.Template)); err != nil {
			return err
		}
	}

	reader := bufio.NewReader(stdin)
	st := newStyler(stdout)

	fmt.Fprintln(stdout, st.note("Short name for this app. Used in server paths and Docker project names."))
	appName, err := prompt(reader, stdout, "App name")
	if err != nil {
		return err
	}
	normalized, err := normalizeInitAppName(appName)
	if err != nil {
		return err
	}
	if normalized != strings.TrimSpace(appName) {
		fmt.Fprintf(stdout, "Using app name %q (lowercase letters, digits, '.', '_', '-' only)\n", normalized)
	}
	appName = normalized

	fmt.Fprintln(stdout, st.note("Where to deploy: root@<server-ip>, user@host, or an alias from ~/.ssh/config."))
	host, err := promptValidated(reader, stdout, "Production SSH host", forbidYAMLSpecialChars)
	if err != nil {
		return err
	}

	fmt.Fprintln(stdout, st.note("The repo the server will pull your code from, e.g. git@github.com:you/app.git."))
	repo, err := prompt(reader, stdout, "Git repository URL")
	if err != nil {
		return err
	}

	detectedCompose, composeDetected := config.DetectComposeFile(".")
	composeFile := "docker-compose.yml"
	service := "web"
	port := ""
	if options.Template == "" {
		composeDefault := "docker-compose.yml"
		if composeDetected {
			composeDefault = detectedCompose
		}
		fmt.Fprintln(stdout, st.note("Your existing Docker Compose file. Press Enter to accept the detected one."))
		composeFile, err = promptValidatedDefault(reader, stdout, "Compose file", composeDefault, forbidYAMLSpecialChars)
		if err != nil {
			return err
		}
		if info, statErr := os.Stat(composeFile); statErr != nil || info.IsDir() {
			fmt.Fprintf(stdout, "Warning: %s not found in the current directory; fd will still write it to fast-deploy.yaml.\n", composeFile)
		}

		fmt.Fprintln(stdout, st.note("The service in your compose file that serves HTTP (its key under services:)."))
		service, err = promptValidated(reader, stdout, "HTTP service name", forbidYAMLSpecialChars)
		if err != nil {
			return err
		}

		fmt.Fprintln(stdout, st.note("The container port that service listens on (not a public port)."))
		port, err = promptValidatedPort(reader, stdout, "HTTP service port", "3000")
		if err != nil {
			return err
		}
	} else {
		port = "80"
	}

	fmt.Fprintln(stdout, st.note("The domain users will open, e.g. app.example.com. Point its DNS A record at your server. HTTPS via Let's Encrypt is automatic."))
	domain, err := promptValidated(reader, stdout, "Public domain", forbidYAMLSpecialChars)
	if err != nil {
		return err
	}

	composeBlock := ""
	switch {
	case options.Template != "":
		composeBlock = "\ncompose:\n  build: true\n  pull: never\n"
	default:
		if !composeDetected || detectedCompose != composeFile {
			composeBlock = fmt.Sprintf("\ncompose:\n  files:\n    - %s\n", composeFile)
		}
	}

	content := fmt.Sprintf(`version: "1"

app:
  name: %s

targets:
  production:
    host: %s

source:
  type: git
  repo: %s
%s
routes:
  - host: %s
    service: %s
    port: %s
`, appName, host, repo, composeBlock, domain, service, port)

	if options.Template != "" {
		if err := writeFrontendTemplate(options.Template); err != nil {
			return err
		}
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return err
	}
	if options.Template != "" {
		paths := make([]string, 0, len(frontendTemplateFiles(options.Template)))
		for _, file := range frontendTemplateFiles(options.Template) {
			paths = append(paths, file.Path)
		}
		fmt.Fprintf(stdout, "Wrote %s\n", strings.Join(paths, ", "))
	}
	fmt.Fprintln(stdout, st.ok(fmt.Sprintf("Wrote %s", filepath.Clean(path))))
	fmt.Fprintln(stdout)
	fmt.Fprintln(stdout, st.heading("Next steps"))
	fmt.Fprintf(stdout, "  1. %s   %s\n", "fd server init "+host, st.dim("— prepare the server (Docker, HTTPS proxy, agent)"))
	fmt.Fprintf(stdout, "  2. %s        %s\n", "fd deploy production", st.dim("— deploy your app"))
	return nil
}

// promptValidated prompts repeatedly until the entered value passes validate,
// printing the validation error and re-asking on failure. It is used for
// fields that are interpolated into generated YAML, where certain characters
// would otherwise silently corrupt fast-deploy.yaml.
func promptValidated(reader *bufio.Reader, stdout io.Writer, label string, validate func(label, value string) error) (string, error) {
	for {
		value, err := prompt(reader, stdout, label)
		if err != nil {
			return "", err
		}
		if verr := validate(label, value); verr != nil {
			fmt.Fprintln(stdout, verr)
			continue
		}
		return value, nil
	}
}

// forbidYAMLSpecialChars rejects values containing ':' or '#', which have
// special meaning in YAML plain scalars and would otherwise be written
// unescaped into fast-deploy.yaml.
func forbidYAMLSpecialChars(label, value string) error {
	if strings.ContainsAny(value, ":#") {
		return fmt.Errorf("%s must not contain ':' or '#'; please re-enter it", label)
	}
	return nil
}

// promptValidatedDefault behaves like promptDefault but re-prompts until the
// entered value passes validate, printing the validation error and
// re-asking on failure. It is used for fields that are interpolated into
// generated YAML, where certain characters would otherwise silently
// corrupt fast-deploy.yaml.
func promptValidatedDefault(reader *bufio.Reader, stdout io.Writer, label, defaultValue string, validate func(label, value string) error) (string, error) {
	for {
		value, err := promptDefault(reader, stdout, label, defaultValue)
		if err != nil {
			return "", err
		}
		if verr := validate(label, value); verr != nil {
			fmt.Fprintln(stdout, verr)
			continue
		}
		return value, nil
	}
}

// promptValidatedPort behaves like promptDefault but re-prompts until the
// entered value is a valid TCP port number, since it is written unquoted
// into fast-deploy.yaml and read back as an integer.
func promptValidatedPort(reader *bufio.Reader, stdout io.Writer, label, defaultValue string) (string, error) {
	return promptValidatedDefault(reader, stdout, label, defaultValue, func(label, value string) error {
		if n, convErr := strconv.Atoi(value); convErr != nil || n < 1 || n > 65535 {
			return fmt.Errorf("%s must be a whole number between 1 and 65535; please re-enter it", label)
		}
		return nil
	})
}

func normalizeInitAppName(value string) (string, error) {
	var builder strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(value)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '.' {
			builder.WriteRune(r)
			lastDash = false
			continue
		}
		if !lastDash {
			builder.WriteByte('-')
			lastDash = true
		}
	}
	name := strings.Trim(builder.String(), "-._")
	if len(name) > 63 {
		name = strings.Trim(name[:63], "-._")
	}
	if name == "" {
		return "", fmt.Errorf("app name must contain at least one letter or digit")
	}
	return name, nil
}

type initOptions struct {
	Template string
}

func parseInitArgs(args []string) (initOptions, error) {
	var options initOptions
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-template" || arg == "--template":
			if i+1 >= len(args) {
				return initOptions{}, fmt.Errorf("%s requires a value", arg)
			}
			i++
			options.Template = args[i]
		case strings.HasPrefix(arg, "-template="):
			options.Template = strings.TrimPrefix(arg, "-template=")
		case strings.HasPrefix(arg, "--template="):
			options.Template = strings.TrimPrefix(arg, "--template=")
		default:
			return initOptions{}, fmt.Errorf("unknown option %q", arg)
		}
	}
	if options.Template != "" {
		template, err := normalizeFrontendTemplate(options.Template)
		if err != nil {
			return initOptions{}, err
		}
		options.Template = template
	}
	return options, nil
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

var commandHelp = map[string]string{
	"init": `fd init
fd init -template <angular|react|vue>

Creates fast-deploy.yaml in the current directory through a short wizard.
With -template it also scaffolds a production Dockerfile, docker-compose.yml
and nginx config for a static frontend.

You need: an app name, your server's SSH address, the Git repo URL and a domain.
`,
	"deploy": `fd deploy [target]

Deploys the app to a target from fast-deploy.yaml (default: production).
The server pulls your Git repo, generates HTTPS routing for your routes,
and runs docker compose up -d. Nothing is built or uploaded from your laptop.

Before the first deploy, prepare the server once: fd server init <host>.
`,
	"info": `fd info

Shows how FastDeploy understands your fast-deploy.yaml: resolved targets,
compose files, routes and defaults. Read-only, does not connect anywhere.
`,
	"list": `fd list <target>

Lists the containers of this app's Compose project on the target
(docker compose ps for the current app and target).
`,
	"status": `fd status <target>

Shows the running containers of the target (docker compose ps on the server).
`,
	"logs": `fd logs <target>

Prints recent container logs from the target (docker compose logs snapshot).
`,
	"restart": `fd restart <target>

Restarts the app's containers on the target (docker compose restart).
`,
	"stop": `fd stop <target>

Stops the app's containers on the target (docker compose stop). Data volumes
are kept; run fd deploy to start again.
`,
	"env": `fd env push <target> <file>
fd env list <target>

push uploads an env file (KEY=VALUE lines) to the server's secret store for
that target. The values are injected into your services on the next deploy.
Values never go through Git. list shows stored keys (never values).
`,
	"secret": `fd secret set <target> <key>

Sets one secret value for the target (prompted, hidden input). Overrides the
same key from fd env push on deploy.
`,
	"version": `fd version

Prints the fd version and agent protocol number.
`,
	"server": `fd server <subcommand>

Server management. Run fd server help for details.
`,
}

func helpTopics() []string {
	topics := make([]string, 0, len(commandHelp))
	for name := range commandHelp {
		topics = append(topics, name)
	}
	sort.Strings(topics)
	return topics
}

func printCommandHelp(stdout io.Writer, topic string) bool {
	text, ok := commandHelp[topic]
	if !ok {
		return false
	}
	fmt.Fprint(stdout, text)
	return true
}

func printHelp(stdout io.Writer) {
	fmt.Fprint(stdout, `FastDeploy — deploy Docker Compose apps to your own server over SSH.

Quick start:
  fd init                     create fast-deploy.yaml for this project
  fd server init <host>       prepare a fresh server (Docker, HTTPS, agent)
  fd deploy production        deploy

Commands:
  init                 create fast-deploy.yaml (wizard; -template for SPA scaffold)
  deploy [target]      deploy a target (default: production)
  info                 show the resolved local config
  status <target>      show running containers on the server
  logs <target>        show recent container logs
  restart <target>     restart the app's containers
  stop <target>        stop the app's containers
  list <target>        list this app's containers on the target
  env push|list        upload / inspect environment values for a target
  secret set           set a single secret value for a target
  server ...           server setup and info (see: fd server help)
  version              print version
  help [command]       help for a command

SSH options for target commands (deploy, status, logs, restart, stop, list):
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
  fd server git-test <host-or-server> --app <app> [--repo <git-url>]

Git deploy key flow:
  1. Run git-key create and copy the printed public key.
  2. Add it to your Git provider as a repository Deploy key.
  3. Run git-test to verify that the server can read the repo.

`)
}
