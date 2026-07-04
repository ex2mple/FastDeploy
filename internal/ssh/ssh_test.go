package ssh

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestBuildArgsUsesOpenSSHDefaults(t *testing.T) {
	args, err := BuildArgs(Options{Host: "my-vps"}, []string{"fastdeployd", "version"})
	if err != nil {
		t.Fatalf("BuildArgs() error = %v", err)
	}

	want := []string{"-o", "BatchMode=yes", "my-vps", "fastdeployd version"}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("args = %#v, want %#v", args, want)
	}
}

func TestBuildArgsSupportsUserPortIdentityAndAgentForwarding(t *testing.T) {
	args, err := BuildArgs(Options{
		Host:         "203.0.113.10",
		User:         "deploy",
		Port:         2222,
		IdentityFile: "/home/me/.ssh/prod key",
		ForwardAgent: true,
	}, []string{"fastdeployd", "deploy", "--target", "production"})
	if err != nil {
		t.Fatalf("BuildArgs() error = %v", err)
	}

	want := []string{
		"-p", "2222",
		"-i", "/home/me/.ssh/prod key",
		"-A",
		"-o", "BatchMode=yes",
		"deploy@203.0.113.10",
		"fastdeployd deploy --target production",
	}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("args = %#v, want %#v", args, want)
	}
}

func TestBuildArgsPreservesUserInHost(t *testing.T) {
	args, err := BuildArgs(Options{Host: "root@example.com", User: "deploy"}, []string{"fastdeployd", "version"})
	if err != nil {
		t.Fatalf("BuildArgs() error = %v", err)
	}
	if got := args[len(args)-2]; got != "root@example.com" {
		t.Fatalf("destination = %q, want root@example.com", got)
	}
}

func TestBuildArgsAllowsAskPassSession(t *testing.T) {
	args, err := BuildArgs(Options{Host: "root@example.com", AskPass: true}, []string{"fastdeployd", "version"})
	if err != nil {
		t.Fatalf("BuildArgs() error = %v", err)
	}
	for _, arg := range args {
		if arg == "BatchMode=yes" {
			t.Fatalf("BatchMode=yes should not be set when AskPass is true: %#v", args)
		}
	}
}

func TestBuildArgsOmitsBatchModeWhenPasswordSet(t *testing.T) {
	args, err := BuildArgs(Options{Host: "root@example.com", Password: "secret"}, []string{"fastdeployd", "version"})
	if err != nil {
		t.Fatalf("BuildArgs() error = %v", err)
	}
	for _, arg := range args {
		if arg == "BatchMode=yes" {
			t.Fatalf("BatchMode=yes should not be set when Password is provided: %#v", args)
		}
	}
}

func TestAskPassEnvAddsHelperWhenPasswordSet(t *testing.T) {
	env, err := askPassEnv("hunter2")
	if err != nil {
		t.Fatalf("askPassEnv() error = %v", err)
	}
	want := map[string]bool{
		"SSH_ASKPASS_REQUIRE=force":  false,
		AskPassEnv + "=1":            false,
		AskPassValueEnv + "=hunter2": false,
	}
	askPassSet := false
	for _, kv := range env {
		if _, ok := want[kv]; ok {
			want[kv] = true
		}
		if len(kv) > len("SSH_ASKPASS=") && kv[:len("SSH_ASKPASS=")] == "SSH_ASKPASS=" {
			askPassSet = true
		}
	}
	for kv, seen := range want {
		if !seen {
			t.Fatalf("expected env to contain %q, got %#v", kv, env)
		}
	}
	if !askPassSet {
		t.Fatalf("expected SSH_ASKPASS to be set, got %#v", env)
	}
}

func TestAskPassEnvUnchangedWithoutPassword(t *testing.T) {
	env, err := askPassEnv("")
	if err != nil {
		t.Fatalf("askPassEnv() error = %v", err)
	}
	for _, kv := range env {
		if len(kv) >= len(AskPassEnv) && kv[:len(AskPassEnv)] == AskPassEnv {
			t.Fatalf("askpass env leaked without a password: %q", kv)
		}
	}
}

// writeStubBinary creates an executable shell script for faking ssh/ssh-keygen
// in tests.
func writeStubBinary(t *testing.T, script string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stub")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatalf("write stub binary: %v", err)
	}
	return path
}

const hostKeyChangedStderr = `@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@
@    WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!     @
@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@
IT IS POSSIBLE THAT SOMEONE IS DOING SOMETHING NASTY!
Someone could be eavesdropping on you right now (man-in-the-middle attack)!
It is also possible that a host key has just been changed.
The fingerprint for the ED25519 key sent by the remote host is
SHA256:j+sZs2PC8LRArO6Y21W0tminsP+mz6o7jZSQOeShLlE.
Please contact your system administrator.
Add correct host key in /home/me/.ssh/known_hosts to get rid of this message.
Offending ECDSA key in /home/me/.ssh/known_hosts:19
Host key for 203.0.113.10 has changed and you have requested strict checking.
Host key verification failed.`

func TestRunDetectsHostKeyChange(t *testing.T) {
	stub := writeStubBinary(t, `cat >&2 <<'EOF'
`+hostKeyChangedStderr+`
EOF
exit 255`)

	client := Client{
		Options: Options{Host: "root@203.0.113.10"},
		Binary:  stub,
	}
	_, err := client.Run(context.Background(), []string{"uname", "-m"}, nil)
	if err == nil {
		t.Fatalf("Run() should fail on host key change")
	}

	var changed *HostKeyChangedError
	if !errors.As(err, &changed) {
		t.Fatalf("Run() error = %v, want HostKeyChangedError", err)
	}
	if changed.Host != "203.0.113.10" {
		t.Fatalf("Host = %q, want bare host 203.0.113.10", changed.Host)
	}
	if changed.Fingerprint != "SHA256:j+sZs2PC8LRArO6Y21W0tminsP+mz6o7jZSQOeShLlE" {
		t.Fatalf("Fingerprint = %q", changed.Fingerprint)
	}
	if !strings.Contains(changed.Error(), "ssh-keygen -R 203.0.113.10") {
		t.Fatalf("Error() = %q, want ssh-keygen -R hint", changed.Error())
	}
	if !strings.Contains(changed.Error(), "reinstalled") {
		t.Fatalf("Error() = %q, want reinstall explanation", changed.Error())
	}
}

func TestRunKeepsPlainErrorsUntyped(t *testing.T) {
	stub := writeStubBinary(t, `echo "ssh: connect to host 203.0.113.10 port 22: Connection refused" >&2
exit 255`)

	client := Client{Options: Options{Host: "203.0.113.10"}, Binary: stub}
	_, err := client.Run(context.Background(), []string{"uname", "-m"}, nil)
	if err == nil {
		t.Fatalf("Run() should fail")
	}
	var changed *HostKeyChangedError
	if errors.As(err, &changed) {
		t.Fatalf("plain ssh failure misdetected as host key change: %v", err)
	}
	var denied *AuthFailedError
	if errors.As(err, &denied) {
		t.Fatalf("plain ssh failure misdetected as auth failure: %v", err)
	}
}

func TestRunExplainsAuthFailure(t *testing.T) {
	stub := writeStubBinary(t, `echo "a.braude@203.0.113.10: Permission denied (publickey)." >&2
exit 255`)

	client := Client{Options: Options{Host: "203.0.113.10", User: "a.braude"}, Binary: stub}
	_, err := client.Run(context.Background(), []string{"uname", "-m"}, nil)
	if err == nil {
		t.Fatalf("Run() should fail on auth failure")
	}

	var denied *AuthFailedError
	if !errors.As(err, &denied) {
		t.Fatalf("Run() error = %v, want AuthFailedError", err)
	}
	if denied.Dest != "a.braude@203.0.113.10" {
		t.Fatalf("Dest = %q, want a.braude@203.0.113.10", denied.Dest)
	}
	for _, want := range []string{"a.braude@203.0.113.10", "SSH user", "root"} {
		if !strings.Contains(denied.Error(), want) {
			t.Fatalf("Error() = %q, want it to mention %q", denied.Error(), want)
		}
	}
}

func TestBuildArgsAcceptNewHostKey(t *testing.T) {
	args, err := BuildArgs(Options{Host: "my-vps", AcceptNewHostKey: true}, []string{"fastdeployd", "version"})
	if err != nil {
		t.Fatalf("BuildArgs() error = %v", err)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "-o StrictHostKeyChecking=accept-new") {
		t.Fatalf("args = %#v, want StrictHostKeyChecking=accept-new", args)
	}
}

func TestKnownHostsTarget(t *testing.T) {
	cases := []struct {
		host string
		port int
		want string
	}{
		{"203.0.113.10", 0, "203.0.113.10"},
		{"root@203.0.113.10", 22, "203.0.113.10"},
		{"root@203.0.113.10", 2222, "[203.0.113.10]:2222"},
		{"my-vps", 2222, "[my-vps]:2222"},
	}
	for _, tc := range cases {
		if got := knownHostsTarget(tc.host, tc.port); got != tc.want {
			t.Fatalf("knownHostsTarget(%q, %d) = %q, want %q", tc.host, tc.port, got, tc.want)
		}
	}
}

func TestForgetHostRunsSSHKeygen(t *testing.T) {
	record := filepath.Join(t.TempDir(), "args")
	stub := writeStubBinary(t, `echo "$@" > `+record)

	restore := keygenBinary
	keygenBinary = stub
	defer func() { keygenBinary = restore }()

	if err := ForgetHost("root@203.0.113.10", 2222); err != nil {
		t.Fatalf("ForgetHost() error = %v", err)
	}
	got, err := os.ReadFile(record)
	if err != nil {
		t.Fatalf("stub was not invoked: %v", err)
	}
	if want := "-R [203.0.113.10]:2222"; strings.TrimSpace(string(got)) != want {
		t.Fatalf("ssh-keygen args = %q, want %q", strings.TrimSpace(string(got)), want)
	}
}

func TestShellQuoteQuotesUnsafeRemoteArgs(t *testing.T) {
	got := shellJoin([]string{"fastdeployd", "echo", "hello world", "it's-ok"})
	want := "fastdeployd echo 'hello world' 'it'\"'\"'s-ok'"
	if got != want {
		t.Fatalf("shellJoin() = %q, want %q", got, want)
	}
}
