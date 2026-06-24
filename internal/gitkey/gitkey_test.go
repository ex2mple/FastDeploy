package gitkey

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeRunner struct {
	calls []string
	env   [][]string
}

func (r *fakeRunner) Run(ctx context.Context, dir string, env []string, name string, args ...string) (string, error) {
	r.calls = append(r.calls, name+" "+strings.Join(args, " "))
	r.env = append(r.env, append([]string(nil), env...))
	return "", nil
}

func TestCreateGeneratesKeyAndReturnsPublicKey(t *testing.T) {
	dir := t.TempDir()
	runner := &fakeRunner{}
	store := Store{Root: dir, Runner: runner}
	keyDir := filepath.Join(dir, "secrets", "git", "shop")
	if err := os.MkdirAll(keyDir, 0o700); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(keyDir, "id_ed25519.pub"), []byte("ssh-ed25519 public\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	publicKey, err := store.Create(context.Background(), "shop")
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if publicKey != "ssh-ed25519 public\n" {
		t.Fatalf("publicKey = %q", publicKey)
	}
	if len(runner.calls) != 1 || !strings.Contains(runner.calls[0], "ssh-keygen -t ed25519") {
		t.Fatalf("calls = %#v", runner.calls)
	}
}

func TestShowReadsPublicKey(t *testing.T) {
	dir := t.TempDir()
	keyDir := filepath.Join(dir, "secrets", "git", "shop")
	if err := os.MkdirAll(keyDir, 0o700); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(keyDir, "id_ed25519.pub"), []byte("ssh-ed25519 public\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	got, err := (Store{Root: dir}).Show("shop")
	if err != nil {
		t.Fatalf("Show() error = %v", err)
	}
	if got != "ssh-ed25519 public\n" {
		t.Fatalf("Show() = %q", got)
	}
}

func TestTestUsesDeployKeyForGit(t *testing.T) {
	dir := t.TempDir()
	keyDir := filepath.Join(dir, "secrets", "git", "shop")
	if err := os.MkdirAll(keyDir, 0o700); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(keyDir, "id_ed25519"), []byte("private"), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	runner := &fakeRunner{}

	err := (Store{Root: dir, Runner: runner}).Test(context.Background(), "shop", "git@github.com:example/shop.git")
	if err != nil {
		t.Fatalf("Test() error = %v", err)
	}
	if len(runner.calls) != 1 || runner.calls[0] != "git ls-remote git@github.com:example/shop.git" {
		t.Fatalf("calls = %#v", runner.calls)
	}
	if len(runner.env) != 1 || !strings.Contains(runner.env[0][0], "GIT_SSH_COMMAND=ssh -i ") {
		t.Fatalf("env = %#v", runner.env)
	}
	if !strings.Contains(runner.env[0][0], "StrictHostKeyChecking=accept-new") {
		t.Fatalf("env missing host key policy: %#v", runner.env)
	}
	if !strings.Contains(runner.env[0][0], filepath.Join(keyDir, "known_hosts")) {
		t.Fatalf("env missing app known_hosts file: %#v", runner.env)
	}
}
