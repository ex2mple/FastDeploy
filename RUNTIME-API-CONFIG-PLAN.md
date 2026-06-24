# Runtime API config for frontend templates

## Context

`fd init -template <react|vue|angular>` generates a static-frontend scaffold
(Dockerfile + nginx + compose) that builds the SPA into nginx. Today the
frontend has no way to learn its API base URL: it would have to be baked into
the bundle at build time, which means rebuilding the image per environment and
hardcoding hostnames.

We want the **capability** to point the frontend at any API base at runtime
(different infra / different API host per target), while keeping **same-origin
`/api` as the zero-config default**. The standard SPA solution is a runtime
`config.json` the browser fetches on startup, regenerated from an environment
variable when the container starts. One image, different `API_BASE_URL` per
target — no rebuild, no CORS.

Key constraint discovered in the code: `compose.GenerateOverride`
(`internal/compose/override.go:70-77`) attaches FastDeploy's generated
`env_file` to **every** service, so a value pushed via `fd env push` already
reaches the frontend `web` container's environment. Because Compose's
`environment:` key takes precedence over `env_file:`, the template's compose
must **not** hardcode `environment: API_BASE_URL: ${...:-/api}` — that would
shadow the pushed value. The default lives in the container entrypoint instead.

## Delivery model

- **Default (no config):** entrypoint writes `{"apiBaseUrl":"/api"}` at start.
- **Production override:** `fd env push <target> .env.<target>` with
  `API_BASE_URL=https://api.example.com` → generated `env_file` → `web`
  container env → entrypoint writes it into `config.json`.
- **Local override:** edit `public/config.json`, or
  `API_BASE_URL=... docker compose up` (requires the dev to add an
  `environment:` mapping; documented, not generated, to avoid the shadow above).
- The SPA must `fetch('/config.json')` before its first API call. This is
  framework-specific app code the template cannot generate — provided as a doc
  snippet only.

## Changes

### `internal/cli/templates.go`
- Add a `Mode os.FileMode` field to `templateFile` (default `0o644`).
- `frontendTemplateFiles(name)` adds two files:
  - `public/config.json` → `{"apiBaseUrl":"/api"}\n` (build-time/source default,
    served by `npm run dev` and copied into `dist` by Vite/CRA/Angular `public/`).
  - `fast-deploy-runtime-config.sh` (mode `0o755`) → POSIX `sh` script:
    reads `${API_BASE_URL:-/api}`, writes
    `/usr/share/nginx/html/config.json`.
- `writeFrontendTemplate`: create parent dirs (`os.MkdirAll(filepath.Dir(...))`)
  before writing, and honor `file.Mode`. Add `path/filepath` import.
- `frontendDockerfile`: in the final `nginx` stage, `COPY
  fast-deploy-runtime-config.sh /docker-entrypoint.d/40-fast-deploy-config.sh`
  then `RUN chmod +x` it (nginx's launcher runs executable
  `/docker-entrypoint.d/*.sh` before starting nginx).
- `frontendNginx`: add an exact-match location serving `/config.json` with
  `add_header Cache-Control "no-store";` (so a redeployed API base is never
  cached) before the SPA `location /`.
- `frontendCompose`: keep `web/build/restart` as-is. **Do not** add a hardcoded
  `environment:` default (env_file-precedence footgun). Add a short comment
  pointing at `fd env push <target>` for overriding `API_BASE_URL`.

### `internal/cli/cli.go` (~line 877)
- Replace the hardcoded `"Wrote Dockerfile, docker-compose.yml, nginx.conf,
  .dockerignore"` string with one derived from
  `frontendTemplateFiles(options.Template)` paths, so the message can't drift as
  files are added.

### `internal/cli/templates_test.go`
- Extend `TestInitTemplateWritesFrontendScaffold`:
  - assert `public/config.json` exists and contains `"apiBaseUrl"` and `/api`;
  - assert `fast-deploy-runtime-config.sh` exists and references `API_BASE_URL`;
  - assert Dockerfile copies into `/docker-entrypoint.d/`;
  - assert `nginx.conf` has the `/config.json` `no-store` location;
  - assert compose does **not** contain a literal `API_BASE_URL` default
    (guards against reintroducing the shadow footgun);
  - update the "Wrote ..." stdout assertion if needed (keep `Wrote Dockerfile`
    prefix true).

### `docs/fast-deploy-yaml.md`
- In the `fd init` templates section (~L800-818): add `public/config.json` and
  `fast-deploy-runtime-config.sh` to the generated-files list; note the runtime
  config contract and `/api` default.
- In "Frontend and Backend Projects" (~L822-863): document the runtime
  `config.json` mechanism, the `API_BASE_URL` env var, the `/api` default, the
  per-target override via `fd env push`, and the SPA loader snippet
  (`fetch('/config.json')` → `apiBaseUrl`).

## Verification

- `go test ./internal/cli/...` — covers scaffold contents and the footgun guard.
- `go build ./...`.
- Manual smoke (optional, no live VPS needed):
  - `cd $(mktemp -d) && fd init -template react` (feed prompts), confirm
    `public/config.json`, `fast-deploy-runtime-config.sh`, updated
    `Dockerfile`/`nginx.conf` are written.
  - Shell-check the script logic:
    `API_BASE_URL=https://api.example.com sh -c 'echo {\"apiBaseUrl\":\"${API_BASE_URL:-/api}\"}'`
    prints the override; unset prints `/api`.
- Confirm the prod path by inspection: `GenerateOverride` already adds
  `env_file` to `web`, so `fd env push` reaches the entrypoint — no server-side
  change required.

## Key files referenced
- `internal/cli/templates.go` — all template generators (edit here).
- `internal/cli/cli.go:868-879` — template write + "Wrote ..." message.
- `internal/cli/templates_test.go` — scaffold test.
- `internal/compose/override.go:58-105` — `GenerateOverride`; attaches `env_file`
  to every service (the prod override path, no change needed).
- `docs/fast-deploy-yaml.md:791-863` — `fd init` templates + frontend/backend docs.
