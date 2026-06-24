# Implementation Plan for Next Agent

Status: draft build plan.

This document is intentionally prescriptive. Use it to start implementation without re-litigating the product shape.

## Product Decisions Already Made

- Primary CLI command: `fd`.
- Required long alias: `fast-deploy`.
- Transport: SSH only for MVP.
- Server model: one FastDeploy agent/runtime per VPS.
- Reverse proxy: one global Traefik per VPS.
- Project runtime: normal Docker Compose projects.
- Project config uses named `targets`, not a single top-level `server`.
- App source: Git clone/pull on the server.
- Secrets: stored outside Git in the FastDeploy server store.
- Rollback: not MVP.
- Web dashboard: not MVP.

## Core Architecture

Build two binaries or one binary with two modes:

- local CLI mode: user runs `fd ...`;
- server agent mode: SSH invokes `fastdeployd ...` or `fd agent ...` on the VPS.

The local CLI validates `fast-deploy.yaml`, prepares a structured request, opens SSH, and invokes the server command.

The server side is a **stateless helper binary**, not a long-running daemon. It is
invoked once per SSH command, does its work, and exits. It never opens a public
port. This matches the "no public agent HTTP ports" constraint and keeps the
attack surface minimal.

There are therefore **two transports over the same SSH connection**, and this is
intentional:

- raw shell during bootstrap, before the binary exists on the server
  (`fd server install` installs packages and copies the binary using plain
  shell commands);
- a structured, versioned payload for every command after the binary is in
  place (`fd deploy`, `fd status`, ...).

The structured payload must carry a protocol version. The local `fd` may be
newer than the installed server binary; on version skew, prefer a clear error
that tells the user to run `fd server install` to update the server binary,
rather than failing deep inside a command.

The server command performs privileged or server-local work:

- bootstrap packages;
- install Docker/Compose where needed;
- create `/var/lib/fast-deploy`;
- create Docker network `fastdeploy_proxy`;
- write/start Traefik Compose stack;
- clone/pull app repositories;
- write generated Compose override files;
- run `docker compose`;
- read status/logs;
- manage env/secrets and Git deploy keys.

## Recommended Repo Structure

Start with something like:

```text
cmd/fd/
cmd/fastdeployd/
internal/config/
internal/ssh/
internal/agent/
internal/compose/
internal/traefik/
internal/secrets/
internal/git/
internal/state/
schemas/
docs/
```

Go is a strong fit for this tool because it produces static binaries and works well for CLI/server utilities. If choosing another language, preserve the architecture and command contract.

## MVP Milestones

### 1. Config Parser and Validator

Implement:

- read `fast-deploy.yaml`;
- validate against `schemas/fast-deploy.schema.json`;
- apply defaults;
- merge target-specific overrides into a normalized deployment plan;
- produce normalized config;
- reject invalid app names, invalid routes, and unsafe Compose paths locally;
  missing Compose files are rejected server-side after checkout.

Important: route `name` is optional. Generate a stable name when absent.

Target overrides are intentionally part of the contract. Top-level `source`, `compose`, `routes`, and `env` are defaults. `targets.<name>.source`, `targets.<name>.compose`, `targets.<name>.routes`, and `targets.<name>.env` may override them for different environments.

This matters for production/staging/dev isolation on the same VPS:

- automatically computed per-target app directories;
- different `compose.project`;
- different `env.profile`;
- different routes/domains;
- optionally different Git refs or Compose profiles.

### 2. CLI Command Surface

Implement stubs first:

```bash
fd init
fd info
fd deploy [target]
fd list <target>
fd status <target>
fd logs <target>
fd restart <target>
fd stop <target>
fd env push <target> <file>
fd env list <target>
fd secret set <target> <key>
fd server init <host-or-server>
fd server info <host-or-server>
fd server install <host>
fd server install <host> --ask-pass
fd server install <host> --ask-pass --setup-ssh-key
fd server git-key create <host-or-server> --app <app>
fd server git-key show <host-or-server> --app <app>
fd server git-test <host-or-server> --app <app>
fd help
fd help <command>
fd server help
```

Make `fast-deploy` call the same code path.

`fd init` is the project wizard. It creates or updates `fast-deploy.yaml` by asking for app name, targets, Git source, Compose files, routes, domain names, and TLS preference.

`fd init -template <angular|react|vue>` is the static frontend shortcut. It still prompts for project-specific deployment values, but it writes the standard `Dockerfile`, `docker-compose.yml`, `nginx.conf`, `.dockerignore`, and `fast-deploy.yaml` for a production nginx-served SPA. The generated service is `web:80`, uses `compose.build: true`, and does not publish host ports.

`fd server init <host-or-server>` is the server wizard. It should wrap the lower-level SSH bootstrap, Docker/Traefik install, SSH key setup, and Git deploy key flow. The user should not need to remember the advanced command sequence for normal use.

`fd info` is local-only project information. `fd server info <host-or-server>` connects to the server and reports runtime health.

### 3. SSH Transport

Use OpenSSH behavior as the primary auth model:

- host aliases from `~/.ssh/config`;
- SSH agent;
- default keys;
- `--identity-file`;
- `--ssh-user`;
- `--ssh-port`;
- `--ask-pass` for interactive password auth if feasible.

Do not store server passwords.

Password auth is required for the first-time VPS flow. `--ask-pass` should prompt interactively and use the password for that SSH session only.

`--setup-ssh-key` should install a selected public key into the remote user's `~/.ssh/authorized_keys`, then verify a second connection can use key auth. If the user does not provide `--identity-file`, generate a FastDeploy-managed local key under the user's home directory.

`targets.<name>.host` in config may be an SSH alias. Keep local auth details out of shared project config.

### 4. Server Install

`fd server init <host-or-server>` should:

- resolve `<host-or-server>` as a raw SSH host, OpenSSH alias, or saved FastDeploy server profile;
- ask for host/user/port if missing;
- ask for SSH auth method;
- support password login through `--ask-pass`-equivalent prompting;
- offer to install an SSH public key for future passwordless access;
- run the lower-level install flow;
- if run inside a project, optionally ask whether to connect an existing target to this server;
- ask whether the Git repository is private;
- optionally create/show/test the server-side Git deploy key;
- print the next useful command, such as `fd init` or `fd deploy <target>` when a project target is configured.

`fd server install <host>` is the lower-level non-wizard command used by `fd server init`. It should:

- connect over SSH;
- check OS family;
- install Docker Engine and Docker Compose plugin;
- create FastDeploy directories;
- create deploy user if requested later;
- create Docker network `fastdeploy_proxy`;
- install/start Traefik stack;
- install/copy `fastdeployd`;
- verify `docker compose version`;
- write server state.

Start with Ubuntu/Debian support. Fail clearly on unsupported OS.

### 5. Traefik Bootstrap

Generate a Traefik Compose stack with:

- ports `80:80` and `443:443`;
- Docker provider enabled;
- `exposedByDefault=false`;
- provider network `fastdeploy_proxy`;
- file provider for dynamic TLS certificates/options;
- ACME storage at `/var/lib/fast-deploy/traefik/acme.json`, created with mode
  `0600` (Traefik refuses to use it otherwise);
- default resolver name `letsencrypt`.

Support server-level resolver setup:

- ACME HTTP challenge;
- ACME TLS challenge;
- ACME DNS challenge later;
- custom certificates through dynamic file config later.

For MVP, implement HTTP challenge first.

### 6. Git Source Access

Implement `source.auth.method`:

- `none`;
- `server_ssh_key`;
- `ssh_agent_forwarding`;
- `https_token`.

MVP priority:

1. `none` for public repos.
2. `server_ssh_key` for private repos.

For `server_ssh_key`:

- generate an ed25519 key on the server per app;
- store under `/var/lib/fast-deploy/secrets/git/<app>/`;
- print public key with `fd server git-key show <host-or-server> --app <app>`;
- use it for `git clone` and `git pull`;
- never copy the private key to the local machine.

For `https_token`, store the token as a FastDeploy secret and avoid printing it.

### 7. Deploy Flow

For `fd deploy [target]`:

1. Load and validate config locally.
2. Resolve the target from `targets.<target>`.
3. Merge global defaults with target-specific overrides.
4. Connect to that target over SSH.
5. Validate the normalized deployment plan on server again.
6. Check Git auth.
7. Compute the target app directory, defaulting to `/var/lib/fast-deploy/apps/<app.name>/<target.name>` unless an advanced `app_dir` override exists.
8. Clone or fetch repo into the computed target app directory.
9. Checkout the normalized `source.ref`.
10. Validate normalized Compose files exist.
11. Check required env keys for the normalized `env.profile`.
12. Generate the deployment env file for the target profile by merging the
    pushed env profile (`fd env push`) with individually set secrets
    (`fd secret set`) from the server store. Individual secrets win on key
    conflict. This single generated file is what the override references.
13. Generate Compose override with Traefik labels for normalized routes.
14. Run `docker compose pull` according to policy.
15. Optionally run `docker compose build`.
16. Run `docker compose up -d --remove-orphans`.
17. Save deployment state.
18. Return status summary.

Do not mutate the app's original `docker-compose.yml`.

**Concurrency.** Before step 1 on the server, acquire a per-target lock, for
example `/var/lib/fast-deploy/state/<app>/<target>.lock`. Two concurrent
`fd deploy` runs against the same target must not interleave `git` and
`docker compose` operations. If the lock is held, fail fast with a clear
message naming the holder.

**Failure semantics (MVP, no rollback).** The deploy is not transactional, and
that is acceptable for MVP, but the behavior must be defined:

- if any step before `docker compose up` fails (git, env check, override
  generation), abort and leave the previously running stack untouched;
- generate the override and env file to temporary paths and move them into
  place only once generation succeeds, so a failed deploy never leaves a
  half-written override that a later command would pick up;
- if `docker compose up` itself fails, do not tear down the project; report the
  failure and leave Compose in whatever state it reached, so the operator can
  inspect it. Rollback to the previous release is explicitly post-MVP.

### 8. Compose Override Generation

Generate:

- shared network attachment for routed services;
- `traefik.enable=true`;
- `traefik.docker.network=fastdeploy_proxy`;
- router rule from host and optional path prefix;
- entrypoint based on TLS;
- service load balancer port;
- TLS labels when enabled;
- middleware labels when configured;
- `env_file` pointing to FastDeploy generated env file when an env profile exists.
- distinct generated paths per target, for example `/var/lib/fast-deploy/generated/<app>/<target>/compose.override.yml`.

The generated file should live under:

```text
/var/lib/fast-deploy/generated/<app>/<target>/compose.override.yml
```

Caution: Compose merges `labels` and `networks` as **lists/maps across files**,
appending rather than replacing. Two gotchas follow:

- adding `networks: [default, fastdeploy_proxy]` in the override to a service
  that originally declared only a custom network will also attach the implicit
  `default` network. Read the service's existing networks before generating,
  and only add what is missing.
- generated router/service label names must be unique per app+target (include
  both in the Traefik router/service name) so two targets of the same app on
  one server never collide.

This merge behavior is the most likely source of "works, but not as expected"
bugs, so it deserves a dedicated test.

### 9. Env and Secret Store

Implement simple server-side file storage first:

```text
/var/lib/fast-deploy/env/<app>/<profile>.env
/var/lib/fast-deploy/secrets/
```

Permissions must be restrictive.

`fd env push` and `fd secret set` write into the **same logical profile**, not
two disconnected stores. `env push` replaces the bulk profile file;
`secret set` upserts a single key into the profile's secret overlay. At deploy
time both are merged into one generated env file (see Deploy Flow step 12),
which is the only thing the generated Compose override references through
`env_file`. There is no separate injection path for individually set secrets —
if that link is missing, `fd secret set` silently has no effect, so it must be
wired explicitly.

Commands:

- `fd env push <target> <file>`;
- `fd env list <target>`;
- `fd secret set <target> <key>`.

Never log secret values.

### 10. Status and Logs

Implement:

- `fd list`: read FastDeploy state and Docker Compose project list;
- `fd status <target>`: show app state, containers, routes, commit/ref, env profile on the selected target;
- `fd logs <target>`: proxy to `docker compose logs` on the selected target.

Use the same Compose file stack and project name as deploy.

## Design Constraints

- Do not require app code changes.
- Do not require apps to expose host ports.
- Do not commit real env files.
- Do not store VPS passwords.
- Do not require public agent HTTP ports.
- Keep `fast-deploy.yaml` portable and project-oriented.
- Keep user-specific SSH details in OpenSSH config or CLI flags.
- Do not model password auth inside `fast-deploy.yaml`.

## First Implementation Target

Build a vertical slice:

1. `fd init` runs a guided wizard and writes a usable `fast-deploy.yaml`.
2. `fd init -template react` writes a usable static frontend scaffold without hand-written Docker, Compose, or nginx config.
3. `fd info` explains the generated local config.
4. `fd server init root@example.com` can prepare an already reachable Ubuntu server and guide SSH key setup.
5. `fd deploy production` can deploy a public Git repo over SSH using `targets.production`.
6. Generated Traefik labels expose one route with Let's Encrypt HTTP challenge.
7. `fd server info root@example.com`, `fd status production`, and `fd logs production` work.
8. `fast-deploy deploy` behaves exactly like `fd deploy`.

After that, implement private repo deploy key automation inside `fd server init`.
