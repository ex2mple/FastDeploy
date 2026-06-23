package ssh

import (
	"reflect"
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

func TestShellQuoteQuotesUnsafeRemoteArgs(t *testing.T) {
	got := shellJoin([]string{"fastdeployd", "echo", "hello world", "it's-ok"})
	want := "fastdeployd echo 'hello world' 'it'\"'\"'s-ok'"
	if got != want {
		t.Fatalf("shellJoin() = %q, want %q", got, want)
	}
}
