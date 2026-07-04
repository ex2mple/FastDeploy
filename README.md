<div align="center">

<img src="docs/assets/logo.svg" alt="FastDeploy logo" width="104">

# FastDeploy

**Deploy your Docker Compose app to your own $5 VPS with three commands.**<br>
HTTPS, Git pulls and secrets included. No Kubernetes, no CI required.

[![CI](https://github.com/ex2mple/FastDeploy/actions/workflows/ci.yml/badge.svg)](https://github.com/ex2mple/FastDeploy/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/ex2mple/FastDeploy)](https://github.com/ex2mple/FastDeploy/releases/latest)
[![Go](https://img.shields.io/github/go-mod/go-version/ex2mple/FastDeploy)](go.mod)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

**English** · [Русский](README.ru.md)

</div>

The CLI ships as `fd`; `fast-deploy` is the same binary under a longer name.

## Install

```bash
curl -fsSL https://raw.githubusercontent.com/ex2mple/FastDeploy/main/install.sh | sh
```

This downloads a prebuilt `fd` (and the `fast-deploy` alias) for macOS or Linux
from GitHub Releases and installs them to `/usr/local/bin` (or `~/.local/bin`
if that isn't writable).

Alternatively, with a Go toolchain installed:

```bash
go install github.com/ex2mple/FastDeploy/cmd/fd@latest
```

or build from source (see [Build from source](#build-from-source) below).

## Quick start

```bash
fd init
```
Creates `fast-deploy.yaml` in the current project through a short interactive
wizard (app name, server, Git repo, compose file, service, domain). Add
`--template <angular|react|vue>` to also scaffold a production Dockerfile,
`docker-compose.yml` and nginx config for a static frontend.

```bash
fd server init root@YOUR_SERVER_IP
```
Prepares a fresh server over SSH: installs Docker, Compose, Traefik for
HTTPS, and the FastDeploy agent.

```bash
fd env push production .env.production   # optional
```
Uploads environment values to the server's secret store; they never go
through Git and are injected into your services on deploy.

```bash
fd deploy production
```
Pulls your repo on the server, generates HTTPS routing for your routes, and
runs `docker compose up -d`. Nothing is built or uploaded from your laptop.
Prints the live URL of each route once the deploy succeeds.

## Example `fast-deploy.yaml`

This is what `fd init` writes for a project with one HTTP service:

```yaml
version: "1"

app:
  name: myapp

targets:
  production:
    host: my-vps

source:
  type: git
  repo: git@github.com:me/app.git

routes:
  - host: example.com
    service: web
    port: 3000
```

`port` is the port your service listens on *inside* the container (for the
nginx image that's `80`, for a typical Node app `3000`). Public traffic always
enters through Traefik on 80/443 — this value only tells it where to forward.

Everything else is a sane default: the Compose file is found automatically
(`docker-compose.yml`, `docker-compose.yaml`, `compose.yml`, or
`compose.yaml`), HTTPS is issued through Let's Encrypt, and the Compose
project name defaults to `<app>-<target>`.

## How it works

- A stateless helper binary is installed on the server and invoked per
  command over SSH — no long-running daemon, no open ports beyond SSH and
  web (80/443).
- One shared Traefik instance per server handles routing and TLS for every
  app deployed to it.
- Each app/target runs as its own isolated Docker Compose project.
- Project code is pulled on the server through Git, not uploaded from your
  machine.
- Secrets live outside Git, in the server's secret store (`fd env push`,
  `fd secret set`).

SSH access uses your local OpenSSH setup by default (`~/.ssh/config`, SSH
agent, or explicit `--ssh-user`/`--identity-file` flags). `fd server init`
also supports password-based first access for servers with no key set up
yet; the password is used for that session only and is never saved.

Run `fd help` or `fd help <command>` for the full command list and details.

## Build from source

```bash
make build
```

Writes:

- `bin/fd`
- `bin/fast-deploy`
- `bin/fastdeployd` (the server agent, for `linux/amd64`)

Override release metadata when needed:

```bash
VERSION=v0.1.0 make build
```

`fd server init`/`fd server install` downloads the matching `fastdeployd`
release automatically. A binary built from source without a release
`VERSION` has no release to download, so point it at your own build:

```bash
bin/fd server install root@example.com --agent-binary bin/fastdeployd
```

## Documentation

- [Architecture and `fast-deploy.yaml` specification](docs/fast-deploy-yaml.md)
- [JSON Schema](schemas/fast-deploy.schema.json)
