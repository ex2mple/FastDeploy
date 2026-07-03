package server

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/ex2mple/FastDeploy/internal/config"
	"github.com/ex2mple/FastDeploy/internal/ssh"
)

type InstallOptions struct {
	SSH                ssh.Options
	AgentBinary        string
	ACMEEmail          string
	SetupPublicKey     string
	VerifyIdentityFile string
	Trace              io.Writer
	// Dim, when set, styles each line of the remote bootstrap output so the
	// local [n/4] progress lines stand out from the wall of server logs. It is a
	// plain func rather than the CLI styler so the unexported type need not cross
	// the package boundary.
	Dim func(string) string
	// Step, when set, styles the "Downloading server agent ..." progress line the
	// same way as the CLI's other step lines. Like Dim it is a plain func so the
	// CLI styler type stays out of this package.
	Step func(string) string
}

func Install(ctx context.Context, opts InstallOptions) (string, error) {
	tracef(opts.Trace, "[1/4] validating local agent binary")
	if opts.AgentBinary == "" {
		path, err := ResolveAgentBinary()
		if err != nil {
			// No agent binary sits next to fd (the common case for a released
			// fd installed without the server agent). Fall back to fetching the
			// matching fastdeployd release asset for the server's architecture.
			path, err = resolveReleaseAgent(ctx, opts)
			if err != nil {
				return "", err
			}
		}
		opts.AgentBinary = path
	}

	binary, err := os.ReadFile(opts.AgentBinary)
	if err != nil {
		return "", err
	}
	if err := validateLinuxAgentBinary(opts.AgentBinary, binary); err != nil {
		return "", err
	}

	// The remote bootstrap emits a long wall of apt/docker output on stderr.
	// Dimming it keeps the local progress steps readable; a nil Trace (tests) or
	// nil Dim leaves the stream untouched.
	remote := opts.Trace
	if opts.Trace != nil && opts.Dim != nil {
		remote = dimWriter{w: opts.Trace, dim: opts.Dim}
	}

	script := BuildInstallScript(binary, opts.ACMEEmail, opts.SetupPublicKey)
	tracef(opts.Trace, "[2/4] connecting to %s and running bootstrap", destinationLabel(opts.SSH))
	output, err := (ssh.Client{Options: opts.SSH, Stderr: remote}).Run(ctx, []string{"sh", "-s"}, []byte(script))
	if err != nil {
		return string(output), err
	}
	if opts.VerifyIdentityFile != "" {
		tracef(opts.Trace, "[3/4] verifying key-based SSH access")
		verify := opts.SSH
		verify.IdentityFile = opts.VerifyIdentityFile
		verify.AskPass = false
		// Clear any password so this second connection genuinely exercises key
		// auth; otherwise ssh could silently fall back to the password and mask a
		// broken authorized_keys install.
		verify.Password = ""
		if _, err := (ssh.Client{Options: verify, Stderr: remote}).Run(ctx, []string{"fastdeployd", "version"}, nil); err != nil {
			return string(output), fmt.Errorf("verify key auth: %w", err)
		}
	}
	tracef(opts.Trace, "[4/4] complete ✓")
	return string(output), nil
}

// dimWriter prefixes each remote output line so local progress stands out.
type dimWriter struct {
	w   io.Writer
	dim func(string) string
}

func (d dimWriter) Write(p []byte) (int, error) {
	lines := strings.Split(strings.TrimRight(string(p), "\n"), "\n")
	for _, line := range lines {
		fmt.Fprintln(d.w, d.dim("  │ "+line))
	}
	return len(p), nil
}

func tracef(writer io.Writer, format string, args ...any) {
	if writer == nil {
		return
	}
	fmt.Fprintf(writer, format+"\n", args...)
}

func destinationLabel(options ssh.Options) string {
	if options.User != "" && !strings.Contains(options.Host, "@") {
		return options.User + "@" + options.Host
	}
	return options.Host
}

// validateLinuxAgentBinary rejects an agent binary that is not a Linux ELF
// executable. FastDeploy installs fastdeployd onto an Ubuntu/Debian server, so a
// host-native binary (e.g. a macOS Mach-O build) would land on the VPS and fail
// at runtime with a cryptic "Exec format error". Catching it here turns that
// into an actionable message before the binary is ever shipped.
func validateLinuxAgentBinary(path string, binary []byte) error {
	// ELF magic: 0x7F 'E' 'L' 'F'.
	if len(binary) >= 4 && binary[0] == 0x7f && binary[1] == 'E' && binary[2] == 'L' && binary[3] == 'F' {
		return nil
	}
	return fmt.Errorf("agent binary %s is not a Linux ELF executable; "+
		"build fastdeployd for the server with: GOOS=linux GOARCH=amd64 go build -o fastdeployd ./cmd/fastdeployd", path)
}

func ResolveAgentBinary() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	candidates := []string{
		filepath.Join(filepath.Dir(exe), "fastdeployd"),
		filepath.Join(filepath.Dir(exe), "cmd", "fastdeployd", "fastdeployd"),
	}
	for _, candidate := range candidates {
		info, err := os.Stat(candidate)
		if err == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("fastdeployd binary not found next to %s; pass --agent-binary", exe)
}

func BuildInstallScript(agentBinary []byte, acmeEmail, setupPublicKey string) string {
	// Only configure an ACME contact email when the operator supplied one. ACME
	// contact is optional (RFC 8555), and Let's Encrypt rejects registration with
	// a placeholder address such as admin@example.com ("contact email has
	// forbidden domain"), which would silently break certificate issuance. When
	// no email is given we omit the flag entirely and register without a contact.
	acmeEmailFlag := ""
	if acmeEmail != "" {
		acmeEmailFlag = "      - --certificatesresolvers.letsencrypt.acme.email=$ACME_EMAIL\n"
	}
	encoded := base64.StdEncoding.EncodeToString(agentBinary)
	// The script is piped to "sh -s" over a non-interactive SSH session (stdin
	// is the script body itself), so interactive sudo password prompts are
	// impossible. We detect privilege once and set $SUDO for all privileged
	// commands. If passwordless sudo is unavailable we fail fast with clear
	// guidance rather than hanging on a password prompt.
	return fmt.Sprintf(`set -eu

FASTDEPLOY_ROOT=%s
PROXY_NETWORK=%s
AGENT_PATH=/usr/local/bin/fastdeployd
ACME_EMAIL=%s
SETUP_PUBLIC_KEY=%s

echo "server install: checking privileges" >&2
if [ "$(id -u)" -eq 0 ]; then
  SUDO=
elif command -v sudo >/dev/null 2>&1; then
  if sudo -n true 2>/dev/null; then
    SUDO="sudo"
  else
    echo "FastDeploy server install needs root or passwordless sudo. Re-run as root, or configure NOPASSWD sudo for this user, then retry." >&2
    exit 1
  fi
else
  echo "FastDeploy server install requires root or sudo" >&2
  exit 1
fi

echo "server install: checking operating system" >&2
if [ -r /etc/os-release ]; then
  . /etc/os-release
else
  echo "Unsupported OS: /etc/os-release not found" >&2
  exit 1
fi

case "${ID:-}" in
  ubuntu|debian) ;;
  *)
    case "${ID_LIKE:-}" in
      *debian*) ;;
      *)
        echo "Unsupported OS: ${PRETTY_NAME:-unknown}. FastDeploy MVP supports Ubuntu/Debian." >&2
        exit 1
        ;;
    esac
    ;;
esac

if ! command -v docker >/dev/null 2>&1; then
  echo "server install: installing Docker Engine and Compose plugin" >&2
  $SUDO apt-get update
  $SUDO apt-get install -y ca-certificates curl gnupg
  $SUDO install -m 0755 -d /etc/apt/keyrings
  curl -fsSL "https://download.docker.com/linux/${ID}/gpg" | $SUDO gpg --dearmor -o /etc/apt/keyrings/docker.gpg
  $SUDO chmod a+r /etc/apt/keyrings/docker.gpg
  . /etc/os-release
  echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.gpg] https://download.docker.com/linux/${ID} ${VERSION_CODENAME} stable" | $SUDO tee /etc/apt/sources.list.d/docker.list >/dev/null
  $SUDO apt-get update
  $SUDO apt-get install -y docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
else
  echo "server install: Docker already installed" >&2
fi

echo "server install: verifying Docker Compose" >&2
$SUDO docker compose version >/dev/null

echo "server install: preparing FastDeploy directories" >&2
$SUDO install -d -m 0755 "$FASTDEPLOY_ROOT/apps" "$FASTDEPLOY_ROOT/env" "$FASTDEPLOY_ROOT/generated" "$FASTDEPLOY_ROOT/secrets" "$FASTDEPLOY_ROOT/state" "$FASTDEPLOY_ROOT/traefik/dynamic"
$SUDO touch "$FASTDEPLOY_ROOT/traefik/acme.json"
$SUDO chmod 0600 "$FASTDEPLOY_ROOT/traefik/acme.json"

echo "server install: ensuring Docker network $PROXY_NETWORK" >&2
$SUDO docker network inspect "$PROXY_NETWORK" >/dev/null 2>&1 || $SUDO docker network create "$PROXY_NETWORK" >/dev/null

echo "server install: installing fastdeployd agent" >&2
base64 -d <<'FASTDEPLOY_AGENT' | $SUDO tee "$AGENT_PATH" >/dev/null
%s
FASTDEPLOY_AGENT
$SUDO chmod 0755 "$AGENT_PATH"

if [ -n "$SETUP_PUBLIC_KEY" ]; then
  echo "server install: installing SSH key" >&2
  install -d -m 0700 "$HOME/.ssh"
  touch "$HOME/.ssh/authorized_keys"
  chmod 0600 "$HOME/.ssh/authorized_keys"
  grep -qxF "$SETUP_PUBLIC_KEY" "$HOME/.ssh/authorized_keys" || printf '%%s\n' "$SETUP_PUBLIC_KEY" >> "$HOME/.ssh/authorized_keys"
fi

echo "server install: writing Traefik configuration" >&2
$SUDO tee "$FASTDEPLOY_ROOT/traefik/docker-compose.yml" >/dev/null <<FASTDEPLOY_TRAEFIK
services:
  traefik:
    # v3.6+ negotiates the Docker API version. Earlier Traefik releases pin API
    # 1.24 in code (ignoring DOCKER_API_VERSION), which Docker Engine 28+/29+
    # reject ("client version 1.24 is too old"), causing the Docker provider to
    # load zero routers — every route 503s and no certificates are issued.
    image: traefik:v3.6
    container_name: fastdeploy-traefik
    restart: unless-stopped
    security_opt:
      - no-new-privileges:true
    command:
      - --providers.docker=true
      - --providers.docker.exposedbydefault=false
      - --providers.docker.network=$PROXY_NETWORK
      - --providers.file.directory=/etc/traefik/dynamic
      - --entrypoints.web.address=:80
      - --entrypoints.websecure.address=:443
%s      - --certificatesresolvers.letsencrypt.acme.storage=/var/lib/traefik/acme.json
      - --certificatesresolvers.letsencrypt.acme.httpchallenge.entrypoint=web
    ports:
      - "80:80"
      - "443:443"
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock:ro
      - $FASTDEPLOY_ROOT/traefik/dynamic:/etc/traefik/dynamic:ro
      - $FASTDEPLOY_ROOT/traefik/acme.json:/var/lib/traefik/acme.json
    networks:
      - fastdeploy_proxy

networks:
  fastdeploy_proxy:
    external: true
FASTDEPLOY_TRAEFIK

echo "server install: starting Traefik" >&2
$SUDO docker compose -p fastdeploy-traefik -f "$FASTDEPLOY_ROOT/traefik/docker-compose.yml" up -d
echo "server install: verifying fastdeployd" >&2
"$AGENT_PATH" version
echo "FastDeploy server install complete"
`, config.DefaultServerRoot, config.DefaultProxyNetwork, shellValue(acmeEmail), shellValue(setupPublicKey), chunkBase64(encoded), acmeEmailFlag)
}

func PrepareSetupKey(host, identityFile string) (string, string, error) {
	if identityFile == "" {
		generated, err := managedKeyPath(host)
		if err != nil {
			return "", "", err
		}
		identityFile = generated
		if _, err := os.Stat(identityFile); os.IsNotExist(err) {
			if err := os.MkdirAll(filepath.Dir(identityFile), 0o700); err != nil {
				return "", "", err
			}
			if err := exec.Command("ssh-keygen", "-t", "ed25519", "-N", "", "-C", "fastdeploy-"+sanitizeKeyName(host), "-f", identityFile).Run(); err != nil {
				return "", "", fmt.Errorf("generate managed SSH key: %w", err)
			}
		}
	}
	publicKey, err := os.ReadFile(identityFile + ".pub")
	if err != nil {
		return "", "", fmt.Errorf("read public key %s.pub: %w", identityFile, err)
	}
	return identityFile, strings.TrimSpace(string(publicKey)), nil
}

func managedKeyPath(host string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".fast-deploy", "keys", sanitizeKeyName(host)+"_ed25519"), nil
}

func sanitizeKeyName(value string) string {
	re := regexp.MustCompile(`[^A-Za-z0-9._-]+`)
	value = re.ReplaceAllString(value, "_")
	value = strings.Trim(value, "._-")
	if value == "" {
		return "server"
	}
	return value
}

func chunkBase64(value string) string {
	if len(value) == 0 {
		return ""
	}
	var builder strings.Builder
	for len(value) > 76 {
		builder.WriteString(value[:76])
		builder.WriteByte('\n')
		value = value[76:]
	}
	builder.WriteString(value)
	builder.WriteByte('\n')
	return builder.String()
}

func shellValue(value string) string {
	value = strings.ReplaceAll(value, `'`, `'\''`)
	return "'" + value + "'"
}
