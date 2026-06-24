package cli

import (
	"fmt"
	"os"
	"path/filepath"
)

type templateFile struct {
	Path    string
	Content string
	Mode    os.FileMode
}

func normalizeFrontendTemplate(name string) (string, error) {
	switch name {
	case "angular", "react", "vue":
		return name, nil
	default:
		return "", fmt.Errorf("unknown template %q (supported: angular, react, vue)", name)
	}
}

func frontendTemplateFiles(name string) []templateFile {
	return []templateFile{
		{Path: "Dockerfile", Content: frontendDockerfile(name)},
		{Path: "docker-compose.yml", Content: frontendCompose()},
		{Path: "nginx.conf", Content: frontendNginx()},
		{Path: ".dockerignore", Content: frontendDockerignore()},
		{Path: "public/config.json", Content: frontendRuntimeConfigJSON()},
		{Path: "fast-deploy-runtime-config.sh", Content: frontendRuntimeConfigScript(), Mode: 0o755},
	}
}

func ensureTemplateFilesCanBeWritten(files []templateFile) error {
	for _, file := range files {
		if _, err := os.Stat(file.Path); err == nil {
			return fmt.Errorf("%s already exists", file.Path)
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func writeFrontendTemplate(name string) error {
	for _, file := range frontendTemplateFiles(name) {
		if err := os.MkdirAll(filepath.Dir(file.Path), 0o755); err != nil {
			return err
		}
		mode := file.Mode
		if mode == 0 {
			mode = 0o644
		}
		if err := os.WriteFile(file.Path, []byte(file.Content), mode); err != nil {
			return err
		}
	}
	return nil
}

func frontendDockerfile(name string) string {
	return fmt.Sprintf(`# FastDeploy %s static frontend template.
FROM node:22-alpine AS build
WORKDIR /app

COPY package.json package-lock.json* npm-shrinkwrap.json* yarn.lock* pnpm-lock.yaml* ./
RUN if [ -f pnpm-lock.yaml ]; then \
      corepack enable && pnpm install --frozen-lockfile; \
    elif [ -f yarn.lock ]; then \
      corepack enable && yarn install --frozen-lockfile; \
    elif [ -f package-lock.json ] || [ -f npm-shrinkwrap.json ]; then \
      npm ci; \
    else \
      npm install; \
    fi

COPY . .
RUN if [ -f pnpm-lock.yaml ]; then \
      corepack enable && pnpm run build; \
    elif [ -f yarn.lock ]; then \
      corepack enable && yarn build; \
    else \
      npm run build; \
    fi && \
    mkdir -p /tmp/fd-static && \
    if [ -f dist/index.html ]; then \
      cp -a dist/. /tmp/fd-static/; \
    else \
      output="$(find dist -path "*/browser/index.html" -print -quit)"; \
      if [ -z "$output" ]; then output="$(find dist -name index.html -print -quit)"; fi; \
      if [ -z "$output" ]; then echo "No static index.html found under dist" >&2; exit 1; fi; \
      cp -a "$(dirname "$output")"/. /tmp/fd-static/; \
    fi

FROM nginx:1.27-alpine
COPY nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=build /tmp/fd-static/ /usr/share/nginx/html/
COPY fast-deploy-runtime-config.sh /docker-entrypoint.d/40-fast-deploy-config.sh
RUN chmod +x /docker-entrypoint.d/40-fast-deploy-config.sh
EXPOSE 80
`, name)
}

func frontendCompose() string {
	return `services:
  web:
    build: .
    restart: unless-stopped
    # Override the runtime API base with fd env push <target> by setting API_BASE_URL there.
`
}

func frontendNginx() string {
	return `server {
  listen 80;
  server_name _;

  root /usr/share/nginx/html;
  index index.html;

  location = /config.json {
    add_header Cache-Control "no-store";
    try_files /config.json =404;
  }

  location / {
    try_files $uri $uri/ /index.html;
  }
}
`
}

func frontendDockerignore() string {
	return `.git
node_modules
dist
coverage
.angular
.vite
npm-debug.log*
yarn-debug.log*
yarn-error.log*
`
}

func frontendRuntimeConfigJSON() string {
	return "{\"apiBaseUrl\":\"/api\"}\n"
}

func frontendRuntimeConfigScript() string {
	return `#!/bin/sh
set -eu

api_base_url="${API_BASE_URL:-/api}"
escaped_api_base_url="$(printf '%s' "$api_base_url" | sed 's/\\/\\\\/g; s/"/\\"/g')"
printf '{"apiBaseUrl":"%s"}\n' "$escaped_api_base_url" > /usr/share/nginx/html/config.json
`
}
