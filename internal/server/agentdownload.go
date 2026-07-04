package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ex2mple/FastDeploy/internal/ssh"
	"github.com/ex2mple/FastDeploy/internal/version"
)

const agentReleaseRepo = "ex2mple/FastDeploy"

// agentReleaseBaseURL is the GitHub Releases download prefix. It is a package
// variable rather than a constant so tests can redirect it to an httptest
// server and never touch the real network.
var agentReleaseBaseURL = "https://github.com/" + agentReleaseRepo + "/releases/download"

func agentDownloadURL(version, arch string) string {
	return fmt.Sprintf("%s/%s/fastdeployd_%s_linux_%s", agentReleaseBaseURL, version, version, arch)
}

// DownloadAgentBinary fetches the fastdeployd release asset for version/arch
// into dir and returns its path. Callers validate the result like a local
// binary (ELF check) before shipping it.
func DownloadAgentBinary(version, arch, dir string) (string, error) {
	url := agentDownloadURL(version, arch)
	client := &http.Client{Timeout: 2 * time.Minute}
	resp, err := client.Get(url)
	if err != nil {
		return "", fmt.Errorf("download server agent: %w — pass --agent-binary to use a local build instead", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download server agent: %s returned %s — check that release %s exists, or pass --agent-binary", url, resp.Status, version)
	}
	path := filepath.Join(dir, "fastdeployd")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		return "", fmt.Errorf("download server agent: %w", err)
	}
	return path, f.Close()
}

// mapAgentArch maps `uname -m` output to a Go/release architecture. Only the
// architectures the release pipeline actually publishes (amd64, arm64) are
// supported; anything else is a clear error pointing at --agent-binary.
func mapAgentArch(unameM string) (string, error) {
	switch strings.TrimSpace(unameM) {
	case "x86_64", "amd64":
		return "amd64", nil
	case "aarch64", "arm64":
		return "arm64", nil
	default:
		return "", fmt.Errorf("unsupported server architecture %q; FastDeploy publishes amd64 and arm64 agents — pass --agent-binary for others", strings.TrimSpace(unameM))
	}
}

// probeAgentArch runs `uname -m` over SSH and maps it to a release architecture.
func probeAgentArch(ctx context.Context, sshOpts ssh.Options) (string, error) {
	out, err := (ssh.Client{Options: sshOpts}).Run(ctx, []string{"uname", "-m"}, nil)
	if err != nil {
		return "", fmt.Errorf("probe server architecture: %w", err)
	}
	return mapAgentArch(string(out))
}

// resolveReleaseAgent handles the "no local binary" path: it refuses a
// source/dev build (which has no matching release asset), probes the server's
// architecture over SSH, and downloads the matching fastdeployd release asset.
// The returned path is validated by the caller like any local agent binary.
func resolveReleaseAgent(ctx context.Context, opts InstallOptions) (string, error) {
	if version.Version == "dev" {
		return "", fmt.Errorf("this fd was built from source without a release version — pass --agent-binary bin/fastdeployd")
	}
	arch, err := probeAgentArch(ctx, opts.SSH)
	if err != nil {
		return "", err
	}
	step := fmt.Sprintf("Downloading server agent %s (linux/%s)", version.Version, arch)
	if opts.Step != nil {
		step = opts.Step(step)
	}
	tracef(opts.Trace, "%s", step)
	return DownloadAgentBinary(version.Version, arch, os.TempDir())
}
