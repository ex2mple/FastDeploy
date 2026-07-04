package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ex2mple/FastDeploy/internal/config"
)

func TestInitTemplateWritesFrontendScaffold(t *testing.T) {
	dir := t.TempDir()
	chdir(t, dir)

	stdin := strings.NewReader(strings.Join([]string{
		"shop-ui",
		"deploy@example.com",
		"git@github.com:example/shop-ui.git",
		"shop.example.com",
	}, "\n") + "\n")
	var stdout, stderr bytes.Buffer
	code := Main([]string{"init", "-template", "react"}, stdin, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Main() code = %d, stderr = %q", code, stderr.String())
	}

	for _, path := range []string{"Dockerfile", "docker-compose.yml", "nginx.conf", ".dockerignore", "public/config.json", "fast-deploy-runtime-config.sh", "fast-deploy.yaml"} {
		if _, err := os.Stat(filepath.Join(dir, path)); err != nil {
			t.Fatalf("%s missing: %v", path, err)
		}
	}

	compose := readText(t, filepath.Join(dir, "docker-compose.yml"))
	if !strings.Contains(compose, "web:") || !strings.Contains(compose, "build: .") {
		t.Fatalf("docker-compose.yml = %q", compose)
	}
	if strings.Contains(compose, "API_BASE_URL:") || strings.Contains(compose, "${API_BASE_URL") {
		t.Fatalf("docker-compose.yml should not hardcode an API_BASE_URL default:\n%s", compose)
	}
	dockerfile := readText(t, filepath.Join(dir, "Dockerfile"))
	if !strings.Contains(dockerfile, "npm run build") || !strings.Contains(dockerfile, "/tmp/fd-static") {
		t.Fatalf("Dockerfile = %q", dockerfile)
	}
	if !strings.Contains(dockerfile, "/docker-entrypoint.d/40-fast-deploy-config.sh") {
		t.Fatalf("Dockerfile missing runtime config entrypoint copy:\n%s", dockerfile)
	}
	nginx := readText(t, filepath.Join(dir, "nginx.conf"))
	if !strings.Contains(nginx, "try_files $uri $uri/ /index.html") {
		t.Fatalf("nginx.conf = %q", nginx)
	}
	if !strings.Contains(nginx, "location = /config.json") || !strings.Contains(nginx, `Cache-Control "no-store"`) {
		t.Fatalf("nginx.conf missing no-store config.json location:\n%s", nginx)
	}
	runtimeConfig := readText(t, filepath.Join(dir, "public/config.json"))
	if !strings.Contains(runtimeConfig, `"apiBaseUrl"`) || !strings.Contains(runtimeConfig, `"/api"`) {
		t.Fatalf("public/config.json = %q", runtimeConfig)
	}
	runtimeScript := readText(t, filepath.Join(dir, "fast-deploy-runtime-config.sh"))
	if !strings.Contains(runtimeScript, "API_BASE_URL") || !strings.Contains(runtimeScript, "/usr/share/nginx/html/config.json") {
		t.Fatalf("fast-deploy-runtime-config.sh = %q", runtimeScript)
	}
	cfg := readText(t, filepath.Join(dir, "fast-deploy.yaml"))
	for _, want := range []string{
		"service: web",
		"port: 80",
		"compose:\n  build: true\n  pull: never\n",
	} {
		if !strings.Contains(cfg, want) {
			t.Fatalf("fast-deploy.yaml missing %q:\n%s", want, cfg)
		}
	}
	for _, unwanted := range []string{"certResolver", "auth:", "env:", "remove_orphans", "project:", "ref:"} {
		if strings.Contains(cfg, unwanted) {
			t.Fatalf("fast-deploy.yaml unexpectedly contains %q:\n%s", unwanted, cfg)
		}
	}
	if !strings.Contains(stdout.String(), "Wrote Dockerfile") {
		t.Fatalf("stdout = %q", stdout.String())
	}
	if _, err := config.LoadProject(filepath.Join(dir, "fast-deploy.yaml")); err != nil {
		t.Fatalf("generated fast-deploy.yaml is invalid: %v", err)
	}
}

func TestInitTemplateNormalizesAppName(t *testing.T) {
	dir := t.TempDir()
	chdir(t, dir)

	stdin := strings.NewReader(strings.Join([]string{
		"Tesst App",
		"root@example.com",
		"git@github.com:example/test.git",
		"test.example.com",
	}, "\n") + "\n")
	var stdout, stderr bytes.Buffer
	code := Main([]string{"init", "-template", "react"}, stdin, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Main() code = %d, stderr = %q", code, stderr.String())
	}

	cfg := readText(t, filepath.Join(dir, "fast-deploy.yaml"))
	if !strings.Contains(cfg, "name: tesst-app") {
		t.Fatalf("fast-deploy.yaml missing %q:\n%s", "name: tesst-app", cfg)
	}
	if strings.Contains(cfg, "Tesst App") {
		t.Fatalf("fast-deploy.yaml contains raw app name:\n%s", cfg)
	}
	if _, err := config.LoadProject(filepath.Join(dir, "fast-deploy.yaml")); err != nil {
		t.Fatalf("generated fast-deploy.yaml is invalid: %v", err)
	}
}

func readText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%s) error = %v", path, err)
	}
	return string(data)
}

func TestInitTemplateRejectsUnknownTemplate(t *testing.T) {
	chdir(t, t.TempDir())

	var stdout, stderr bytes.Buffer
	code := Main([]string{"init", "-template", "svelte"}, strings.NewReader(""), &stdout, &stderr)
	if code != 1 {
		t.Fatalf("Main() code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), `unknown template "svelte"`) {
		t.Fatalf("stderr = %q", stderr.String())
	}
}
