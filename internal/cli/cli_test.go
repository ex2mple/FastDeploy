package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeployRejectsUnknownOptionBeforeSSH(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Main([]string{"deploy", "--bad"}, strings.NewReader(""), &stdout, &stderr)
	if code != 1 {
		t.Fatalf("Main() code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), `unknown option "--bad"`) {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestDeployLoadsConfigBeforeSSH(t *testing.T) {
	dir := t.TempDir()
	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd() error = %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("Chdir() error = %v", err)
	}
	defer func() {
		_ = os.Chdir(oldWD)
	}()

	var stdout, stderr bytes.Buffer
	code := Main([]string{"deploy", "production"}, strings.NewReader(""), &stdout, &stderr)
	if code != 1 {
		t.Fatalf("Main() code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "fast-deploy.yaml") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestInfoPrintsNormalizedConfig(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "docker-compose.yml"), "services:\n  web:\n    image: nginx\n")
	writeFile(t, filepath.Join(dir, "fast-deploy.yaml"), `version: "1"
app:
  name: shop
targets:
  production:
    host: my-vps
source:
  type: git
  repo: https://github.com/example/shop.git
compose:
  files:
    - docker-compose.yml
`)

	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd() error = %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("Chdir() error = %v", err)
	}
	defer func() {
		_ = os.Chdir(oldWD)
	}()

	var stdout, stderr bytes.Buffer
	code := Main([]string{"info"}, strings.NewReader(""), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Main() code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Compose project: shop") {
		t.Fatalf("stdout = %q", stdout.String())
	}
	if !strings.Contains(stdout.String(), "Env profile: production") {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestServerInstallRequiresHost(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Main([]string{"server", "install"}, strings.NewReader(""), &stdout, &stderr)
	if code != 1 {
		t.Fatalf("Main() code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "usage: fd server install") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestServerInstallParsesSetupSSHKey(t *testing.T) {
	host, options, agentBinary, acmeEmail, setupSSHKey, err := parseServerInstallArgs([]string{
		"root@example.com",
		"--setup-ssh-key",
		"--identity-file", "/tmp/id_ed25519",
		"--agent-binary", "/tmp/fastdeployd",
		"--acme-email", "ops@example.com",
	})
	if err != nil {
		t.Fatalf("parseServerInstallArgs() error = %v", err)
	}
	if host != "root@example.com" || !setupSSHKey || options.IdentityFile != "/tmp/id_ed25519" || agentBinary != "/tmp/fastdeployd" || acmeEmail != "ops@example.com" {
		t.Fatalf("parsed host=%q options=%#v agent=%q email=%q setup=%v", host, options, agentBinary, acmeEmail, setupSSHKey)
	}
}

func TestServerGitKeyRequiresApp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Main([]string{"server", "git-key", "show", "root@example.com"}, strings.NewReader(""), &stdout, &stderr)
	if code != 1 {
		t.Fatalf("Main() code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "--app is required") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestServerGitTestRequiresRepoWithoutProjectConfig(t *testing.T) {
	dir := t.TempDir()
	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd() error = %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("Chdir() error = %v", err)
	}
	defer func() {
		_ = os.Chdir(oldWD)
	}()

	var stdout, stderr bytes.Buffer
	code := Main([]string{"server", "git-test", "root@example.com", "--app", "shop"}, strings.NewReader(""), &stdout, &stderr)
	if code != 1 {
		t.Fatalf("Main() code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "--repo is required") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
}
