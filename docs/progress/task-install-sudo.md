# Task: Fix non-root install via $SUDO prefix

## What was broken
`BuildInstallScript` used `exec sudo sh -s <<'FASTDEPLOY_SUDO' ... FASTDEPLOY_SUDO` for
non-root users. The heredoc body came from `sudoScriptWithoutBinary()`, which just printed
an error and exited 1. Non-root installs never actually installed anything.

The script is piped to `sh -s` over a non-interactive SSH session (stdin is the script
itself), so interactive sudo password prompts are impossible.

## Changes made

### internal/server/install.go
- Replaced the broken `if [ "$(id -u)" -ne 0 ]; then exec sudo sh -s ...` block with a
  `$SUDO` variable detection block:
  - Root → `SUDO=` (empty)
  - Non-root with passwordless sudo → `SUDO="sudo"`
  - Non-root without passwordless sudo → fail fast with a clear message
- Removed the now-unused `sudoScriptWithoutBinary()` Go function.
- Prefixed all privileged commands with `$SUDO`:
  - `apt-get update/install`, `install -m 0755 -d /etc/apt/keyrings`
  - `gpg --dearmor ...` (curl stays unprivileged, piped into `$SUDO gpg`)
  - `chmod a+r /etc/apt/keyrings/docker.gpg`
  - Writing docker.list: changed `echo ... > /etc/apt/...` to `echo ... | $SUDO tee ... >/dev/null`
  - `docker compose version`
  - `install -d -m 0755 "$FASTDEPLOY_ROOT/..."`, `touch`/`chmod` for acme.json
  - `docker network inspect ... || docker network create ...`
  - Agent binary write: `base64 -d <<'FASTDEPLOY_AGENT' | $SUDO tee "$AGENT_PATH" >/dev/null`
  - `chmod 0755 "$AGENT_PATH"`
  - Traefik compose write: `$SUDO tee "$FASTDEPLOY_ROOT/traefik/docker-compose.yml" >/dev/null <<FASTDEPLOY_TRAEFIK`
  - `docker compose ... up -d`
- The `authorized_keys` block is NOT prefixed — it uses `$HOME/.ssh` which must remain
  the connecting user's home directory.
- The final `"$AGENT_PATH" version` and completion echo are NOT prefixed.

### internal/server/install_test.go
- Added `TestBuildInstallScriptSudoHandling` which asserts:
  - Script contains `if [ "$(id -u)" -eq 0 ]; then` and `SUDO=`
  - Script contains `sudo -n true` (passwordless sudo probe)
  - Script contains `passwordless sudo` in the error message
  - Script does NOT contain `exec sudo sh -s`
  - Agent binary write uses `| $SUDO tee "$AGENT_PATH" >/dev/null`

## Test result
`go test ./internal/server/` — PASS (0.529s)
