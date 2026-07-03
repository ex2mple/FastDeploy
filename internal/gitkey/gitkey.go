package gitkey

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/ex2mple/FastDeploy/internal/config"
	"github.com/ex2mple/FastDeploy/internal/deploy"
	"github.com/ex2mple/FastDeploy/internal/gitssh"
)

type Store struct {
	Root   string
	Runner deploy.CommandRunner
}

func (s Store) root() string {
	if s.Root == "" {
		return config.DefaultServerRoot
	}
	return s.Root
}

func (s Store) runner() deploy.CommandRunner {
	if s.Runner == nil {
		return deploy.OSRunner{}
	}
	return s.Runner
}

func (s Store) Create(ctx context.Context, app string) (string, error) {
	if app == "" {
		return "", fmt.Errorf("app is required")
	}
	dir := s.keyDir(app)
	privateKey := filepath.Join(dir, "id_ed25519")
	publicKey := privateKey + ".pub"
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if _, err := os.Stat(privateKey); os.IsNotExist(err) {
		if _, err := s.runner().Run(ctx, "", nil, "ssh-keygen", "-t", "ed25519", "-N", "", "-C", "fastdeploy-"+app, "-f", privateKey); err != nil {
			return "", fmt.Errorf("ssh-keygen: %w", err)
		}
		if err := os.Chmod(privateKey, 0o600); err != nil && !os.IsNotExist(err) {
			return "", err
		}
	}
	data, err := os.ReadFile(publicKey)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func (s Store) Show(app string) (string, error) {
	if app == "" {
		return "", fmt.Errorf("app is required")
	}
	data, err := os.ReadFile(filepath.Join(s.keyDir(app), "id_ed25519.pub"))
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func (s Store) Test(ctx context.Context, app, repo string) error {
	if app == "" {
		return fmt.Errorf("app is required")
	}
	if repo == "" {
		return fmt.Errorf("repo is required")
	}
	keyPath := filepath.Join(s.keyDir(app), "id_ed25519")
	if _, err := os.Stat(keyPath); err != nil {
		return err
	}
	env := []string{"GIT_SSH_COMMAND=" + gitssh.Command(keyPath)}
	if _, err := s.runner().Run(ctx, "", env, "git", "ls-remote", repo); err != nil {
		return fmt.Errorf("git ls-remote: %w", err)
	}
	return nil
}

func (s Store) keyDir(app string) string {
	return filepath.Join(s.root(), "secrets", "git", app)
}
