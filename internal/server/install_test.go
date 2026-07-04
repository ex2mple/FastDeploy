package server

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
)

func TestBuildInstallScriptIncludesRuntimeSteps(t *testing.T) {
	script := BuildInstallScript([]byte("agent-binary"), "ops@example.com", "ssh-ed25519 AAAA test")

	assertContains(t, script, "Unsupported OS")
	assertContains(t, script, "docker network inspect \"$PROXY_NETWORK\"")
	assertContains(t, script, "chmod 0600 \"$FASTDEPLOY_ROOT/traefik/acme.json\"")
	assertContains(t, script, "providers.docker.exposedbydefault=false")
	assertContains(t, script, "providers.docker.network=$PROXY_NETWORK")
	assertContains(t, script, "providers.file.directory=/etc/traefik/dynamic")
	assertContains(t, script, "certificatesresolvers.letsencrypt.acme.httpchallenge.entrypoint=web")
	// Traefik must be v3.6+ so its Docker provider negotiates the API version;
	// earlier releases pin API 1.24 and modern Docker Engines reject it, loading
	// zero routers.
	assertContains(t, script, "image: traefik:v3.6")
	assertContains(t, script, "ops@example.com")
	assertContains(t, script, "authorized_keys")
	assertContains(t, script, "ssh-ed25519 AAAA test")
	assertContains(t, script, "/usr/local/bin/fastdeployd")
	assertContains(t, script, base64.StdEncoding.EncodeToString([]byte("agent-binary")))
	assertContains(t, script, "server install: checking privileges")
	assertContains(t, script, "server install: installing fastdeployd agent")
	assertContains(t, script, "server install: starting Traefik")
}

func TestBuildInstallScriptOmitsACMEEmailWhenUnset(t *testing.T) {
	// With no operator email, the ACME email flag must be omitted entirely rather
	// than defaulted to a placeholder address Let's Encrypt would reject.
	script := BuildInstallScript([]byte("agent"), "", "")
	if strings.Contains(script, "acme.email=") {
		t.Fatalf("expected no acme.email flag when email is unset")
	}
	if strings.Contains(script, "example.com") {
		t.Fatalf("script should not embed a placeholder example.com email")
	}
}

func TestBuildInstallScriptIncludesACMEEmailWhenSet(t *testing.T) {
	script := BuildInstallScript([]byte("agent"), "ops@fastdeploy.test", "")
	assertContains(t, script, "acme.email=$ACME_EMAIL")
	assertContains(t, script, "ops@fastdeploy.test")
}

func TestBuildInstallScriptSudoHandling(t *testing.T) {
	script := BuildInstallScript([]byte("agent-binary"), "ops@example.com", "")

	// Root detection: sets SUDO= (empty) when running as root.
	assertContains(t, script, `if [ "$(id -u)" -eq 0 ]; then`)
	assertContains(t, script, "SUDO=")

	// Passwordless sudo probe for non-root users.
	assertContains(t, script, "sudo -n true")

	// Clear error message when passwordless sudo is unavailable.
	assertContains(t, script, "passwordless sudo")

	// Old broken nested exec-sudo approach must be gone.
	if strings.Contains(script, "exec sudo sh -s") {
		t.Fatal(`script must not contain "exec sudo sh -s"`)
	}

	// Agent binary written via $SUDO tee.
	assertContains(t, script, `| $SUDO tee "$AGENT_PATH" >/dev/null`)
}

func TestChunkBase64WrapsLines(t *testing.T) {
	got := chunkBase64(strings.Repeat("a", 80))
	lines := strings.Split(strings.TrimSpace(got), "\n")
	if len(lines) != 2 {
		t.Fatalf("lines = %#v, want 2 wrapped lines", lines)
	}
	if len(lines[0]) != 76 {
		t.Fatalf("first line length = %d, want 76", len(lines[0]))
	}
}

func TestSanitizeKeyName(t *testing.T) {
	if got := sanitizeKeyName("root@example.com:2222"); got != "root_example.com_2222" {
		t.Fatalf("sanitizeKeyName() = %q", got)
	}
}

func TestDimWriterPrefixesEachLine(t *testing.T) {
	var buf bytes.Buffer
	w := dimWriter{w: &buf, dim: func(s string) string { return s }}
	n, err := w.Write([]byte("line one\nline two\n"))
	if err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	if n != len("line one\nline two\n") {
		t.Fatalf("Write() n = %d, want %d", n, len("line one\nline two\n"))
	}
	if got, want := buf.String(), "  │ line one\n  │ line two\n"; got != want {
		t.Fatalf("dimWriter output = %q, want %q", got, want)
	}
}

func TestDimWriterWithDisabledStylerStaysPlain(t *testing.T) {
	// A disabled styler's dim is the identity function, so the prefixed output
	// must carry no ANSI escape codes.
	var buf bytes.Buffer
	w := dimWriter{w: &buf, dim: func(s string) string { return s }}
	if _, err := w.Write([]byte("apt-get output\n")); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	if strings.Contains(buf.String(), "\x1b[") {
		t.Fatalf("expected no ANSI codes, got %q", buf.String())
	}
}

func assertContains(t *testing.T, got, want string) {
	t.Helper()
	if !strings.Contains(got, want) {
		t.Fatalf("%q not found in script", want)
	}
}
