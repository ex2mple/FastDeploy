package server

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"fastdeploy/internal/config"
	"fastdeploy/internal/ssh"
)

type InstallOptions struct {
	SSH                ssh.Options
	AgentBinary        string
	ACMEEmail          string
	SetupPublicKey     string
	VerifyIdentityFile string
}

func Install(ctx context.Context, opts InstallOptions) (string, error) {
	if opts.AgentBinary == "" {
		path, err := ResolveAgentBinary()
		if err != nil {
			return "", err
		}
		opts.AgentBinary = path
	}

	binary, err := os.ReadFile(opts.AgentBinary)
	if err != nil {
		return "", err
	}
	script := BuildInstallScript(binary, opts.ACMEEmail, opts.SetupPublicKey)
	output, err := (ssh.Client{Options: opts.SSH}).Run(ctx, []string{"sh", "-s"}, []byte(script))
	if err != nil {
		return string(output), err
	}
	if opts.VerifyIdentityFile != "" {
		verify := opts.SSH
		verify.IdentityFile = opts.VerifyIdentityFile
		verify.AskPass = false
		if _, err := (ssh.Client{Options: verify}).Run(ctx, []string{"fastdeployd", "version"}, nil); err != nil {
			return string(output), fmt.Errorf("verify key auth: %w", err)
		}
	}
	return string(output), nil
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
	if acmeEmail == "" {
		acmeEmail = "admin@example.com"
	}
	encoded := base64.StdEncoding.EncodeToString(agentBinary)
	return fmt.Sprintf(`set -eu

FASTDEPLOY_ROOT=%s
PROXY_NETWORK=%s
AGENT_PATH=/usr/local/bin/fastdeployd
ACME_EMAIL=%s
SETUP_PUBLIC_KEY=%s

if [ "$(id -u)" -ne 0 ]; then
  if command -v sudo >/dev/null 2>&1; then
    exec sudo sh -s <<'FASTDEPLOY_SUDO'
%s
FASTDEPLOY_SUDO
  fi
  echo "FastDeploy server install requires root or sudo" >&2
  exit 1
fi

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
  apt-get update
  apt-get install -y ca-certificates curl gnupg
  install -m 0755 -d /etc/apt/keyrings
  curl -fsSL "https://download.docker.com/linux/${ID}/gpg" | gpg --dearmor -o /etc/apt/keyrings/docker.gpg
  chmod a+r /etc/apt/keyrings/docker.gpg
  . /etc/os-release
  echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/docker.gpg] https://download.docker.com/linux/${ID} ${VERSION_CODENAME} stable" > /etc/apt/sources.list.d/docker.list
  apt-get update
  apt-get install -y docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
fi

docker compose version >/dev/null

install -d -m 0755 "$FASTDEPLOY_ROOT/apps" "$FASTDEPLOY_ROOT/env" "$FASTDEPLOY_ROOT/generated" "$FASTDEPLOY_ROOT/secrets" "$FASTDEPLOY_ROOT/state" "$FASTDEPLOY_ROOT/traefik/dynamic"
touch "$FASTDEPLOY_ROOT/traefik/acme.json"
chmod 0600 "$FASTDEPLOY_ROOT/traefik/acme.json"

docker network inspect "$PROXY_NETWORK" >/dev/null 2>&1 || docker network create "$PROXY_NETWORK" >/dev/null

base64 -d > "$AGENT_PATH" <<'FASTDEPLOY_AGENT'
%s
FASTDEPLOY_AGENT
chmod 0755 "$AGENT_PATH"

if [ -n "$SETUP_PUBLIC_KEY" ]; then
  install -d -m 0700 "$HOME/.ssh"
  touch "$HOME/.ssh/authorized_keys"
  chmod 0600 "$HOME/.ssh/authorized_keys"
  grep -qxF "$SETUP_PUBLIC_KEY" "$HOME/.ssh/authorized_keys" || printf '%%s\n' "$SETUP_PUBLIC_KEY" >> "$HOME/.ssh/authorized_keys"
fi

cat > "$FASTDEPLOY_ROOT/traefik/docker-compose.yml" <<FASTDEPLOY_TRAEFIK
services:
  traefik:
    image: traefik:v3.4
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
      - --certificatesresolvers.letsencrypt.acme.email=$ACME_EMAIL
      - --certificatesresolvers.letsencrypt.acme.storage=/var/lib/traefik/acme.json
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

docker compose -p fastdeploy-traefik -f "$FASTDEPLOY_ROOT/traefik/docker-compose.yml" up -d
"$AGENT_PATH" version
echo "FastDeploy server install complete"
`, config.DefaultServerRoot, config.DefaultProxyNetwork, shellValue(acmeEmail), shellValue(setupPublicKey), sudoScriptWithoutBinary(), chunkBase64(encoded))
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

func sudoScriptWithoutBinary() string {
	return `echo "Re-run fd server install directly as root or configure passwordless sudo for bootstrap." >&2
exit 1`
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
