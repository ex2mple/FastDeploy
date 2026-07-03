package agent

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/ex2mple/FastDeploy/internal/config"
)

func TestEncodeDecodeRequestDefaultsProtocol(t *testing.T) {
	var buf bytes.Buffer
	err := EncodeRequest(&buf, Request{Command: "ping"})
	if err != nil {
		t.Fatalf("EncodeRequest() error = %v", err)
	}

	req, err := DecodeRequest(&buf)
	if err != nil {
		t.Fatalf("DecodeRequest() error = %v", err)
	}
	if req.Protocol != ProtocolVersion {
		t.Fatalf("Protocol = %d, want %d", req.Protocol, ProtocolVersion)
	}
	if req.Command != "ping" {
		t.Fatalf("Command = %q, want ping", req.Command)
	}
}

func TestDecodeRequestRejectsProtocolSkew(t *testing.T) {
	_, err := DecodeRequest(strings.NewReader(`{"protocol":99,"command":"ping"}`))
	if err == nil || !strings.Contains(err.Error(), "run fd server install") {
		t.Fatalf("DecodeRequest() error = %v, want update hint", err)
	}
}

func TestHandleValidatePlan(t *testing.T) {
	resp := Handle(context.Background(), Request{
		Protocol: ProtocolVersion,
		Command:  "validate-plan",
		Plan: &config.Plan{
			App:    config.App{Name: "shop"},
			Target: config.NormalizedTarget{Name: "production"},
		},
	})

	if !resp.OK {
		t.Fatalf("Handle() OK = false, error = %q", resp.Error)
	}
	if resp.Message != "plan accepted" {
		t.Fatalf("Message = %q", resp.Message)
	}
}

func TestMainPing(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Main(nil, strings.NewReader(`{"protocol":1,"command":"ping"}`), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Main() code = %d, stderr = %q", code, stderr.String())
	}

	resp, err := DecodeResponse(&stdout)
	if err != nil {
		t.Fatalf("DecodeResponse() error = %v", err)
	}
	if !resp.OK || resp.Message != "pong" {
		t.Fatalf("response = %#v", resp)
	}
}

func TestMainVersionPrintsBuildMetadata(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Main([]string{"version"}, strings.NewReader(""), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Main() code = %d, stderr = %q", code, stderr.String())
	}
	for _, want := range []string{"fastdeployd version=", "commit=", "built=", "protocol="} {
		if !strings.Contains(stdout.String(), want) {
			t.Fatalf("stdout missing %q: %q", want, stdout.String())
		}
	}
}

func TestHandleGitKeyRequiresPayload(t *testing.T) {
	resp := Handle(context.Background(), Request{Protocol: ProtocolVersion, Command: "git-key-show"})
	if resp.OK || resp.Error != "git payload is required" {
		t.Fatalf("response = %#v", resp)
	}
}
