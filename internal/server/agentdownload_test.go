package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgentDownloadURL(t *testing.T) {
	got := agentDownloadURL("v0.1.0", "arm64")
	want := "https://github.com/ex2mple/FastDeploy/releases/download/v0.1.0/fastdeployd_v0.1.0_linux_arm64"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestDownloadAgentBinaryFetchesAndChmods(t *testing.T) {
	// A fake release asset: an ELF header plus arbitrary payload.
	payload := append([]byte("\x7fELF"), []byte("fake fastdeployd body")...)

	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	// Point the release base at the test server so no real network call happens.
	old := agentReleaseBaseURL
	agentReleaseBaseURL = srv.URL + "/releases/download"
	defer func() { agentReleaseBaseURL = old }()

	dir := t.TempDir()
	path, err := DownloadAgentBinary("v0.1.0", "amd64", dir)
	if err != nil {
		t.Fatalf("DownloadAgentBinary: %v", err)
	}

	if want := filepath.Join(dir, "fastdeployd"); path != want {
		t.Fatalf("path = %q, want %q", path, want)
	}
	if want := "/releases/download/v0.1.0/fastdeployd_v0.1.0_linux_amd64"; gotPath != want {
		t.Fatalf("requested %q, want %q", gotPath, want)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read downloaded file: %v", err)
	}
	if string(got) != string(payload) {
		t.Fatalf("downloaded content = %q, want %q", got, payload)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat downloaded file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o755 {
		t.Fatalf("mode = %o, want 0755", perm)
	}
}

func TestDownloadAgentBinaryReportsHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer srv.Close()

	old := agentReleaseBaseURL
	agentReleaseBaseURL = srv.URL + "/releases/download"
	defer func() { agentReleaseBaseURL = old }()

	_, err := DownloadAgentBinary("v9.9.9", "amd64", t.TempDir())
	if err == nil {
		t.Fatal("expected error for 404 response, got nil")
	}
	if !strings.Contains(err.Error(), "--agent-binary") {
		t.Fatalf("error %q should suggest --agent-binary", err)
	}
}

func TestMapAgentArch(t *testing.T) {
	tests := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"x86_64", "amd64", false},
		{"amd64", "amd64", false},
		{"aarch64", "arm64", false},
		{"arm64", "arm64", false},
		{"aarch64\n", "arm64", false},
		{"  x86_64  ", "amd64", false},
		{"armv7l", "", true},
		{"", "", true},
	}
	for _, tc := range tests {
		got, err := mapAgentArch(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("mapAgentArch(%q): expected error", tc.in)
			}
			continue
		}
		if err != nil {
			t.Errorf("mapAgentArch(%q): unexpected error %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("mapAgentArch(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
