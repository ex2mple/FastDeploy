package cli

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ex2mple/FastDeploy/internal/ssh"
)

func TestAskPassHelperPrintsPasswordAndExits(t *testing.T) {
	t.Setenv(ssh.AskPassEnv, "1")
	t.Setenv(ssh.AskPassValueEnv, "s3cr3t")

	var stdout, stderr bytes.Buffer
	// ssh invokes the helper with the prompt text as an argument; it must be
	// ignored and the password printed regardless.
	code := Main([]string{"Password for root@host:"}, strings.NewReader(""), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Main() code = %d, stderr = %q", code, stderr.String())
	}
	if strings.TrimSpace(stdout.String()) != "s3cr3t" {
		t.Fatalf("stdout = %q, want the password", stdout.String())
	}
}

func TestEnsurePasswordPromptsOnce(t *testing.T) {
	calls := 0
	restore := readPassword
	readPassword = func(string) (string, error) {
		calls++
		return "from-prompt", nil
	}
	defer func() { readPassword = restore }()

	options := ssh.Options{Host: "vps", AskPass: true}
	if err := ensurePassword(&options); err != nil {
		t.Fatalf("ensurePassword() error = %v", err)
	}
	if err := ensurePassword(&options); err != nil {
		t.Fatalf("ensurePassword() second call error = %v", err)
	}
	if calls != 1 {
		t.Fatalf("readPassword called %d times, want 1 (password must be reused)", calls)
	}
	if options.Password != "from-prompt" {
		t.Fatalf("options.Password = %q, want from-prompt", options.Password)
	}
}

func TestEnsurePasswordNoopWithoutAskPass(t *testing.T) {
	readPassword = func(string) (string, error) {
		t.Fatalf("readPassword must not be called when AskPass is false")
		return "", nil
	}
	defer func() {
		readPassword = func(label string) (string, error) { return "", nil }
	}()
	options := ssh.Options{Host: "vps"}
	if err := ensurePassword(&options); err != nil {
		t.Fatalf("ensurePassword() error = %v", err)
	}
	if options.Password != "" {
		t.Fatalf("options.Password = %q, want empty", options.Password)
	}
}

func TestServerInitWizardPasswordAndPublicRepo(t *testing.T) {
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
	chdir(t, dir)

	// Capture what the wizard would install instead of opening SSH.
	var captured ssh.Options
	var capturedSetupKey bool
	var capturedACME string
	restoreInstall := runInstall
	runInstall = func(options ssh.Options, agentBinary, acmeEmail string, setupSSHKey bool, trace io.Writer) (string, error) {
		captured = options
		capturedSetupKey = setupSSHKey
		capturedACME = acmeEmail
		return "FastDeploy server install complete\n", nil
	}
	defer func() { runInstall = restoreInstall }()

	restorePass := readPassword
	readPassword = func(string) (string, error) { return "vps-pass", nil }
	defer func() { readPassword = restorePass }()

	// Answers: SSH user (blank), SSH port (blank), use password? (y),
	// install ssh key? (blank -> default yes since password auth), ACME email
	// (blank), repo private? (blank -> default no for https repo).
	stdin := strings.NewReader(strings.Join([]string{"", "", "y", "", "", ""}, "\n") + "\n")
	var stdout, stderr bytes.Buffer
	code := Main([]string{"server", "init", "my-vps"}, stdin, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Main() code = %d, stderr = %q", code, stderr.String())
	}

	if captured.Host != "my-vps" {
		t.Fatalf("install host = %q, want my-vps", captured.Host)
	}
	if !captured.AskPass || captured.Password != "vps-pass" {
		t.Fatalf("install options = %#v, want password auth with vps-pass", captured)
	}
	if !capturedSetupKey {
		t.Fatalf("setup ssh key should default to yes after password auth")
	}
	if capturedACME != "" {
		t.Fatalf("acme email = %q, want empty", capturedACME)
	}
	out := stdout.String()
	if !strings.Contains(out, "Target \"production\" is configured for this server.") {
		t.Fatalf("stdout missing target match: %q", out)
	}
	if !strings.Contains(out, "Public repository: no deploy key needed.") {
		t.Fatalf("stdout missing public-repo branch: %q", out)
	}
	if !strings.Contains(out, "fd deploy production") {
		t.Fatalf("stdout missing next command: %q", out)
	}
}

func TestServerInitWizardNoProjectPrintsInitHint(t *testing.T) {
	chdir(t, t.TempDir())

	restoreInstall := runInstall
	runInstall = func(ssh.Options, string, string, bool, io.Writer) (string, error) {
		return "", nil
	}
	defer func() { runInstall = restoreInstall }()

	// host (blank-not-allowed handled by prompt), so provide as arg.
	// Answers: ssh user, port, use password? (n), install key? (n), acme email.
	stdin := strings.NewReader(strings.Join([]string{"", "", "n", "n", ""}, "\n") + "\n")
	var stdout, stderr bytes.Buffer
	code := Main([]string{"server", "init", "fresh-host"}, stdin, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Main() code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "fd init") {
		t.Fatalf("stdout missing init hint: %q", stdout.String())
	}
}

func TestServerInitWizardDefaultsUserToRoot(t *testing.T) {
	chdir(t, t.TempDir())

	var captured ssh.Options
	restoreInstall := runInstall
	runInstall = func(options ssh.Options, agentBinary, acmeEmail string, setupSSHKey bool, trace io.Writer) (string, error) {
		captured = options
		return "", nil
	}
	defer func() { runInstall = restoreInstall }()

	// Answers: ssh user (blank -> root), port, use password? (n), install key?
	// (n), acme email.
	stdin := strings.NewReader(strings.Join([]string{"", "", "n", "n", ""}, "\n") + "\n")
	var stdout, stderr bytes.Buffer
	code := Main([]string{"server", "init", "203.0.113.10"}, stdin, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Main() code = %d, stderr = %q", code, stderr.String())
	}
	if captured.User != "root" {
		t.Fatalf("user = %q, want root when left blank", captured.User)
	}
}

func TestServerInitWizardKeepsExplicitUserInHost(t *testing.T) {
	chdir(t, t.TempDir())

	var captured ssh.Options
	restoreInstall := runInstall
	runInstall = func(options ssh.Options, agentBinary, acmeEmail string, setupSSHKey bool, trace io.Writer) (string, error) {
		captured = options
		return "", nil
	}
	defer func() { runInstall = restoreInstall }()

	// host already carries deploy@ — the wizard must not ask for a user or
	// override it with root.
	stdin := strings.NewReader(strings.Join([]string{"", "n", "n", ""}, "\n") + "\n")
	var stdout, stderr bytes.Buffer
	code := Main([]string{"server", "init", "deploy@203.0.113.10"}, stdin, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Main() code = %d, stderr = %q", code, stderr.String())
	}
	if captured.User != "" || captured.Host != "deploy@203.0.113.10" {
		t.Fatalf("options = %#v, want untouched deploy@203.0.113.10", captured)
	}
}

func TestServerInitWizardOffersHostKeyRemovalAndRetries(t *testing.T) {
	chdir(t, t.TempDir())

	var installCalls []ssh.Options
	restoreInstall := runInstall
	runInstall = func(options ssh.Options, agentBinary, acmeEmail string, setupSSHKey bool, trace io.Writer) (string, error) {
		installCalls = append(installCalls, options)
		if len(installCalls) == 1 {
			return "", &ssh.HostKeyChangedError{
				Host:        "fresh-host",
				Fingerprint: "SHA256:j+sZs2PC8LRArO6Y21W0tminsP+mz6o7jZSQOeShLlE",
			}
		}
		return "", nil
	}
	defer func() { runInstall = restoreInstall }()

	var forgotten []string
	restoreForget := forgetHostKey
	forgetHostKey = func(host string, port int) error {
		forgotten = append(forgotten, fmt.Sprintf("%s:%d", host, port))
		return nil
	}
	defer func() { forgetHostKey = restoreForget }()

	// Answers: ssh user, port, use password? (n), install key? (n), acme email,
	// remove old host key and reconnect? (y).
	stdin := strings.NewReader(strings.Join([]string{"", "", "n", "n", "", "y"}, "\n") + "\n")
	var stdout, stderr bytes.Buffer
	code := Main([]string{"server", "init", "fresh-host"}, stdin, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Main() code = %d, stderr = %q", code, stderr.String())
	}

	if len(installCalls) != 2 {
		t.Fatalf("install attempts = %d, want 2 (initial + retry)", len(installCalls))
	}
	if installCalls[0].AcceptNewHostKey {
		t.Fatalf("first attempt must use strict host key checking")
	}
	if !installCalls[1].AcceptNewHostKey {
		t.Fatalf("retry must accept the new host key: %#v", installCalls[1])
	}
	if !reflect.DeepEqual(forgotten, []string{"fresh-host:0"}) {
		t.Fatalf("forgotten hosts = %#v, want [fresh-host:0]", forgotten)
	}
	out := stdout.String()
	if !strings.Contains(out, "SHA256:j+sZs2PC8LRArO6Y21W0tminsP+mz6o7jZSQOeShLlE") {
		t.Fatalf("stdout should show the new fingerprint: %q", out)
	}
}

func TestServerInitWizardDeclinedHostKeyRemovalFails(t *testing.T) {
	chdir(t, t.TempDir())

	installCalls := 0
	restoreInstall := runInstall
	runInstall = func(ssh.Options, string, string, bool, io.Writer) (string, error) {
		installCalls++
		return "", &ssh.HostKeyChangedError{Host: "fresh-host"}
	}
	defer func() { runInstall = restoreInstall }()

	forgetCalls := 0
	restoreForget := forgetHostKey
	forgetHostKey = func(string, int) error {
		forgetCalls++
		return nil
	}
	defer func() { forgetHostKey = restoreForget }()

	// Same answers, but decline the removal (blank -> default No).
	stdin := strings.NewReader(strings.Join([]string{"", "", "n", "n", "", ""}, "\n") + "\n")
	var stdout, stderr bytes.Buffer
	code := Main([]string{"server", "init", "fresh-host"}, stdin, &stdout, &stderr)
	if code == 0 {
		t.Fatalf("Main() should fail when removal is declined")
	}
	if installCalls != 1 {
		t.Fatalf("install attempts = %d, want 1 (no retry)", installCalls)
	}
	if forgetCalls != 0 {
		t.Fatalf("known_hosts must not be touched on decline")
	}
	if !strings.Contains(stderr.String(), "ssh-keygen -R fresh-host") {
		t.Fatalf("error should include the manual command: %q", stderr.String())
	}
}

func TestBuildServerInstallOptionsDoesNotUseGeneratedSetupKeyForFirstConnection(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	options, err := buildServerInstallOptions(ssh.Options{Host: "root@example.com"}, "/tmp/fastdeployd", "ops@example.com", true, nil)
	if err != nil {
		t.Fatalf("buildServerInstallOptions() error = %v", err)
	}

	if options.SSH.IdentityFile != "" {
		t.Fatalf("first SSH identity = %q, want OpenSSH defaults", options.SSH.IdentityFile)
	}
	if options.VerifyIdentityFile == "" {
		t.Fatal("VerifyIdentityFile is empty, want generated key")
	}
	if !strings.HasPrefix(options.VerifyIdentityFile, filepath.Join(home, ".fast-deploy", "keys")) {
		t.Fatalf("VerifyIdentityFile = %q, want managed key under test HOME", options.VerifyIdentityFile)
	}
	if options.SetupPublicKey == "" {
		t.Fatal("SetupPublicKey is empty, want generated public key")
	}
}

func TestBuildServerInstallOptionsPreservesExplicitIdentityForFirstConnection(t *testing.T) {
	dir := t.TempDir()
	identityFile := filepath.Join(dir, "id_ed25519")
	if err := os.WriteFile(identityFile+".pub", []byte("ssh-ed25519 AAAA explicit\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	options, err := buildServerInstallOptions(ssh.Options{
		Host:         "root@example.com",
		IdentityFile: identityFile,
	}, "/tmp/fastdeployd", "ops@example.com", true, nil)
	if err != nil {
		t.Fatalf("buildServerInstallOptions() error = %v", err)
	}

	if options.SSH.IdentityFile != identityFile {
		t.Fatalf("first SSH identity = %q, want %q", options.SSH.IdentityFile, identityFile)
	}
	if options.VerifyIdentityFile != identityFile {
		t.Fatalf("VerifyIdentityFile = %q, want %q", options.VerifyIdentityFile, identityFile)
	}
	if options.SetupPublicKey != "ssh-ed25519 AAAA explicit" {
		t.Fatalf("SetupPublicKey = %q, want explicit public key", options.SetupPublicKey)
	}
}

func TestParseSSHFlagsSplitsOptionsAndTarget(t *testing.T) {
	options, positionals, err := parseSSHFlags([]string{
		"production", "--ssh-user", "deploy", "--ssh-port", "2222",
		"--identity-file", "/tmp/key", "--ask-pass", "--forward-agent",
	})
	if err != nil {
		t.Fatalf("parseSSHFlags() error = %v", err)
	}
	if len(positionals) != 1 || positionals[0] != "production" {
		t.Fatalf("positionals = %#v, want [production]", positionals)
	}
	if options.User != "deploy" || options.Port != 2222 || options.IdentityFile != "/tmp/key" || !options.AskPass || !options.ForwardAgent {
		t.Fatalf("options = %#v", options)
	}
}

func TestPlanCommandAcceptsSSHFlags(t *testing.T) {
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
	chdir(t, dir)

	// status with SSH flags must get PAST argument parsing (it will then fail at
	// the SSH connection, which is fine) and never report a usage error.
	var stdout, stderr bytes.Buffer
	code := Main([]string{"status", "production", "--ssh-user", "deploy"}, strings.NewReader(""), &stdout, &stderr)
	if code == 0 {
		t.Fatalf("expected non-zero exit (no live server)")
	}
	if strings.Contains(stderr.String(), "usage: fd status") {
		t.Fatalf("status rejected SSH flags as a usage error: %q", stderr.String())
	}
}

func chdir(t *testing.T, dir string) {
	t.Helper()
	old, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd() error = %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("Chdir() error = %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(old) })
}
