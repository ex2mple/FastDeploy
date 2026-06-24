#!/usr/bin/env bash
# FastDeploy end-to-end test harness
# Drives a real deployment against a live Ubuntu/Debian VPS.
# See docs/e2e.md for prerequisites and detailed operator notes.
set -euo pipefail

# ---------------------------------------------------------------------------
# Usage
# ---------------------------------------------------------------------------
usage() {
  cat <<'EOF'
FastDeploy end-to-end test harness

Usage:
  FD_HOST=root@1.2.3.4 FD_DOMAIN=app.example.com ./scripts/e2e.sh

Required environment variables:
  FD_HOST        SSH destination for the target VPS.
                 Examples: root@203.0.113.10  deploy@my-vps.example.com  my-ssh-alias

  FD_DOMAIN      Public domain that resolves (DNS A record) to FD_HOST.
                 Used as the Traefik/TLS route host and for the HTTP smoke test.
                 Example: app.example.com

Optional environment variables:
  FD_REPO        Git repository URL for the sample app.
                 Default: https://github.com/dockersamples/example-voting-app
                 Must contain a docker-compose.yml (or override FD_COMPOSE_FILE).
                 NOTE: The default repo requires overriding FD_SERVICE and FD_PORT
                 because it has multiple services. Set them explicitly:
                   FD_SERVICE=vote FD_PORT=80 FD_REPO=...

  FD_SERVICE     Docker Compose service name that serves HTTP traffic.
                 Default: vote

  FD_PORT        Container port the service listens on.
                 Default: 80

  FD_APP         Application name written into fast-deploy.yaml.
                 Default: e2e-app

  FD_COMPOSE_FILE  Compose file name inside the repository.
                 Default: docker-compose.yml

  FD_SSH_USER    SSH login user (passed as --ssh-user). Omitted if unset.

  FD_SSH_PORT    SSH port number (passed as --ssh-port). Omitted if unset.

  FD_IDENTITY    Path to SSH private key (passed as --identity-file). Omitted if unset.

  FD_ACME_EMAIL  Email address for Let's Encrypt ACME registration.
                 Omitted from server install if unset.

  FD_ASK_PASS    Set to "1" to append --ask-pass to SSH commands (single prompt,
                 reused). Useful when key auth is not yet configured.
                 Default: unset (key-based auth assumed)

  FD_SETUP_SSH_KEY  Set to "1" to pass --setup-ssh-key to server install, which
                 generates a key pair and installs the public key on the server.
                 Default: unset

EOF
  exit 0
}

if [[ "${1:-}" == "--help" || "${1:-}" == "-h" ]]; then
  usage
fi

# ---------------------------------------------------------------------------
# Required variables
# ---------------------------------------------------------------------------
: "${FD_HOST:?FD_HOST is required (e.g. root@203.0.113.10 or an ssh alias)}"
: "${FD_DOMAIN:?FD_DOMAIN is required (e.g. app.example.com — must have DNS A record pointing at FD_HOST)}"

# ---------------------------------------------------------------------------
# Defaults
# ---------------------------------------------------------------------------
FD_REPO="${FD_REPO:-https://github.com/dockersamples/example-voting-app}"
FD_SERVICE="${FD_SERVICE:-vote}"
FD_PORT="${FD_PORT:-80}"
FD_APP="${FD_APP:-e2e-app}"
FD_COMPOSE_FILE="${FD_COMPOSE_FILE:-docker-compose.yml}"
FD_ASK_PASS="${FD_ASK_PASS:-}"
FD_SETUP_SSH_KEY="${FD_SETUP_SSH_KEY:-}"
FD_ACME_EMAIL="${FD_ACME_EMAIL:-}"
FD_SSH_USER="${FD_SSH_USER:-}"
FD_SSH_PORT="${FD_SSH_PORT:-}"
FD_IDENTITY="${FD_IDENTITY:-}"

# ---------------------------------------------------------------------------
# Resolve script/repo root
# ---------------------------------------------------------------------------
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
BIN_DIR="${REPO_ROOT}/bin"
FD="${BIN_DIR}/fd"

# ---------------------------------------------------------------------------
# Helpers
# ---------------------------------------------------------------------------
banner() {
  echo
  echo "================================================================"
  echo "  STEP: $*"
  echo "================================================================"
}

pass() {
  echo "  [PASS] $*"
}

info() {
  echo "  [INFO] $*"
}

# run STEP_NAME CMD [ARGS...]
# Echoes the command, executes it, aborts with the step name on failure.
run() {
  local step="$1"; shift
  echo "  + $*"
  if ! "$@"; then
    echo
    echo "FAIL: step '${step}' exited non-zero" >&2
    echo "Command: $*" >&2
    exit 1
  fi
}

# Build the --ssh-user / --ssh-port / --identity-file / --ask-pass /
# --setup-ssh-key flag arrays that get appended to fd commands.
build_ssh_flags() {
  _SSH_FLAGS=()
  [[ -n "${FD_SSH_USER}" ]]  && _SSH_FLAGS+=(--ssh-user "${FD_SSH_USER}")
  [[ -n "${FD_SSH_PORT}" ]]  && _SSH_FLAGS+=(--ssh-port "${FD_SSH_PORT}")
  [[ -n "${FD_IDENTITY}" ]]  && _SSH_FLAGS+=(--identity-file "${FD_IDENTITY}")
  [[ "${FD_ASK_PASS}" == "1" ]] && _SSH_FLAGS+=(--ask-pass)
  # The trailing [[ ]] && ... lines above return non-zero whenever the guard is
  # false. Under `set -e` that would abort the caller, so return success here.
  return 0
}

build_install_flags() {
  build_ssh_flags
  _INSTALL_FLAGS=("${_SSH_FLAGS[@]+"${_SSH_FLAGS[@]}"}")
  [[ -n "${FD_ACME_EMAIL}" ]] && _INSTALL_FLAGS+=(--acme-email "${FD_ACME_EMAIL}")
  [[ "${FD_SETUP_SSH_KEY}" == "1" ]] && _INSTALL_FLAGS+=(--setup-ssh-key)
  # Always point at the locally-built agent binary
  _INSTALL_FLAGS+=(--agent-binary "${BIN_DIR}/fastdeployd")
  return 0
}

# ---------------------------------------------------------------------------
# Working directory (temp dir for fast-deploy.yaml)
# ---------------------------------------------------------------------------
WORK_DIR="$(mktemp -d)"
trap 'rm -rf "${WORK_DIR}"' EXIT
info "Temp working directory: ${WORK_DIR}"

# ---------------------------------------------------------------------------
# Derive a safe compose project name (lowercase, alphanumeric + dash)
# ---------------------------------------------------------------------------
COMPOSE_PROJECT="$(echo "${FD_APP}-production" | tr '[:upper:]' '[:lower:]' | tr -cs 'a-z0-9-' '-' | sed 's/-$//')"

# ---------------------------------------------------------------------------
# STEP 1: Build binaries
# ---------------------------------------------------------------------------
# fd runs on this machine, so it is built for the host platform.
# fastdeployd runs on the VPS, so it MUST be cross-compiled for the server's
# OS/arch (always Linux for the MVP). Shipping a host-native agent binary is the
# classic cause of "Exec format error" on the server, so detect the remote
# architecture and target it explicitly.
banner "1/10  Build bin/fd and bin/fastdeployd"
mkdir -p "${BIN_DIR}"
run "build-fd" go build -o "${BIN_DIR}/fd" "${REPO_ROOT}/cmd/fd"

# Best-effort detection of the server CPU architecture. Falls back to amd64,
# which covers the common cloud VPS case, if the probe connection cannot run.
detect_agent_arch() {
  local uname_m=""
  uname_m="$(ssh -o BatchMode=yes -o ConnectTimeout=10 "${FD_HOST}" 'uname -m' 2>/dev/null || true)"
  case "${uname_m}" in
    x86_64|amd64)        echo "amd64" ;;
    aarch64|arm64)       echo "arm64" ;;
    armv7l|armv6l|arm)   echo "arm" ;;
    "")                  echo "amd64" ;;  # probe failed; assume amd64
    *)                   echo "amd64" ;;  # unknown; assume amd64
  esac
}

AGENT_GOARCH="$(detect_agent_arch)"
info "Building fastdeployd for linux/${AGENT_GOARCH}"
run "build-fastdeployd" env GOOS=linux GOARCH="${AGENT_GOARCH}" \
  go build -o "${BIN_DIR}/fastdeployd" "${REPO_ROOT}/cmd/fastdeployd"
pass "Binaries built: ${BIN_DIR}/fd (host)  ${BIN_DIR}/fastdeployd (linux/${AGENT_GOARCH})"

# ---------------------------------------------------------------------------
# STEP 2: Write fast-deploy.yaml
# ---------------------------------------------------------------------------
banner "2/10  Generate fast-deploy.yaml in ${WORK_DIR}"

# Determine auth method from repo URL
AUTH_METHOD="none"
if [[ "${FD_REPO}" == git@* || "${FD_REPO}" == ssh://* ]]; then
  AUTH_METHOD="server_ssh_key"
fi

cat > "${WORK_DIR}/fast-deploy.yaml" <<EOF
version: "1"

app:
  name: ${FD_APP}

targets:
  production:
    host: ${FD_HOST}
    compose:
      project: ${COMPOSE_PROJECT}
    env:
      profile: production
    routes:
      - host: ${FD_DOMAIN}
        service: ${FD_SERVICE}
        port: ${FD_PORT}
        tls:
          enabled: true
          certResolver: letsencrypt

source:
  type: git
  repo: ${FD_REPO}
  ref: main
  auth:
    method: ${AUTH_METHOD}

compose:
  project: ${FD_APP}
  files:
    - ${FD_COMPOSE_FILE}
  pull: missing
  build: false
  remove_orphans: true

env:
  profile: production
EOF

pass "Wrote ${WORK_DIR}/fast-deploy.yaml"
cat "${WORK_DIR}/fast-deploy.yaml"

# All subsequent fd commands must run from WORK_DIR so they pick up fast-deploy.yaml
cd "${WORK_DIR}"

# ---------------------------------------------------------------------------
# STEP 3: fd info — sanity check config parsing
# ---------------------------------------------------------------------------
banner "3/10  fd info — sanity check config"
run "fd-info" "${FD}" info
pass "Config parsed successfully"

# ---------------------------------------------------------------------------
# STEP 4: fd server install — bootstrap Docker / Traefik / agent on VPS
# ---------------------------------------------------------------------------
banner "4/10  fd server install — bootstrap VPS"

build_install_flags
run "fd-server-install" "${FD}" server install "${FD_HOST}" "${_INSTALL_FLAGS[@]+"${_INSTALL_FLAGS[@]}"}"
pass "Server install completed"

# ---------------------------------------------------------------------------
# STEP 5: fd server info — verify agent + Traefik are running
# ---------------------------------------------------------------------------
banner "5/10  fd server info — verify agent and Traefik"

build_ssh_flags
INFO_OUTPUT="$("${FD}" server info "${FD_HOST}" "${_SSH_FLAGS[@]+"${_SSH_FLAGS[@]}"}" 2>&1)"
echo "${INFO_OUTPUT}"

if echo "${INFO_OUTPUT}" | grep -qi "fastdeployd"; then
  pass "fastdeployd version line found in server info"
else
  echo "WARN: 'fastdeployd' not found in server info output — agent may not be running" >&2
fi

if echo "${INFO_OUTPUT}" | grep -qi "traefik"; then
  pass "Traefik container found in server info"
else
  echo "WARN: 'traefik' not found in server info output — Traefik may not be up yet" >&2
fi

# ---------------------------------------------------------------------------
# STEP 6: fd deploy production
# ---------------------------------------------------------------------------
banner "6/10  fd deploy production"
run "fd-deploy" "${FD}" deploy production "${_SSH_FLAGS[@]+"${_SSH_FLAGS[@]}"}"
pass "Deploy completed"

# ---------------------------------------------------------------------------
# STEP 7: fd status / fd list
# ---------------------------------------------------------------------------
banner "7/10  fd status and fd list"
run "fd-status" "${FD}" status production "${_SSH_FLAGS[@]+"${_SSH_FLAGS[@]}"}"
pass "status OK"
run "fd-list"   "${FD}" list   production "${_SSH_FLAGS[@]+"${_SSH_FLAGS[@]}"}"
pass "list OK"

# ---------------------------------------------------------------------------
# STEP 8: fd logs
# ---------------------------------------------------------------------------
banner "8/10  fd logs production"
# Logs may be long; capture and print the tail only to keep output readable.
LOG_OUTPUT="$("${FD}" logs production "${_SSH_FLAGS[@]+"${_SSH_FLAGS[@]}"}" 2>&1 || true)"
echo "${LOG_OUTPUT}" | tail -40
pass "logs fetched"

# ---------------------------------------------------------------------------
# STEP 9: HTTP/HTTPS smoke test (advisory — never hard-fails)
# ---------------------------------------------------------------------------
banner "9/10  HTTP/HTTPS smoke test (advisory)"

if command -v curl >/dev/null 2>&1; then
  HTTP_CODE="$(curl -s -o /dev/null -w '%{http_code}' --max-time 10 "http://${FD_DOMAIN}/" || true)"
  info "HTTP response code for http://${FD_DOMAIN}/ : ${HTTP_CODE}"
  if [[ "${HTTP_CODE}" =~ ^(200|301|302|303|307|308)$ ]]; then
    pass "HTTP smoke test: got ${HTTP_CODE}"
  else
    echo "  [WARN] HTTP smoke test: unexpected status ${HTTP_CODE} — app may still be starting or DNS not yet propagated"
  fi

  HTTPS_CODE="$(curl -s -o /dev/null -w '%{http_code}' --max-time 15 -k "https://${FD_DOMAIN}/" || true)"
  info "HTTPS response code for https://${FD_DOMAIN}/ : ${HTTPS_CODE}"
  if [[ "${HTTPS_CODE}" =~ ^(200|301|302|303|307|308)$ ]]; then
    pass "HTTPS smoke test: got ${HTTPS_CODE}"
  else
    echo "  [WARN] HTTPS smoke test: unexpected status ${HTTPS_CODE} — TLS cert issuance can take 1-2 minutes after first deploy"
  fi
else
  info "curl not found; skipping HTTP smoke test"
fi

# ---------------------------------------------------------------------------
# STEP 10: Final summary
# ---------------------------------------------------------------------------
banner "10/10  Result"
echo
echo "  ██████╗  █████╗ ███████╗███████╗"
echo "  ██╔══██╗██╔══██╗██╔════╝██╔════╝"
echo "  ██████╔╝███████║███████╗███████╗"
echo "  ██╔═══╝ ██╔══██║╚════██║╚════██║"
echo "  ██║     ██║  ██║███████║███████║"
echo "  ╚═╝     ╚═╝  ╚═╝╚══════╝╚══════╝"
echo
echo "  FastDeploy end-to-end test PASSED"
echo
echo "  App:     ${FD_APP}"
echo "  Host:    ${FD_HOST}"
echo "  Domain:  ${FD_DOMAIN}"
echo "  Repo:    ${FD_REPO}"
echo
echo "  NOTE: TLS cert issuance by Let's Encrypt may lag 1-2 minutes."
echo "  Verify with: curl -v https://${FD_DOMAIN}/"
echo
