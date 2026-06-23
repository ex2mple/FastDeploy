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

func TestShellQuoteQuotesUnsafeRemoteArgs(t *testing.T) {
	got := shellJoin([]string{"fastdeployd", "echo", "hello world", "it's-ok"})
	want := "fastdeployd echo 'hello world' 'it'\"'\"'s-ok'"
	if got != want {
		t.Fatalf("shellJoin() = %q, want %q", got, want)
	}
}
