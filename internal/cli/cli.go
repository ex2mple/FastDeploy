package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"fastdeploy/internal/config"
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
	case "deploy", "list", "status", "logs", "restart", "stop":
		return notImplemented(stderr, args[0])
	case "env":
		return notImplemented(stderr, "env")
	case "secret":
		return notImplemented(stderr, "secret")
	case "server":
		if len(args) > 1 && args[1] == "help" {
			printServerHelp(stdout)
			return 0
		}
		return notImplemented(stderr, "server")
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n", args[0])
		printHelp(stderr)
		return 2
	}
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
