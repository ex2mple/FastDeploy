package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadProjectNormalizesTargetOverrides(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "docker-compose.yml"), "services:\n  web:\n    image: nginx\n")
	path := filepath.Join(dir, "fast-deploy.yaml")
	writeFile(t, path, `version: "1"
app:
  name: shop
targets:
  production:
    host: prod-vps
    compose:
      project: shop-production
    env:
      profile: production
    routes:
      - host: shop.example.com
        service: web
        port: 8080
  staging:
    host: prod-vps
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
        port: 8081
        tls:
          enabled: false
source:
  type: git
  repo: git@github.com:example/shop.git
  ref: main
compose:
  project: shop
  files:
    - docker-compose.yml
env:
  profile: production
`)

	cfg, err := LoadProject(path)
	if err != nil {
		t.Fatalf("LoadProject() error = %v", err)
	}

	plan, err := cfg.Plan("staging")
	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}

	if plan.Source.Ref != "develop" {
		t.Fatalf("Source.Ref = %q, want develop", plan.Source.Ref)
	}
	if plan.Source.Auth.Method != "server_ssh_key" {
		t.Fatalf("Source.Auth.Method = %q, want server_ssh_key", plan.Source.Auth.Method)
	}
	if plan.Compose.Project != "shop-staging" {
		t.Fatalf("Compose.Project = %q, want shop-staging", plan.Compose.Project)
	}
	if len(plan.Compose.Profiles) != 1 || plan.Compose.Profiles[0] != "staging" {
		t.Fatalf("Compose.Profiles = %#v, want [staging]", plan.Compose.Profiles)
	}
	if plan.Compose.Pull != DefaultPullPolicy {
		t.Fatalf("Compose.Pull = %q, want %q", plan.Compose.Pull, DefaultPullPolicy)
	}
	if plan.Compose.Build {
		t.Fatalf("Compose.Build = true, want false")
	}
	if !plan.Compose.RemoveOrphans {
		t.Fatalf("Compose.RemoveOrphans = false, want true")
	}
	if plan.Env.Profile != "staging" {
		t.Fatalf("Env.Profile = %q, want staging", plan.Env.Profile)
	}
	if plan.Target.AppDir != "/var/lib/fast-deploy/apps/shop/staging" {
		t.Fatalf("Target.AppDir = %q", plan.Target.AppDir)
	}
	if got := plan.Routes[0].Name; got != "shop-staging-staging-shop-example-com-web-8081" {
		t.Fatalf("route name = %q", got)
	}
	if plan.Routes[0].Entrypoint != "web" {
		t.Fatalf("route entrypoint = %q, want web", plan.Routes[0].Entrypoint)
	}
	if plan.Routes[0].TLS.Enabled {
		t.Fatalf("route TLS enabled = true, want false")
	}
}

func TestLoadProjectRejectsUnknownFields(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fast-deploy.yaml")
	writeFile(t, path, `version: "1"
app:
  name: shop
  unexpected: value
targets:
  production:
    host: prod-vps
source:
  type: git
  repo: https://github.com/example/shop.git
compose:
  files:
    - docker-compose.yml
`)

	if _, err := LoadProject(path); err == nil {
		t.Fatalf("LoadProject() error = nil, want unknown field error")
	}
}

func TestLoadProjectAllowsComposeFilesAbsentFromLocalWorkingTree(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fast-deploy.yaml")
	writeFile(t, path, `version: "1"
app:
  name: shop
targets:
  production:
    host: prod-vps
source:
  type: git
  repo: https://github.com/example/shop.git
compose:
  files:
    - docker-compose.yml
`)

	if _, err := LoadProject(path); err != nil {
		t.Fatalf("LoadProject() error = %v", err)
	}
}

func TestLoadProjectDetectsComposeFileWhenOmitted(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "docker-compose.yml"), "services: {}\n")
	path := filepath.Join(dir, "fast-deploy.yaml")
	writeFile(t, path, `version: "1"
app:
  name: myapp
targets:
  production:
    host: my-vps
source:
  type: git
  repo: https://github.com/example/app.git
`)

	cfg, err := LoadProject(path)
	if err != nil {
		t.Fatalf("LoadProject() error = %v", err)
	}
	if len(cfg.Compose.Files) != 1 || cfg.Compose.Files[0] != "docker-compose.yml" {
		t.Fatalf("Compose.Files = %#v, want [docker-compose.yml]", cfg.Compose.Files)
	}
}

func TestDetectComposeFileSkipsDirectories(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "docker-compose.yml"), 0o755); err != nil {
		t.Fatalf("Mkdir() error = %v", err)
	}
	writeFile(t, filepath.Join(dir, "compose.yml"), "services: {}\n")

	name, ok := DetectComposeFile(dir)
	if !ok {
		t.Fatalf("DetectComposeFile() ok = false, want true")
	}
	if name != "compose.yml" {
		t.Fatalf("DetectComposeFile() = %q, want compose.yml", name)
	}
}

func TestLoadProjectFailsWithoutAnyComposeFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fast-deploy.yaml")
	writeFile(t, path, `version: "1"
app:
  name: myapp
targets:
  production:
    host: my-vps
source:
  type: git
  repo: https://github.com/example/app.git
`)

	_, err := LoadProject(path)
	if err == nil {
		t.Fatalf("LoadProject() error = nil, want error")
	}
	if !strings.Contains(err.Error(), "no Docker Compose file found") {
		t.Fatalf("LoadProject() error = %q, want it to contain %q", err.Error(), "no Docker Compose file found")
	}
}

func TestLoadProjectRejectsUnsafeComposeFilePaths(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fast-deploy.yaml")
	writeFile(t, path, `version: "1"
app:
  name: shop
targets:
  production:
    host: prod-vps
source:
  type: git
  repo: https://github.com/example/shop.git
compose:
  files:
    - ../docker-compose.yml
`)

	_, err := LoadProject(path)
	if err == nil {
		t.Fatalf("LoadProject() error = nil, want unsafe compose file error")
	}
	if got := err.Error(); got != `target production compose file "../docker-compose.yml" must stay inside the project` {
		t.Fatalf("LoadProject() error = %q", got)
	}
}

func TestLoadProjectChecksTargetComposeFilesInsideSubdir(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "deploy"), 0o755); err != nil {
		t.Fatalf("Mkdir() error = %v", err)
	}
	writeFile(t, filepath.Join(dir, "deploy", "compose.prod.yml"), "services:\n  web:\n    image: nginx\n")
	path := filepath.Join(dir, "fast-deploy.yaml")
	writeFile(t, path, `version: "1"
app:
  name: shop
targets:
  production:
    host: prod-vps
    source:
      subdir: deploy
    compose:
      files:
        - compose.prod.yml
source:
  type: git
  repo: https://github.com/example/shop.git
compose:
  files:
    - docker-compose.yml
`)

	cfg, err := LoadProject(path)
	if err != nil {
		t.Fatalf("LoadProject() error = %v", err)
	}
	plan, err := cfg.Plan("production")
	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}
	if plan.Source.Subdir != "deploy" {
		t.Fatalf("Source.Subdir = %q, want deploy", plan.Source.Subdir)
	}
	if len(plan.Compose.Files) != 1 || plan.Compose.Files[0] != "compose.prod.yml" {
		t.Fatalf("Compose.Files = %#v", plan.Compose.Files)
	}
}

func TestLoadProjectRejectsUnsafeTargetSourceSubdir(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fast-deploy.yaml")
	writeFile(t, path, `version: "1"
app:
  name: shop
targets:
  production:
    host: prod-vps
    source:
      subdir: ../deploy
source:
  type: git
  repo: https://github.com/example/shop.git
compose:
  files:
    - docker-compose.yml
`)

	_, err := LoadProject(path)
	if err == nil {
		t.Fatalf("LoadProject() error = nil, want unsafe source subdir error")
	}
	if got := err.Error(); got != `targets.production.source.subdir must stay inside the project` {
		t.Fatalf("LoadProject() error = %q", got)
	}
}

func TestValidateRejectsInvalidNames(t *testing.T) {
	cfg := Config{
		Version: "1",
		App:     App{Name: "Shop"},
		Targets: map[string]Target{
			"production": {Host: "prod-vps"},
		},
		Source:  Source{Type: "git", Repo: "https://github.com/example/shop.git"},
		Compose: Compose{Files: []string{"docker-compose.yml"}},
	}

	if err := cfg.Validate(); err == nil {
		t.Fatalf("Validate() error = nil, want invalid app name")
	}
}

func TestPlanDefaultsHTTPSAuthToNone(t *testing.T) {
	cfg := Config{
		Version: "1",
		App:     App{Name: "shop"},
		Targets: map[string]Target{
			"production": {Host: "prod-vps"},
		},
		Source:  Source{Type: "git", Repo: "https://github.com/example/shop.git"},
		Compose: Compose{Files: []string{"docker-compose.yml"}},
	}

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	plan, err := cfg.Plan("production")
	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}
	if plan.Source.Auth.Method != "none" {
		t.Fatalf("Source.Auth.Method = %q, want none", plan.Source.Auth.Method)
	}
	if plan.Env.Profile != "production" {
		t.Fatalf("Env.Profile = %q, want production", plan.Env.Profile)
	}
}

func TestPlanDefaultsComposeProjectToAppDashTarget(t *testing.T) {
	cfg := Config{
		Version: "1",
		App:     App{Name: "myapp"},
		Targets: map[string]Target{
			"production": {Host: "prod-vps"},
		},
		Source:  Source{Type: "git", Repo: "https://github.com/example/myapp.git"},
		Compose: Compose{Files: []string{"docker-compose.yml"}},
	}

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	plan, err := cfg.Plan("production")
	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}
	if plan.Compose.Project != "myapp-production" {
		t.Fatalf("Compose.Project = %q, want myapp-production", plan.Compose.Project)
	}
}

func TestPlanRespectsExplicitComposeProject(t *testing.T) {
	cfg := Config{
		Version: "1",
		App:     App{Name: "myapp"},
		Targets: map[string]Target{
			"production": {Host: "prod-vps"},
		},
		Source:  Source{Type: "git", Repo: "https://github.com/example/myapp.git"},
		Compose: Compose{Files: []string{"docker-compose.yml"}, Project: "custom-project"},
	}

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	plan, err := cfg.Plan("production")
	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}
	if plan.Compose.Project != "custom-project" {
		t.Fatalf("Compose.Project = %q, want custom-project", plan.Compose.Project)
	}
}

func TestPlanSanitizesDotsInDefaultComposeProject(t *testing.T) {
	cfg := Config{
		Version: "1",
		App:     App{Name: "my.api"},
		Targets: map[string]Target{
			"eu.west": {Host: "prod-vps"},
		},
		Source:  Source{Type: "git", Repo: "https://github.com/example/myapp.git"},
		Compose: Compose{Files: []string{"docker-compose.yml"}},
	}

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	plan, err := cfg.Plan("eu.west")
	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}
	if plan.Compose.Project != "my-api-eu-west" {
		t.Fatalf("Compose.Project = %q, want my-api-eu-west", plan.Compose.Project)
	}
}

func TestComposeProjectDefaultSanitizesDots(t *testing.T) {
	cases := []struct {
		app    string
		target string
		want   string
	}{
		{"myapp", "production", "myapp-production"},
		{"my.api", "production", "my-api-production"},
		{"myapp", "eu.west", "myapp-eu-west"},
		{"my.a.pi", "st.aging", "my-a-pi-st-aging"},
	}
	for _, tc := range cases {
		if got := composeProjectDefault(tc.app, tc.target); got != tc.want {
			t.Fatalf("composeProjectDefault(%q, %q) = %q, want %q", tc.app, tc.target, got, tc.want)
		}
	}
}

func TestPlanRespectsTargetLevelComposeProject(t *testing.T) {
	cfg := Config{
		Version: "1",
		App:     App{Name: "myapp"},
		Targets: map[string]Target{
			"production": {
				Host:    "prod-vps",
				Compose: &Compose{Project: "custom-x"},
			},
		},
		Source:  Source{Type: "git", Repo: "https://github.com/example/myapp.git"},
		Compose: Compose{Files: []string{"docker-compose.yml"}},
	}

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	plan, err := cfg.Plan("production")
	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}
	if plan.Compose.Project != "custom-x" {
		t.Fatalf("Compose.Project = %q, want custom-x", plan.Compose.Project)
	}
}

func TestPlanDefaultComposeProjectIsolatesTargets(t *testing.T) {
	cfg := Config{
		Version: "1",
		App:     App{Name: "myapp"},
		Targets: map[string]Target{
			"production": {Host: "prod-vps"},
			"staging":    {Host: "prod-vps"},
		},
		Source:  Source{Type: "git", Repo: "https://github.com/example/myapp.git"},
		Compose: Compose{Files: []string{"docker-compose.yml"}},
	}

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	production, err := cfg.Plan("production")
	if err != nil {
		t.Fatalf("Plan(production) error = %v", err)
	}
	staging, err := cfg.Plan("staging")
	if err != nil {
		t.Fatalf("Plan(staging) error = %v", err)
	}
	if production.Compose.Project != "myapp-production" {
		t.Fatalf("production Compose.Project = %q, want myapp-production", production.Compose.Project)
	}
	if staging.Compose.Project != "myapp-staging" {
		t.Fatalf("staging Compose.Project = %q, want myapp-staging", staging.Compose.Project)
	}
	if production.Compose.Project == staging.Compose.Project {
		t.Fatalf("Compose.Project collides across targets: %q", production.Compose.Project)
	}
}

func TestLoadProjectMissingFileSuggestsInit(t *testing.T) {
	_, err := LoadProject(filepath.Join(t.TempDir(), "fast-deploy.yaml"))
	if err == nil {
		t.Fatalf("LoadProject() error = nil, want error")
	}
	if !strings.Contains(err.Error(), "fd init") {
		t.Fatalf("LoadProject() error = %q, want hint to run fd init", err.Error())
	}
}

func TestValidateAppNameErrorIsHuman(t *testing.T) {
	cfg := Config{
		Version: "1",
		App:     App{Name: "My App!"},
		Targets: map[string]Target{
			"production": {Host: "prod-vps"},
		},
		Source:  Source{Type: "git", Repo: "https://github.com/example/shop.git"},
		Compose: Compose{Files: []string{"docker-compose.yml"}},
	}

	err := cfg.Validate()
	if err == nil {
		t.Fatalf("Validate() error = nil, want invalid app name")
	}
	if !strings.Contains(err.Error(), "lowercase letters") {
		t.Fatalf("Validate() error = %q, want it to contain %q", err.Error(), "lowercase letters")
	}
	if strings.Contains(err.Error(), "^[a-z0-9]") {
		t.Fatalf("Validate() error = %q, should not leak the raw regexp", err.Error())
	}
}

func TestValidationErrorsAreHumanReadable(t *testing.T) {
	baseTargets := map[string]Target{"production": {Host: "prod-vps"}}
	baseSource := Source{Type: "git", Repo: "https://github.com/example/shop.git"}
	baseCompose := Compose{Files: []string{"docker-compose.yml"}}

	tests := []struct {
		name    string
		cfg     Config
		want    string
		notWant string
	}{
		{
			name: "unsupported version",
			cfg: Config{
				Version: "2",
				App:     App{Name: "shop"},
				Targets: baseTargets,
				Source:  baseSource,
				Compose: baseCompose,
			},
			want: `set: version: "1"`,
		},
		{
			name: "invalid target name",
			cfg: Config{
				Version: "1",
				App:     App{Name: "shop"},
				Targets: map[string]Target{"Production!": {Host: "prod-vps"}},
				Source:  baseSource,
				Compose: baseCompose,
			},
			want:    "lowercase letters",
			notWant: "^[a-z0-9]",
		},
		{
			name: "missing target host",
			cfg: Config{
				Version: "1",
				App:     App{Name: "shop"},
				Targets: map[string]Target{"production": {}},
				Source:  baseSource,
				Compose: baseCompose,
			},
			want: "the SSH destination of your server",
		},
		{
			name: "invalid compose project",
			cfg: Config{
				Version: "1",
				App:     App{Name: "shop"},
				Targets: baseTargets,
				Source:  baseSource,
				Compose: Compose{Files: []string{"docker-compose.yml"}, Project: "Bad Project!"},
			},
			want:    "lowercase letters",
			notWant: "^[a-z0-9]",
		},
		{
			name: "invalid compose pull",
			cfg: Config{
				Version: "1",
				App:     App{Name: "shop"},
				Targets: baseTargets,
				Source:  baseSource,
				Compose: Compose{Files: []string{"docker-compose.yml"}, Pull: "sometimes"},
			},
			want: "use one of: missing, always, never",
		},
		{
			name: "invalid auth secret",
			cfg: Config{
				Version: "1",
				App:     App{Name: "shop"},
				Targets: baseTargets,
				Source: Source{
					Type: "git",
					Repo: "https://github.com/example/shop.git",
					Auth: Auth{Method: "https_token", Secret: "bad secret!"},
				},
				Compose: baseCompose,
			},
			want:    "letters, digits and '_'",
			notWant: "[A-Za-z_]",
		},
		{
			name: "invalid env required key",
			cfg: Config{
				Version: "1",
				App:     App{Name: "shop"},
				Targets: baseTargets,
				Source:  baseSource,
				Compose: baseCompose,
				Env:     Env{Required: []string{"bad key!"}},
			},
			want:    "letters, digits and '_'",
			notWant: "[A-Za-z_]",
		},
		{
			name: "invalid route name",
			cfg: Config{
				Version: "1",
				App:     App{Name: "shop"},
				Targets: baseTargets,
				Source:  baseSource,
				Compose: baseCompose,
				Routes: []Route{
					{Name: "Bad Route!", Host: "shop.example.com", Service: "web", Port: 8080},
				},
			},
			want:    "lowercase letters",
			notWant: "^[a-z0-9]",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cfg.Validate()
			if err == nil {
				t.Fatalf("Validate() error = nil, want error")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Validate() error = %q, want it to contain %q", err.Error(), tt.want)
			}
			if tt.notWant != "" && strings.Contains(err.Error(), tt.notWant) {
				t.Fatalf("Validate() error = %q, should not contain raw regexp %q", err.Error(), tt.notWant)
			}
		})
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("writeFile() error = %v", err)
	}
}
