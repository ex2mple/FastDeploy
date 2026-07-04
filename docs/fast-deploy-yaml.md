# `fast-deploy.yaml` Specification

Status: draft MVP.

This document defines the first stable contract between a project repository, the local `fd` CLI, and the server-side FastDeploy agent.

## Goals

FastDeploy should deploy a broad class of Docker Compose projects without forcing the application to know about FastDeploy.

The project keeps its normal `docker-compose.yml`. FastDeploy reads `fast-deploy.yaml`, pulls code on the server, stores secrets separately, generates a small Compose override, and runs Docker Compose with a stable project name.

## Non-Goals for MVP

- Rollback.
- Web dashboard.
- Multi-server orchestration.
- Kubernetes.
- Application-specific database management.
- Requiring projects to use a FastDeploy SDK.

## Scope and Positioning

FastDeploy is a self-hosted deploy tool, in the same family as Kamal, Dokku,
CapRover, Coolify, and Dokploy. It is **not** a CI system and does not compete
with GitHub Actions / GitLab CI. That distinction is load-bearing for the whole
design, so it is stated here explicitly.

A CI system orchestrates steps (build, test, run a script). It assumes the
deployment *target* already exists: a VPS with Docker installed, a reverse proxy
configured, TLS issued, networks created, secrets in place, SSH wired up. CI
does not create that environment — you write `ssh user@host 'docker compose up'`
yourself and maintain all that glue by hand.

FastDeploy's value is exactly that missing layer:

- **Environment bootstrap.** `fd server init` takes a bare Ubuntu VPS to a
  working host (Docker, one global Traefik, TLS, shared proxy network,
  directories, deploy key) through one guided wizard. This is the headline
  feature and the main differentiator. CI has no equivalent.
- **Convention over glue.** Generated Compose override, fixed server filesystem
  layout, and per-target isolation (production/staging/dev on one VPS) mean the
  user does not hand-write deploy scripts, Traefik labels, or env wiring.
- **Local-first.** `fd deploy production` runs from a laptop over SSH. No CI
  account, no runner, no push required to deploy.

The `git push -> deploy` loop on its own is commodity — a short CI workflow
covers it. So the deploy mechanics are table stakes, not the product. Build
effort should be weighted toward the bootstrap/init experience and the
conventions; under-investing there and over-investing in the deploy loop would
reduce FastDeploy to a worse hand-rolled CI step.

FastDeploy composes with CI rather than replacing it: a GitHub Actions job may
call `fd deploy <target>` as its final step.

Relative to the closest neighbor, Kamal: FastDeploy is **Compose-native** (it
deploys existing `docker-compose.yml` projects rather than role-based single
images), ships a bundled Traefik with **multiple isolated targets per VPS**, and
leads with guided `init` / `server init` wizards. Relative to Coolify/Dokploy:
FastDeploy is CLI-first and intentionally has no web dashboard for MVP.

## CLI Naming

The primary command is:

```bash
fd
```

The long alias is required:

```bash
fast-deploy
```

Both commands must expose the same behavior. This mirrors the practical pattern where users can choose either a short daily command or a descriptive long command.

## Transport

MVP uses SSH transport.

The local CLI connects to the selected target host over SSH and invokes the server-side agent command. The agent should not expose a public HTTP API in MVP.

Expected shape:

```bash
fd deploy production
```

Internally:

```text
local fd -> ssh root@example.com -> fastdeployd deploy <payload>
```

The exact wire format is implementation-specific, but it should be structured, versioned, and machine-readable.

The server side is a stateless helper binary, not a daemon: it is invoked once
per SSH command and exits, and never opens a listening port. Note that two
transports share the SSH connection by design — raw shell during first-time
bootstrap (before the binary exists on the server) and the structured payload
for every later command. The structured payload is versioned; if the local `fd`
is newer than the installed server binary, fail with a clear "run `fd server
install` to update the server" message rather than deep inside the command.

## Servers vs Targets

A server is a VPS or machine. A target is a named deployment environment for one project, such as `production`, `staging`, or `dev`.

One server can host many targets from one or many projects. For example, `production`, `staging`, and `dev` may all point to the same prepared VPS if their domains, Compose project names, and app directories are distinct.

`fd server init <host-or-server>` is the recommended interactive server setup flow. It should ask the user the necessary questions, then run the lower-level setup steps automatically.

`fd server install <host>` prepares a VPS once:

- installs runtime dependencies;
- installs or updates the FastDeploy agent;
- configures Docker, Traefik, directories, and permissions.

`fd deploy <target>` deploys this project to a named target from `fast-deploy.yaml`.

That is why the project config should not have a single top-level `server` object. It should have named `targets`, and each target points to a server host or SSH alias:

```yaml
targets:
  production:
    host: my-vps
    compose:
      project: my-api-production
    env:
      profile: production

  staging:
    host: my-vps
    source:
      ref: develop
    compose:
      project: my-api-staging
      profiles:
        - staging
    env:
      profile: staging
```

Then:

```bash
fd server init my-vps
fd deploy production
fd status production
fd logs production
```

This keeps the server bootstrap step separate from the project deployment contract. Running `fd server init my-vps` prepares the VPS. Running `fd deploy production` deploys the current project to the target that happens to reference `my-vps`.

If the server is already prepared, `fd server init` is not required for every project. Add or select a target that points to that server and run `fd deploy <target>`.

## SSH Access to VPS

FastDeploy does not store VPS passwords in `fast-deploy.yaml`.

The local CLI should use the user's normal OpenSSH environment first:

- `~/.ssh/config` host aliases;
- SSH agent identities;
- default private keys;
- explicit CLI options.

Recommended command shapes:

```bash
fd server init my-vps
fd server install my-vps
fd server install root@example.com --identity-file ~/.ssh/prod_ed25519
fd server install root@example.com --ask-pass
fd server install root@example.com --ask-pass --setup-ssh-key
fd deploy production --identity-file ~/.ssh/prod_ed25519
```

Rules:

- SSH key auth is the preferred path.
- Password auth must be supported through an interactive prompt for first-time VPS access.
- Passwords must never be written to project files, local config, logs, or server state.
- `--setup-ssh-key` should upload a public key into the remote user's `~/.ssh/authorized_keys` so future commands can use key auth.
- If no key is specified, `--setup-ssh-key` may generate a FastDeploy-managed local key under the user's home directory, for example `~/.fast-deploy/keys/<target-or-host>_ed25519`.
- `fd server install` may require root or sudo privileges because it installs Docker, Traefik, directories, and system services.
- Non-root deploy users are preferred after bootstrap. The install flow should be able to prepare a deploy user with the required Docker permissions.
- `targets.<name>.host` may be an OpenSSH alias. This keeps local usernames, ports, jump hosts, and identity files outside the shared project config.

Example local SSH config:

```sshconfig
Host my-vps
  HostName 203.0.113.10
  User deploy
  IdentityFile ~/.ssh/my-vps-ed25519
```

Then project config can stay clean:

```yaml
targets:
  production:
    host: my-vps
```

First-time password setup flow through the recommended wizard:

```bash
fd server init root@203.0.113.10
```

The wizard should ask:

- server host or SSH alias;
- SSH username when not included in the host;
- SSH port when not `22`;
- whether to connect with an existing SSH key, SSH agent, or password;
- whether to install an SSH public key for future passwordless access;
- whether to install/update Docker, Compose, Traefik, and the FastDeploy agent;
- whether to create/show/test a Git deploy key for the app;
- which Traefik TLS resolver strategy to use initially.

If the command is run inside a project, it may offer to use or update one of the project's targets, but this must be explicit. Server initialization should not silently create a target named after the server setup argument.

Equivalent low-level password setup flow:

```bash
fd server install root@203.0.113.10 --ask-pass --setup-ssh-key --target production
```

Expected behavior:

1. Prompt for the SSH password.
2. Connect to the VPS with that password.
3. Install the FastDeploy runtime.
4. Add the selected public key to `authorized_keys`.
5. Verify that a second SSH connection works without password.
6. Optionally write or update `targets.production.host` in `fast-deploy.yaml` when the command is run inside a project and `--target production` is provided.

If the user does not pass `--setup-ssh-key`, password auth is only used for that command. Later commands must either ask for the password again with `--ask-pass` or use some other configured SSH auth method.

## Git Access from Server

Git access is separate from local SSH access. The VPS must be able to fetch the repository during deploy.

Supported MVP methods:

| Method | Description | Good For |
| --- | --- | --- |
| `none` | Public repository or already accessible remote. | Public repos. |
| `server_ssh_key` | FastDeploy creates or uses a deploy key on the VPS. User adds the public key to GitHub/GitLab/etc. | Private repos, recommended MVP default. |
| `ssh_agent_forwarding` | Local SSH agent is forwarded during deploy and Git uses the caller's key. | Quick setup, less durable automation. |
| `https_token` | Git HTTPS token is stored in the server secret store. | Hosts where deploy keys are inconvenient. |

Recommended private repo flow:

```bash
fd server git-key create my-vps --app my-api
fd server git-key show my-vps --app my-api
# Add the printed public key as a read-only deploy key in the Git host.
fd server git-test my-vps --app my-api
fd deploy production
```

`source.auth.method` records which strategy the server should use.

For `server_ssh_key`, the private key lives on the VPS under FastDeploy-managed permissions and is never committed to the repository.

For `https_token`, the token is uploaded with a secret command and referenced by name:

```bash
fd secret set production GIT_TOKEN
```

The token value must not be written into `fast-deploy.yaml`.

## Server Runtime

`fd server install` prepares the VPS:

- Docker Engine;
- Docker Compose plugin;
- global Docker network for the reverse proxy;
- Traefik container;
- FastDeploy server agent;
- persistent state directory;
- per-project secret/env storage.

It should also configure the baseline Traefik TLS strategy for the server. Per-route config in `fast-deploy.yaml` can then reference a resolver by name.

Recommended server layout:

```text
/etc/fast-deploy/
  agent.yaml
  traefik/

/var/lib/fast-deploy/
  apps/
  env/
  generated/
  secrets/
  state/
  traefik/
```

## Reverse Proxy Model

Only Traefik publishes public ports:

- `80`;
- `443`;
- optional private/admin dashboard port, disabled by default.

Application services should not publish public host ports for normal HTTP traffic. FastDeploy connects the routed service to the shared proxy network and applies generated Traefik labels.

The generated override follows the current Compose behavior where multiple `-f` files are combined in order and later files override or add to earlier files. Deployment should run with a stable Compose project name.

Example command shape:

```bash
docker compose \
  -p my-api \
  -f docker-compose.yml \
  -f /var/lib/fast-deploy/generated/my-api/compose.override.yml \
  up -d --remove-orphans
```

## Generated Traefik Labels

For this route:

```yaml
routes:
  - name: api
    host: api.example.com
    service: backend
    port: 8080
    tls:
      enabled: true
      certResolver: letsencrypt
```

FastDeploy generates an override similar to:

```yaml
services:
  backend:
    networks:
      - default
      - fastdeploy_proxy
    labels:
      - traefik.enable=true
      - traefik.docker.network=fastdeploy_proxy
      - traefik.http.routers.my-api-api.rule=Host(`api.example.com`)
      - traefik.http.routers.my-api-api.entrypoints=websecure
      - traefik.http.routers.my-api-api.tls=true
      - traefik.http.routers.my-api-api.tls.certresolver=letsencrypt
      - traefik.http.services.my-api-api.loadbalancer.server.port=8080

networks:
  fastdeploy_proxy:
    external: true
```

Traefik itself should be configured with Docker provider discovery disabled by default, so only explicitly labeled services are exposed.

## Secret and Env Model

Code and secrets are separate.

MVP default:

- code is pulled on the server from Git;
- secret/env values are pushed through `fd env push` or `fd secret set`;
- secrets are stored in the FastDeploy server store, outside the Git working tree;
- generated env files are referenced by the generated Compose override;
- `.env.example` may live in Git, real `.env.production` should not.

`fd env push` and `fd secret set` are not two separate delivery paths. They both
feed one logical env profile on the server: `env push` replaces the bulk file,
`secret set` upserts a single key. At deploy time FastDeploy merges them into a
single generated env file and references only that file from the generated
Compose override via `env_file`. Individually set secrets win on key conflict.
There is no second injection mechanism, so a secret that is set but not merged
into the generated file will never reach the container.

Example commands:

```bash
fd env push production .env.production
fd secret set production DATABASE_PASSWORD
```

`env.profile` in `fast-deploy.yaml` selects which server-side env profile is used during deployment.

## Compose Philosophy

FastDeploy should not understand application internals.

Databases, queues, workers, object storage emulators, migrations, and app services remain normal Docker Compose services. FastDeploy is responsible for:

- fetching the source;
- selecting compose files;
- selecting a compose project name;
- injecting env/secrets;
- attaching routed services to Traefik;
- running Compose lifecycle commands;
- reporting status and logs.

## Top-Level Schema

```yaml
version: "1"
app: {}
targets: {}
source: {}
compose: {}
routes: []
env: {}
hooks: {}
```

Required top-level fields:

- `version`;
- `app`;
- `targets`;
- `source`.

`compose` is optional. If it is omitted, or `compose.files` is omitted, FastDeploy
autodetects the first of `docker-compose.yml`, `docker-compose.yaml`,
`compose.yml`, or `compose.yaml` found next to `fast-deploy.yaml`; if none of
those exist, loading the config fails with an error naming the missing file.

`routes` is optional for projects with no public HTTP service.

## Basics

This section covers the fields a normal project needs. Less common overrides
live in [Advanced Configuration](#advanced-configuration) below.

### Fields You Can Omit

FastDeploy fills these in automatically. Only set them when the default is
wrong for your project.

| Field | Default | Source |
| --- | --- | --- |
| `compose.files` | Autodetected: first of `docker-compose.yml`, `docker-compose.yaml`, `compose.yml`, `compose.yaml` next to `fast-deploy.yaml`. | `internal/config/config.go:36`, `config.go:204-210` |
| `compose.project` | `<app.name>-<target>`, dots replaced with dashes. | `internal/config/config.go:302-304`, `config.go:372-378` |
| `compose.pull` | `missing` | `internal/config/config.go:17`, `config.go:305-307` |
| `compose.build` | `false` | `internal/config/config.go:308-311` |
| `compose.remove_orphans` | `true` | `internal/config/config.go:312-315` |
| `targets.<name>.port` | `22` | `internal/config/config.go:16`, `config.go:339-342` |
| `routes[].tls.enabled` | `true` | `internal/config/config.go:574-578` |
| `routes[].tls.certResolver` | `letsencrypt`, only while TLS is enabled. | `internal/config/config.go:18`, `config.go:577`, `config.go:586-588` |
| `routes[].entrypoint` | `websecure` if TLS is enabled, else `web`. | `internal/config/config.go:551-558` |
| `env.profile` | The target name, e.g. target `production` gives profile `production`. | `internal/config/config.go:326-328` |
| `source.ref` | The repository's default branch. | `internal/deploy/deploy.go:249-268` (clone with no branch pinned, no checkout override when `ref` is empty, then `git pull`) |
| `source.auth.method` | `server_ssh_key` for `git@`/`ssh://` remotes, otherwise `none`. | `internal/config/config.go:597-605` |

### `version`

Required string.

Current MVP value:

```yaml
version: "1"
```

### `app`

Required object.

```yaml
app:
  name: my-api
  description: Internal API
```

Fields:

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string | yes | Stable app identifier. Used in paths, Compose project names by default, labels, and status output. |
| `description` | string | no | Human-readable note. |

`app.name` should be lowercase DNS-like text: letters, numbers, dots, underscores, and dashes.

### `targets`

Required object.

```yaml
targets:
  production:
    host: my-vps

  staging:
    host: deploy@staging.example.com
```

Each key is a target name. Common names are `production`, `staging`, and `dev`.

Target fields:

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `host` | string | yes | SSH host target. May include user, host alias, host name, or IP. |
| `port` | integer | no | SSH port. Default: `22`. |
| `user` | string | no | SSH user if not included in `host`. |
| `source` | object | no | Target-specific source override. Commonly `ref`. |
| `compose` | object | no | Target-specific Compose override. Commonly `project`, `files`, or `profiles`. |
| `routes` | array | no | Target-specific routes/domains. Overrides top-level `routes` for this target. |
| `env` | object | no | Target-specific env profile and required keys. |

`host` may be a real `user@ip` string or an OpenSSH alias. Passwords and private key material must not be stored here.

Top-level `source`, `compose`, `routes`, and `env` are defaults. A target may override them when environments need different refs, Compose profiles, domains, project names, or secret profiles.

A target may also set `app_dir` to override the server checkout path FastDeploy
computes automatically; this is an advanced override — see
[`targets.<name>.app_dir`](#targetsnameapp_dir) in Advanced Configuration.

The recommended separation for multiple environments on one VPS is:

- unique `targets.<name>.compose.project`;
- unique `targets.<name>.env.profile`;
- unique route hostnames;
- separate Docker volumes through the distinct Compose project name.

Example:

```yaml
targets:
  production:
    host: my-vps
    compose:
      project: shop-production
    env:
      profile: production
    routes:
      - host: shop.example.com
        service: web
        port: 3000

  staging:
    host: my-vps
    source:
      ref: develop
    compose:
      project: shop-staging
      profiles:
        - staging
    env:
      profile: staging
    routes:
      - host: staging.shop.example.com
        service: web
        port: 3000
```

This lets the same project run isolated production and staging stacks on the same server. Their databases are separate when the Compose project names are separate, because Compose namespaces containers, networks, and named volumes by project.

### `source`

Required object.

```yaml
source:
  type: git
  repo: git@github.com:example/my-api.git
  ref: main
```

Fields:

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `type` | enum | yes | MVP supports `git`. |
| `repo` | string | yes | Git remote URL. |
| `ref` | string | no | Branch, tag, or commit. If omitted, the repository's default branch is used. |

`source.subdir` and `source.auth` are advanced overrides — see
[Advanced Configuration](#advanced-configuration). Most projects need neither:
Git auth is derived from the repo URL automatically.

### `compose`

Optional object. If omitted, FastDeploy autodetects both the project name and
the Compose files (see [Fields You Can Omit](#fields-you-can-omit) above).

```yaml
compose:
  project: my-api
  files:
    - docker-compose.yml
```

Fields:

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `project` | string | no | Docker Compose project name. Default: `<app.name>-<target>`, with dots replaced by dashes. |
| `files` | string array | no | Compose files relative to `source.subdir` or repo root. Default: autodetected. |

FastDeploy always appends its generated override after user-provided files.
`compose.profiles`, `compose.pull`, `compose.build`, and
`compose.remove_orphans` are advanced fields — see
[Advanced Configuration](#advanced-configuration).

### `routes`

Optional array.

```yaml
routes:
  - host: api.example.com
    service: backend
    port: 8080
    pathPrefix: /api
    tls:
      enabled: true
```

Fields:

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `name` | string | no | Optional route identifier unique within the app. Used for generated Traefik router/service names, logs, and diagnostics. If omitted, FastDeploy generates a stable identifier from host, path, service, and port. |
| `host` | string | yes | Public DNS host. |
| `service` | string | yes | Compose service name to expose. |
| `port` | integer | yes | Internal container port Traefik should send traffic to. |
| `pathPrefix` | string | no | Optional HTTP path prefix. |
| `tls.enabled` | boolean | no | Default: `true`. Set `false` for HTTP-only routes. |

Custom entrypoints, certificate resolvers, TLS options profiles, explicit
domains, and Traefik middlewares are advanced fields — see
[Advanced Configuration](#advanced-configuration).

### `env`

Optional object.

```yaml
env:
  profile: production
  required:
    - DATABASE_URL
    - SECRET_KEY
```

Fields:

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `profile` | string | no | Server-side env profile to attach. Default: deployment target name. |
| `required` | string array | no | Variables that must exist before deployment starts. |

FastDeploy should fail before `docker compose up` if required values are missing.

## Advanced Configuration

These fields cover less common setups: migrating an existing deployment,
running multiple TLS profiles, non-default Git auth, or scripting hooks around
deploy. Most projects never need them.

### `targets.<name>.app_dir`

`app_dir` is intentionally not required and should not appear in normal
generated configs. FastDeploy owns the server filesystem layout and computes
the checkout path automatically:

```text
/var/lib/fast-deploy/apps/<app.name>/<target.name>
```

For example, `app.name: shop` and target `staging` defaults to:

```text
/var/lib/fast-deploy/apps/shop/staging
```

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `app_dir` | string | no | Advanced override for server checkout path. Normal configs should omit it. |

The explicit `app_dir` field exists only for advanced migrations or unusual
server layouts.

### `source.subdir` and `source.auth`

```yaml
source:
  type: git
  repo: git@github.com:example/my-api.git
  subdir: backend
  auth:
    method: server_ssh_key
```

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `subdir` | string | no | Relative path inside the repo where Compose files live. |
| `auth` | object | no | Git authentication method used by the server. |

`source.auth` fields:

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `method` | enum | no | `none`, `server_ssh_key`, `ssh_agent_forwarding`, or `https_token`. Default: `server_ssh_key` for `git@`/`ssh://` remotes, otherwise `none`. |
| `secret` | string | no | Server-side secret name for token-based auth. Example: `GIT_TOKEN`. |

### `compose.profiles`, `compose.pull`, `compose.build`, `compose.remove_orphans`

```yaml
compose:
  profiles:
    - production
  pull: missing
  build: false
  remove_orphans: true
```

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `profiles` | string array | no | Compose profiles to enable. |
| `pull` | enum | no | Image pull policy for deploy flow: `missing`, `always`, or `never`. Default: `missing`. |
| `build` | boolean | no | Whether deployment may run `docker compose build`. Default: `false`. |
| `remove_orphans` | boolean | no | Whether to pass `--remove-orphans` to `up`. Default: `true`. |

### `routes[].entrypoint`, `routes[].middlewares`, and `tls` options

```yaml
routes:
  - host: api.example.com
    service: backend
    port: 8080
    entrypoint: websecure
    middlewares:
      - strip-api-prefix
    tls:
      enabled: true
      certResolver: letsencrypt
```

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `entrypoint` | string | no | Traefik entrypoint. Default: `websecure` when TLS is enabled, else `web`. |
| `middlewares` | string array | no | Existing Traefik middleware names to attach. |

`tls` fields beyond `enabled`:

| Field | Type | Required | Description |
| --- | --- | --- | --- |
| `certResolver` | string | no | Default server resolver, normally `letsencrypt`, used only while `enabled: true`. |
| `options` | string | no | Name of a Traefik TLS options profile configured on the server. |
| `domains` | array | no | Explicit certificate domains/SANs. Usually omitted because Traefik can infer domains from the `Host(...)` rule. |

TLS modes supported by the spec:

| Mode | Route Config | Server Requirement |
| --- | --- | --- |
| HTTP only | `tls.enabled: false` | Traefik `web` entrypoint. |
| ACME automatic certificates | `tls.enabled: true` plus `tls.certResolver` | A matching Traefik certificate resolver must exist in static config. |
| Custom/preinstalled certificates | `tls.enabled: true` without `certResolver` | Certificates must be loaded through Traefik dynamic file config or TLS store. |

Resolver names are server-local. `letsencrypt` is only a default convention, not a hardcoded requirement.

Traefik ACME resolvers may be configured with:

- HTTP challenge, usually using the `web` entrypoint on port `80`;
- TLS challenge on port `443`;
- DNS challenge through a DNS provider, useful for wildcard certificates;
- custom ACME CA server if needed.

FastDeploy should validate that a referenced `tls.certResolver` exists in the server Traefik config before deploy.

### `hooks`

Hooks are server-side commands executed from the checked-out project directory.

```yaml
hooks:
  preDeploy:
    - docker compose run --rm backend npm run migrate
  postDeploy:
    - docker compose ps
```

MVP may implement hooks later. The spec reserves the field now to avoid naming churn.

Fields:

| Field | Type | Description |
| --- | --- | --- |
| `preDeploy` | string array | Commands before `up -d`. |
| `postDeploy` | string array | Commands after successful `up -d`. |

## Example: Web App with Postgres

`fast-deploy.yaml`:

```yaml
version: "1"

app:
  name: shop

targets:
  production:
    host: deploy@203.0.113.10

source:
  type: git
  repo: git@github.com:example/shop.git
  ref: main
  auth:
    method: server_ssh_key

compose:
  project: shop
  files:
    - docker-compose.yml
  build: true

routes:
  - host: shop.example.com
    service: web
    port: 3000
    tls:
      enabled: true
      certResolver: letsencrypt

env:
  profile: production
  required:
    - DATABASE_URL
    - SESSION_SECRET
```

Application `docker-compose.yml`:

```yaml
services:
  web:
    build: .
    depends_on:
      - postgres

  postgres:
    image: postgres:16
    volumes:
      - postgres_data:/var/lib/postgresql/data

volumes:
  postgres_data:
```

FastDeploy handles routing and environment injection. Postgres remains a normal project service and its volume remains owned by Compose.

## Command Semantics

### `fd init`

Purpose: initialize FastDeploy for the current project by creating `fast-deploy.yaml`.

This should be an interactive wizard by default, not a command that silently guesses everything.

Under the hood it should:

1. Detect existing Compose files such as `docker-compose.yml`, `compose.yml`, or `compose.yaml`.
2. Ask for the app name, defaulting to the current directory name.
3. Ask for one or more deployment targets, such as `production` and `staging`.
4. Ask for each target host or SSH alias.
5. Ask for the Git repository URL and branch/ref, defaulting from the local Git remote when available.
6. Ask which Compose files to use.
7. Ask which service and internal port should be exposed through Traefik.
8. Ask for domains and TLS preference.
9. Write `fast-deploy.yaml`.

`fd init` refuses to run if `fast-deploy.yaml` already exists in the current
directory; it does not edit an existing config in place. To change an existing
config, edit the file directly. Unknown fields are rejected with an error to
catch typos early: the YAML parser runs in strict mode
(`decoder.KnownFields(true)`), so a misspelled key such as `comose:` fails to
load instead of being silently ignored.

MVP also supports static frontend templates:

```bash
fd init -template angular
fd init -template react
fd init -template vue
```

Template init remains a guided project wizard for values FastDeploy cannot infer
reliably, such as app name, target host, Git repo, and public domain. `fd init`
always writes `fast-deploy.yaml` itself as the last wizard step; with
`-template`, it additionally scaffolds these application runtime files:

- `Dockerfile`;
- `docker-compose.yml`;
- `nginx.conf`;
- `.dockerignore`;
- `public/config.json`;
- `fast-deploy-runtime-config.sh`.

The generated Compose service is named `web`, builds from the current project,
does not publish host ports, and listens on internal port `80`. The generated
FastDeploy config sets `compose.build: true`, `compose.pull: never`, and routes
the public domain to `web:80`. If `fast-deploy.yaml` or any template file
already exists, `fd init` fails before writing anything rather than
overwriting it. Static frontend templates include a runtime config contract: `/config.json` contains
`{"apiBaseUrl":"/api"}` by default, and the container entrypoint regenerates it
from `API_BASE_URL` when the nginx container starts.

Angular uses the framework build output under `dist/.../browser` when present.
React and Vue templates target Vite-style static builds under `dist`. The
generated Dockerfile detects either shape after `npm run build` and copies the
static output into nginx.

Non-interactive config generation beyond templates may be added later through
flags, but the MVP should optimize for the guided flow.

### Frontend and Backend Projects

When frontend and backend are deployed together, prefer one Compose project with
two app services and same-origin routing:

```yaml
services:
  web:
    build: ./frontend

  api:
    build: ./backend
```

```yaml
routes:
  - host: shop.example.com
    service: web
    port: 80
    tls:
      enabled: true
      certResolver: letsencrypt
  - host: shop.example.com
    pathPrefix: /api
    service: api
    port: 8080
    tls:
      enabled: true
      certResolver: letsencrypt
```

The frontend should call a runtime-loaded API base and use `/api` as the
zero-config default. This avoids CORS and avoids baking a production hostname
into static frontend assets. The backend must accept requests with the `/api`
prefix, or the project must attach an existing Traefik middleware that
rewrites/strips the prefix.

Static frontend templates generated by `fd init -template <angular|react|vue>`
ship a source default at `public/config.json`:

```json
{"apiBaseUrl":"/api"}
```

At container startup, `fast-deploy-runtime-config.sh` writes nginx's served
`/usr/share/nginx/html/config.json` from the container environment:

```env
API_BASE_URL=https://api.example.com
```

For production and staging, put that variable in the target env file and push
it with `fd env push <target> .env.<target>`. FastDeploy's generated Compose
override attaches the env file to every service, so the `web` container receives
`API_BASE_URL` without rebuilding the image. The generated template Compose file
does not hardcode an `environment:` default for `API_BASE_URL`, because Compose
`environment:` values take precedence over `env_file` values.

For local development, edit `public/config.json` when using the framework dev
server. If you want to override the nginx container with
`API_BASE_URL=... docker compose up`, add an explicit `environment:` mapping in
your local Compose file; the generated template intentionally does not include
one so deployed env files can win.

SPA application code should load the config before its first API call:

```js
export async function loadRuntimeConfig() {
  const response = await fetch("/config.json", { cache: "no-store" });
  if (!response.ok) {
    return { apiBaseUrl: "/api" };
  }
  return response.json();
}
```

When frontend and backend live in separate repositories or deploy lifecycles,
deploy them as separate FastDeploy apps and usually give the backend its own
host such as `api.example.com`. In that case the frontend should receive the API
base through the same runtime config mechanism by setting `API_BASE_URL` per
target. Static frontend containers do not get browser-visible environment
variables automatically just because Compose has `environment:`; the browser
only sees values that the app fetches, such as `/config.json`.

### `fd info`

Purpose: explain the current local FastDeploy project.

It should print:

- app name;
- available targets;
- source repo/ref;
- Compose files;
- configured routes;
- env profile;
- next useful commands.

`fd info` must not contact the server. It is local project information.

### `fd server init <host-or-server>`

Purpose: prepare a VPS/server through a guided wizard.

This is the recommended user-facing command for first-time setup. It wraps the lower-level server and Git setup commands.

Under the hood it should:

1. Resolve `<host-or-server>` as a raw SSH host, OpenSSH alias, or saved FastDeploy server profile.
2. Ask how to authenticate to SSH: existing key/agent or password.
3. If password auth is selected, prompt interactively and use it only for the current session.
4. Ask whether to install an SSH key for future passwordless access.
5. Run the equivalent of `fd server install`.
6. Configure or verify Traefik.
7. If the command is run inside a FastDeploy project, optionally ask whether to connect an existing target to this server.
8. Ask whether the Git repository is private.
9. If private, offer to create/show/test a server-side deploy key for the app.
10. Print a concise completion summary and next commands.

The user should not need to remember `server install`, `server git-key create`, `server git-key show`, and `server git-test` for the normal path.

### `fd server info <host-or-server>`

Purpose: show FastDeploy runtime information for a selected VPS/server.

It should connect to the server and print:

- server hostname/IP;
- FastDeploy agent version;
- Docker and Compose status;
- Traefik status;
- configured certificate resolvers;
- proxy network status;
- managed apps count;
- warnings and recommended fixes.

### `fd help`, `fd help <command>`, `fd server help`

Purpose: make the CLI self-describing.

Help output should include:

- short command description;
- common examples;
- required and optional arguments;
- whether the command is local-only or connects to a server;
- whether the command is a guided wizard or an advanced command.

`fd info` and `fd server info` are status/information commands. `fd help` explains how to use the CLI.

### `fd server install <host>`

Purpose: prepare a VPS so it can run FastDeploy-managed apps.

This is a lower-level command used by `fd server init`. It remains useful for automation and debugging. It does not deploy the current project by itself.

Under the hood it should:

1. Connect to `<host>` over SSH.
2. Authenticate with key auth, SSH agent, OpenSSH config, or `--ask-pass`.
3. Install Docker Engine and the Docker Compose plugin if missing.
4. Create FastDeploy directories under `/etc/fast-deploy` and `/var/lib/fast-deploy`.
5. Create the shared Docker network `fastdeploy_proxy`.
6. Install or update the FastDeploy server agent.
7. Start or update the global Traefik stack.
8. Verify that the server can run Docker and Traefik.

Password bootstrap example:

```bash
fd server install root@203.0.113.10 --ask-pass --setup-ssh-key --target production
```

With `--ask-pass`, the CLI prompts for the SSH password. With `--setup-ssh-key`, it also uploads a public key to `authorized_keys` and verifies future key-based access.

### `fd deploy <target>`

Purpose: deploy the current project to a named target from `fast-deploy.yaml`.

Example:

```bash
fd deploy production
```

If the target argument is omitted: when the project defines exactly one target,
use it; when it defines several, require the argument and list the available
targets rather than guessing.

Under the hood it should:

1. Load local `fast-deploy.yaml`.
2. Resolve `targets.production`.
3. Validate the config locally.
4. Connect to the target host over SSH.
5. Send the deployment request to the server agent.
6. Clone or update the Git repository on the server.
7. Check out `source.ref`.
8. Attach the selected server-side env profile.
9. Generate the FastDeploy Compose override.
10. Run Docker Compose with the original project files plus the generated override.
11. Save deployment state.

Deploy takes a per-target lock on the server so two concurrent deploys to the
same target cannot interleave. It is not transactional: a failure before
`docker compose up` leaves the previous stack untouched, and a failure during
`up` leaves Compose as-is for inspection rather than tearing it down. Rollback
is post-MVP.

This is why `targets` exists in `fast-deploy.yaml`: deploy needs to know which prepared VPS and server path belong to `production`, `staging`, and other environments.

### `fd env push <target> <file>`

Purpose: upload environment variables for the current app and target.

Example:

```bash
fd env push production .env.production
```

The file is stored on the selected server outside the Git checkout. FastDeploy later mounts or references it through the generated Compose override.

### `fd secret set <target> <key>`

Purpose: store one secret value on the selected server.

Example:

```bash
fd secret set production GIT_TOKEN
```

The CLI prompts for the value and must not echo or log it.

### `fd list <target>`

Purpose: show FastDeploy-managed apps on the selected server.

This is server-wide, not only the current project.

### `fd status <target>`

Purpose: show the current project's deployment status on the selected target.

It should include:

- app name;
- target name;
- Git ref/commit;
- compose project;
- containers;
- routes;
- env profile;
- last deployment state.

### `fd logs <target>`

Purpose: show Docker Compose logs for the current project on the selected target.

It should use the same compose project name and generated file stack as deploy.

### `fd server git-key create/show/test`

Purpose: manage Git access for private repositories from the server.

These are lower-level commands used by `fd server init`.

Recommended private repo flow:

```bash
fd server git-key create my-vps --app my-api
fd server git-key show my-vps --app my-api
fd server git-test my-vps --app my-api
```

The user adds the shown public key as a read-only deploy key in GitHub, GitLab, or another Git host.

## Initial Command Surface

Primary setup:

```bash
fd init
fd server init <host-or-server>
fd info
fd server info <host-or-server>
```

Advanced server:

```bash
fd server install <host>
fd server install <host> --ask-pass
fd server install <host> --ask-pass --setup-ssh-key
fd server git-key create <host-or-server> --app <app>
fd server git-key show <host-or-server> --app <app>
fd server git-test <host-or-server> --app <app>
```

Deploy:

```bash
fd deploy [target]
fd restart <target>
fd stop <target>
```

Inspect:

```bash
fd list <target>
fd status <target>
fd logs <target>
```

Secrets/env:

```bash
fd env push <target> <file>
fd env list <target>
fd secret set <target> <key>
```

Help:

```bash
fd help
fd help <command>
fd server help
```

## Validation Rules

The CLI should validate `fast-deploy.yaml` locally before sending it to the server.

The server agent must validate it again before applying changes.

Validation happens in two places, and the split matters because the app code and
the server live on the VPS, not on the developer's machine:

Local checks (run by `fd` before connecting), using only `fast-deploy.yaml`:

- missing required fields;
- invalid app names;
- duplicate route names, when names are provided;
- duplicate route host/path combinations;
- malformed values (ports, hosts, profiles).

Server checks (run by the server binary after checkout, where the code and
Traefik config are available):

- missing required env keys in the resolved profile;
- missing Compose files at the resolved `subdir`/paths;
- routes pointing to unknown Compose services (service discovery needs the
  checked-out Compose files);
- unavailable Git authentication configuration;
- referenced TLS resolvers not configured in the server's Traefik static config;
- public `ports:` in app Compose files, initially as a warning.

A check that needs the application source or server state cannot be a local-only
check, even though `fd` still does a structural local pass first.

## Future Extensions

Likely post-MVP additions:

- rollback and release history;
- encrypted Git-stored env through SOPS/age;
- backup/restore commands for volumes;
- web dashboard;
- health checks;
- non-Git source modes;
- registry-based image deployment;
- multi-server targets;
- GitHub Actions integration.
