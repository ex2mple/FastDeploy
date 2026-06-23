package server

import (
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
	assertContains(t, script, "ops@example.com")
	assertContains(t, script, "authorized_keys")
	assertContains(t, script, "ssh-ed25519 AAAA test")
	assertContains(t, script, "/usr/local/bin/fastdeployd")
	assertContains(t, script, base64.StdEncoding.EncodeToString([]byte("agent-binary")))
}

func TestBuildInstallScriptDefaultsACMEEmail(t *testing.T) {
	script := BuildInstallScript([]byte("agent"), "", "")
	assertContains(t, script, "admin@example.com")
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

func assertContains(t *testing.T, got, want string) {
	t.Helper()
	if !strings.Contains(got, want) {
		t.Fatalf("%q not found in script", want)
	}
}
