# FastDeploy End-to-End Test Runbook

This document explains how to run `scripts/e2e.sh` against a real Ubuntu/Debian VPS to validate the entire FastDeploy flow from build through deployment.

---

## Prerequisites

### Local machine

| Requirement | Notes |
|---|---|
| Go toolchain (1.21+) | `go version` must succeed |
| `ssh` client | Any OpenSSH-compatible client |
| `curl` | Optional; used only for the HTTP smoke test in step 9 |
| Network access to VPS on port 22 | Must be reachable before running the script |

### Remote VPS

| Requirement | Notes |
|---|---|
| Ubuntu 22.04+ or Debian 11+ | The bootstrap installs Docker Engine and Traefik via apt/script |
| Login user is root **or** has passwordless sudo | The install script runs privileged commands. `sudo` with a password is not supported without `--ask-pass` |
| Port 22 open | SSH access |
| Ports 80 and 443 open | Traefik HTTP/HTTPS ingress; required for Let's Encrypt HTTP-01 |
| Fresh server recommended | Existing Docker or Traefik installations may conflict |

### DNS

For TLS certificates to issue, create a DNS **A record** pointing your domain at the VPS IP **before** running the script. Let's Encrypt HTTP-01 validation requires:

- `FD_DOMAIN` resolves to the public IP of `FD_HOST`
- Port 80 is reachable from the internet on that IP

Without a valid DNS record the deploy still succeeds, but the HTTPS smoke test will warn and the cert will not issue until DNS is correct.

---

## Environment Variables

### Required

| Variable | Description | Example |
|---|---|---|
| `FD_HOST` | SSH destination for the VPS. Accepts `user@ip`, `user@hostname`, or an ssh config alias. | `root@203.0.113.10` |
| `FD_DOMAIN` | Public domain for the app route. Must have a DNS A record pointing at the VPS. | `app.example.com` |

### Optional — app configuration

| Variable | Default | Description |
|---|---|---|
| `FD_REPO` | `https://github.com/dockersamples/example-voting-app` | Git repository URL for the test app. Must contain a `docker-compose.yml` (or override `FD_COMPOSE_FILE`). |
| `FD_SERVICE` | `vote` | Name of the Docker Compose service that serves HTTP. Must match a service in the compose file. |
| `FD_PORT` | `80` | Container port that `FD_SERVICE` listens on. |
| `FD_APP` | `e2e-app` | Application name. Used in `fast-deploy.yaml`, compose project names, and server-side paths. |
| `FD_COMPOSE_FILE` | `docker-compose.yml` | Compose file name inside the repository. |

**Note on the default repo.** `dockersamples/example-voting-app` has several services. The defaults `FD_SERVICE=vote FD_PORT=80` wire up the voting frontend. If you prefer a simpler single-service app, substitute your own repo and adjust `FD_SERVICE`/`FD_PORT` accordingly.

### Optional — SSH connection

| Variable | Mapped flag | Description |
|---|---|---|
| `FD_SSH_USER` | `--ssh-user` | SSH login user. Omit if the user is encoded in `FD_HOST` (e.g. `root@...`). |
| `FD_SSH_PORT` | `--ssh-port` | SSH port if not 22. |
| `FD_IDENTITY` | `--identity-file` | Path to the private key to use for authentication. |
| `FD_ASK_PASS` | `--ask-pass` | Set to `1` to enable password authentication. The script prompts once and reuses the password for all SSH calls in the session. |
| `FD_SETUP_SSH_KEY` | `--setup-ssh-key` | Set to `1` to generate a new key pair and install the public key on the server during `server install`. After install the session switches to key auth automatically. |

### Optional — server install

| Variable | Mapped flag | Description |
|---|---|---|
| `FD_ACME_EMAIL` | `--acme-email` | Email address registered with Let's Encrypt. Recommended for production (renewal/expiry notices). When unset, FastDeploy omits the ACME contact entirely and registers an anonymous account — certificates still issue. Do **not** expect a placeholder like `admin@example.com` to work: Let's Encrypt rejects `example.com` and similar reserved domains, which silently blocks issuance. |

---

## Copy-paste Invocations

### Minimal (key auth already configured)

```bash
FD_HOST=root@203.0.113.10 \
FD_DOMAIN=app.example.com \
./scripts/e2e.sh
```

### With password auth

```bash
FD_HOST=root@203.0.113.10 \
FD_DOMAIN=app.example.com \
FD_ASK_PASS=1 \
./scripts/e2e.sh
```

### Switch to key auth during install

```bash
FD_HOST=root@203.0.113.10 \
FD_DOMAIN=app.example.com \
FD_ASK_PASS=1 \
FD_SETUP_SSH_KEY=1 \
./scripts/e2e.sh
```

After this run, SSH sessions use the generated key automatically. You can drop `FD_ASK_PASS` in future runs.

### Full example with all options

```bash
FD_HOST=root@203.0.113.10       \
FD_DOMAIN=app.example.com       \
FD_REPO=https://github.com/dockersamples/example-voting-app \
FD_SERVICE=vote                 \
FD_PORT=80                      \
FD_APP=my-e2e-app               \
FD_SSH_USER=root                \
FD_IDENTITY=~/.ssh/my_key       \
FD_ACME_EMAIL=ops@example.com   \
./scripts/e2e.sh
```

---

## What Each Step Validates

### Step 1 — Build binaries

Builds both binaries into `bin/`. `fd` runs on your machine and is built for the host platform. `fastdeployd` runs on the **VPS**, so it is cross-compiled for the server: the script probes the remote architecture (`uname -m`) and builds with `GOOS=linux` and a matching `GOARCH` (falling back to `amd64` if the probe cannot connect).

This matters because shipping a host-native agent (for example a macOS `arm64` build) to a Linux server produces a cryptic `Exec format error` during install. `fd server install` additionally rejects any agent binary that is not a Linux ELF executable, with a message telling you how to cross-compile.

**Failure means:** compilation error in the local codebase. Fix the build first.

### Step 2 — Generate fast-deploy.yaml

Writes a `fast-deploy.yaml` into a temp directory using the provided environment variables. No interactive prompts.

The generated file has one target (`production`) wired to `FD_HOST`, one route from `FD_DOMAIN` to `FD_SERVICE:FD_PORT` with Let's Encrypt TLS, and a `source.repo` pointing at `FD_REPO`.

**Failure means:** environment variable substitution error (should not occur with valid inputs).

### Step 3 — fd info

Loads and parses `fast-deploy.yaml`, then prints the resolved plan.

**Failure means:** malformed YAML, unknown field, or a validation error in config parsing. Inspect the printed config and check that all required fields are present and correctly typed.

### Step 4 — fd server install

SSHes into `FD_HOST` and runs the bootstrap sequence:
- Installs Docker Engine (if absent)
- Installs `docker compose` plugin
- Deploys the Traefik container (`traefik:v3.6`, with Let's Encrypt configured if `FD_ACME_EMAIL` is set)
- Copies the locally-built `fastdeployd` binary to the server
- Starts the `fastdeployd` daemon

**Traefik version:** the stack pins `traefik:v3.6` or newer. Earlier Traefik releases hard-code Docker API version 1.24, which Docker Engine 28+/29+ reject (`client version 1.24 is too old`); the Docker provider then loads zero routers and every route returns 503. v3.6 negotiates the API version automatically. Do not downgrade the image below v3.6.

**Failure means:** SSH connectivity problem, insufficient privileges on the server, apt/package installation failure, or the server OS is not Ubuntu/Debian.

**Password auth:** if the VPS only accepts passwords, set `FD_ASK_PASS=1`. The `--ask-pass` flag causes `fd` to use SSH_ASKPASS mode, prompting once. All subsequent SSH calls in the same script run reuse that credential.

### Step 5 — fd server info

Queries the running server for the `fastdeployd` version and the Traefik compose stack status.

**Failure means:** the agent was not started or the server install did not complete. Check the output of step 4 for errors.

The step emits a `[WARN]` (not a hard failure) if "fastdeployd" or "traefik" are absent from the output — useful for diagnosing a partial install.

### Step 6 — fd deploy production

Clones the repository on the VPS, generates the Traefik routing override, and runs `docker compose up -d`.

**Failure means:** git clone failure (wrong repo URL, missing auth for private repos), compose pull/build error, or port conflict on the server. Check the deploy output for the specific Docker or git error.

**Private repos:** if `FD_REPO` is a private SSH repository (`git@...`), the server needs a deploy key. After step 4 (install), run:
```bash
bin/fd server git-key create "${FD_HOST}" --app "${FD_APP}"
bin/fd server git-key show   "${FD_HOST}" --app "${FD_APP}"
```
Add the printed public key to the repository's deploy keys, then re-run step 6.

### Step 7 — fd status / fd list

Runs `docker compose ps` on the server and verifies the command exits 0.

**Failure means:** the compose stack is not up or the agent cannot communicate. Check that the containers started cleanly (look at step 6 output and run `fd logs production` manually).

### Step 8 — fd logs

Fetches the last 40 lines of `docker compose logs` for the production stack.

**Failure means:** compose stack not found. This step uses `|| true` so it never hard-fails the script, but missing or error-filled log output indicates the containers did not start properly.

### Step 9 — HTTP/HTTPS smoke test

Issues `curl` requests to `http://FD_DOMAIN/` and `https://FD_DOMAIN/` and prints the HTTP status code. This step is **advisory only** — it never causes the script to fail.

| Status | Meaning |
|---|---|
| 200, 30x | Service is reachable and responding |
| 000 (connection refused) | App not yet accepting connections — may still be starting |
| Non-2xx/30x on HTTPS | TLS cert likely still issuing; wait 1-2 min and retry |

**HTTP→HTTPS redirect:** for any route with `tls.enabled: true`, FastDeploy publishes a companion router on the HTTP entrypoint that 301-redirects to HTTPS. A plain `http://` request to the domain therefore returns `301`, not the page. The ACME HTTP-01 challenge still works because Traefik serves challenge requests ahead of user routers. (Note: a redirect cannot fix *mixed-content* warnings caused by an app hard-coding `http://` URLs for third-party assets in its own HTML — that is an application bug, not an ingress one.)

TLS certificate issuance by Let's Encrypt can take 1-2 minutes after the first deploy. Re-run after waiting:
```bash
curl -v https://${FD_DOMAIN}/
```

If a plain-HTTP check returns an unexpected 503 with an HTML body from your *local* machine while `https://` works, suspect an intermediary on your network (corporate/proxy interception of port 80). Verify the redirect directly on the server instead:
```bash
ssh "${FD_HOST}" 'curl -sI -H "Host: ${FD_DOMAIN}" http://127.0.0.1/'   # expect: 301 + Location: https://...
```

### Step 10 — PASS summary

Prints a summary of the run. Reaching this step means all preceding hard steps exited 0.

---

## Manual Fallback Sequence

Run these commands by hand if you prefer not to use the script or need to debug individual steps. Set the same env vars as above, then run from the repo root.

```bash
# 0. Build
go build -o bin/fd          ./cmd/fd
go build -o bin/fastdeployd ./cmd/fastdeployd

# 1. Write fast-deploy.yaml (or create manually — see below)
mkdir -p /tmp/my-e2e && cd /tmp/my-e2e
cat > fast-deploy.yaml <<'YAML'
version: "1"

app:
  name: e2e-app

targets:
  production:
    host: root@203.0.113.10
    compose:
      project: e2e-app-production
    env:
      profile: production
    routes:
      - host: app.example.com
        service: vote
        port: 80
        tls:
          enabled: true
          certResolver: letsencrypt

source:
  type: git
  repo: https://github.com/dockersamples/example-voting-app
  ref: main
  auth:
    method: none

compose:
  project: e2e-app
  files:
    - docker-compose.yml
  pull: missing
  build: false
  remove_orphans: true

env:
  profile: production
YAML

# 2. Verify config
/path/to/bin/fd info

# 3. Bootstrap the server
/path/to/bin/fd server install root@203.0.113.10 \
  --agent-binary /path/to/bin/fastdeployd \
  --acme-email ops@example.com

# 4. Verify server
/path/to/bin/fd server info root@203.0.113.10

# 5. Deploy
/path/to/bin/fd deploy production

# 6. Check status
/path/to/bin/fd status production
/path/to/bin/fd list   production

# 7. Tail logs
/path/to/bin/fd logs production

# 8. Smoke test
curl -v http://app.example.com/
curl -vk https://app.example.com/
```

---

## Notes and Caveats

### Password authentication (`--ask-pass`)

Set `FD_ASK_PASS=1` to use `--ask-pass`. The flag causes `fd` to use `SSH_ASKPASS` mode: the SSH client calls back into the `fd` binary to obtain the password, which `fd` reads from the environment. The password is prompted once per script invocation and is not stored anywhere. This works for root-password-only VPS instances.

### Switching to key auth (`--setup-ssh-key`)

Set `FD_SETUP_SSH_KEY=1` on the first run to have `fd server install` generate an Ed25519 key pair (stored in `~/.config/fast-deploy/keys/`), copy the public key to `~/.ssh/authorized_keys` on the server, and switch the active identity. After this run you can omit `FD_ASK_PASS` and `FD_SETUP_SSH_KEY` in future runs.

### Non-root login with passwordless sudo

If the server login user is not root, it must have passwordless sudo (i.e. `NOPASSWD:ALL` in `/etc/sudoers`). The install script prepends `sudo` to privileged commands automatically when the login user is not root. Passworded sudo is not supported.

### TLS / DNS timing

- Let's Encrypt HTTP-01 requires `FD_DOMAIN` to resolve to the VPS IP at the time of the first deploy.
- Certificate issuance typically completes within 1-2 minutes of the first successful deploy.
- Until the cert is issued, HTTPS connections will see a self-signed or missing certificate.
- If the domain does not resolve or ports 80/443 are firewalled, Traefik will retry indefinitely but will not succeed. Check your DNS record and firewall rules first.

### Re-running the script

The script is idempotent for `server install` (it will update/re-upload the agent binary) and for `deploy` (it will re-deploy the latest commit). It is safe to re-run after fixing a failure.

### Private / SSH repositories

If `FD_REPO` is a private SSH repository (`git@github.com:...`), the deploy will fail at the git clone step unless a deploy key is configured. After `server install`, set it up:

```bash
# Generate a key on the server for this app
bin/fd server git-key create "${FD_HOST}" --app "${FD_APP}"

# Print the public key to add to the repo's deploy keys
bin/fd server git-key show   "${FD_HOST}" --app "${FD_APP}"

# Verify the key works
bin/fd server git-test "${FD_HOST}" --app "${FD_APP}" --repo "${FD_REPO}"
```

Add the printed public key to your repository's deploy keys (GitHub: Settings > Deploy keys), then re-run the deploy.
