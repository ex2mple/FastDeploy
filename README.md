# FastDeploy

FastDeploy is a deployment helper for Docker Compose based projects.

The short command is `fd`. The long command `fast-deploy` is a required alias.

The target model is:

- a server-side helper binary installed on each VPS, invoked per command over SSH (no long-running daemon, no open ports);
- local CLI commands transported over SSH;
- one global Traefik instance per server;
- isolated Docker Compose projects;
- project code pulled on the server through Git;
- secrets stored outside Git in the FastDeploy server store;
- no public host ports for application services by default.

SSH access to the VPS is handled by the user's local OpenSSH setup by default:
`~/.ssh/config`, SSH agent, or an explicit CLI option. Git access for private
repositories is handled separately on the server through deploy keys, forwarded
SSH agent access, or an HTTPS token stored in the server secret store.

Password-based first access is supported through `fd server init`. Passwords are
used for the current SSH session only and must not be saved by FastDeploy.

## Minimal Workflow

Create or update `fast-deploy.yaml` in an existing project:

```bash
fd init
```

This starts a guided project wizard. It detects Compose files, asks for app name,
targets, Git source, routes, domain names, and TLS preferences, then writes
`fast-deploy.yaml`.

For static frontend projects, scaffold the production container and FastDeploy
defaults in one step:

```bash
fd init -template angular
fd init -template react
fd init -template vue
```

These template modes write `Dockerfile`, `docker-compose.yml`, `nginx.conf`,
`.dockerignore`, and `fast-deploy.yaml`. They use a `web` service on internal
port `80`; FastDeploy still handles Traefik, TLS, and public routing.

Bootstrap a VPS with an interactive wizard:

```bash
fd server init root@example.com
```

This guides SSH login, optional password-based first access, SSH key setup,
Docker/Compose/Traefik installation, FastDeploy agent setup, and optional Git
deploy key setup for private repositories. This prepares the server; it does not
create or imply a project target named `production`.

If the VPS is already prepared, skip this step and deploy to any target that
points at that server.

Push production environment values to the server:

```bash
fd env push production .env.production
```

Deploy:

```bash
fd deploy production
```

Inspect:

```bash
fd info
fd server info root@example.com
fd list production
fd status production
fd logs production
```

Get command help:

```bash
fd help
fd help deploy
fd server help
```

The equivalent long command must work too:

```bash
fast-deploy deploy production
```

## Build

Build the local CLI aliases and the Linux server agent:

```bash
make build
```

This writes:

- `bin/fd`
- `bin/fast-deploy`
- `bin/fastdeployd` for `linux/amd64`

Override release metadata when needed:

```bash
VERSION=v0.1.0 make build
```

Install the rebuilt server agent:

```bash
bin/fd server install root@example.com --agent-binary bin/fastdeployd
```

## Example `fast-deploy.yaml`

```yaml
version: "1"

app:
  name: my-api

targets:
  production:
    host: my-vps
    compose:
      project: my-api-production
    env:
      profile: production
    routes:
      - host: api.example.com
        service: backend
        port: 8080
        tls:
          enabled: true
          certResolver: letsencrypt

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
    routes:
      - host: staging-api.example.com
        service: backend
        port: 8080
        tls:
          enabled: true
          certResolver: letsencrypt

source:
  type: git
  repo: git@github.com:example/my-api.git
  ref: main
  auth:
    method: server_ssh_key

compose:
  project: my-api
  files:
    - docker-compose.yml

env:
  profile: production
```

The application `docker-compose.yml` should remain usable manually. FastDeploy generates an additional Compose override file on the server with Traefik labels, the shared proxy network, and injected env files.

## Documentation

- [Architecture and `fast-deploy.yaml` specification](docs/fast-deploy-yaml.md)
- [Implementation plan for the next agent](docs/implementation-plan.md)
- [JSON Schema](schemas/fast-deploy.schema.json)
