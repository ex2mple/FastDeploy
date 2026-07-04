package cli

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ex2mple/FastDeploy/internal/agent"
	"github.com/ex2mple/FastDeploy/internal/config"
)

func TestDeployRejectsUnknownOptionBeforeSSH(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Main([]string{"deploy", "--bad"}, strings.NewReader(""), &stdout, &stderr)
	if code != 1 {
		t.Fatalf("Main() code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), `unknown option "--bad"`) {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestVersionPrintsBuildMetadata(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Main([]string{"version"}, strings.NewReader(""), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Main() code = %d, stderr = %q", code, stderr.String())
	}
	for _, want := range []string{"fd version=", "commit=", "built=", "protocol="} {
		if !strings.Contains(stdout.String(), want) {
			t.Fatalf("stdout missing %q: %q", want, stdout.String())
		}
	}
}

func TestDeployLoadsConfigBeforeSSH(t *testing.T) {
	dir := t.TempDir()
	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd() error = %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("Chdir() error = %v", err)
	}
	defer func() {
		_ = os.Chdir(oldWD)
	}()

	var stdout, stderr bytes.Buffer
	code := Main([]string{"deploy", "production"}, strings.NewReader(""), &stdout, &stderr)
	if code != 1 {
		t.Fatalf("Main() code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "fast-deploy.yaml") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestInfoPrintsNormalizedConfig(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "docker-compose.yml"), "services:\n  web:\n    image: nginx\n")
	writeFile(t, filepath.Join(dir, "fast-deploy.yaml"), `version: "1"
app:
  name: shop
targets:
  production:
    host: my-vps
source:
  type: git
  repo: https://github.com/example/shop.git
compose:
  files:
    - docker-compose.yml
`)

	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd() error = %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("Chdir() error = %v", err)
	}
	defer func() {
		_ = os.Chdir(oldWD)
	}()

	var stdout, stderr bytes.Buffer
	code := Main([]string{"info"}, strings.NewReader(""), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Main() code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Compose project: shop-production") {
		t.Fatalf("stdout = %q", stdout.String())
	}
	if !strings.Contains(stdout.String(), "Env profile: production") {
		t.Fatalf("stdout = %q", stdout.String())
	}
}

func TestInitWritesMinimalConfig(t *testing.T) {
	dir := t.TempDir()
	chdir(t, dir)
	writeFile(t, filepath.Join(dir, "docker-compose.yml"), "services:\n  web:\n    image: nginx\n")

	stdin := strings.NewReader(strings.Join([]string{
		"myapp",
		"my-vps",
		"git@github.com:me/app.git",
		"docker-compose.yml",
		"web",
		"3000",
		"example.com",
	}, "\n") + "\n")
	var stdout, stderr bytes.Buffer
	code := Main([]string{"init"}, stdin, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Main() code = %d, stderr = %q", code, stderr.String())
	}

	want := `version: "1"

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
`
	got := readText(t, filepath.Join(dir, "fast-deploy.yaml"))
	if got != want {
		t.Fatalf("fast-deploy.yaml =\n%s\nwant:\n%s", got, want)
	}
	for _, unwanted := range []string{"certResolver", "auth:", "env:", "pull:", "remove_orphans", "project:", "ref:"} {
		if strings.Contains(got, unwanted) {
			t.Fatalf("fast-deploy.yaml unexpectedly contains %q:\n%s", unwanted, got)
		}
	}
	if _, err := config.LoadProject(filepath.Join(dir, "fast-deploy.yaml")); err != nil {
		t.Fatalf("generated fast-deploy.yaml is invalid: %v", err)
	}
}

func TestInitWritesComposeFilesBlockForNonStandardComposeFile(t *testing.T) {
	dir := t.TempDir()
	chdir(t, dir)

	stdin := strings.NewReader(strings.Join([]string{
		"myapp",
		"my-vps",
		"git@github.com:me/app.git",
		"deploy/compose.yml",
		"web",
		"3000",
		"example.com",
	}, "\n") + "\n")
	var stdout, stderr bytes.Buffer
	code := Main([]string{"init"}, stdin, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Main() code = %d, stderr = %q", code, stderr.String())
	}

	got := readText(t, filepath.Join(dir, "fast-deploy.yaml"))
	want := "\ncompose:\n  files:\n    - deploy/compose.yml\n\n"
	if !strings.Contains(got, want) {
		t.Fatalf("fast-deploy.yaml missing compose files block:\n%s", got)
	}
}

func TestInitAnnouncesNormalizedAppName(t *testing.T) {
	dir := t.TempDir()
	chdir(t, dir)
	writeFile(t, filepath.Join(dir, "docker-compose.yml"), "services:\n  web:\n    image: nginx\n")

	stdin := strings.NewReader(strings.Join([]string{
		"My App",
		"my-vps",
		"git@github.com:me/app.git",
		"docker-compose.yml",
		"web",
		"3000",
		"example.com",
	}, "\n") + "\n")
	var stdout, stderr bytes.Buffer
	code := Main([]string{"init"}, stdin, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Main() code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `Using app name "my-app"`) {
		t.Fatalf("stdout missing normalized app name announcement: %q", stdout.String())
	}
}

func TestInitPrefillsDetectedComposeFile(t *testing.T) {
	dir := t.TempDir()
	chdir(t, dir)
	writeFile(t, filepath.Join(dir, "compose.yml"), "services:\n  web:\n    image: nginx\n")

	stdin := strings.NewReader(strings.Join([]string{
		"myapp",
		"my-vps",
		"git@github.com:me/app.git",
		"",
		"web",
		"3000",
		"example.com",
	}, "\n") + "\n")
	var stdout, stderr bytes.Buffer
	code := Main([]string{"init"}, stdin, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Main() code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Compose file [compose.yml]:") {
		t.Fatalf("stdout missing prefilled compose file prompt: %q", stdout.String())
	}
}

func TestInitPrintsNextSteps(t *testing.T) {
	dir := t.TempDir()
	chdir(t, dir)
	writeFile(t, filepath.Join(dir, "docker-compose.yml"), "services:\n  web:\n    image: nginx\n")

	stdin := strings.NewReader(strings.Join([]string{
		"myapp",
		"my-vps",
		"git@github.com:me/app.git",
		"docker-compose.yml",
		"web",
		"3000",
		"example.com",
	}, "\n") + "\n")
	var stdout, stderr bytes.Buffer
	code := Main([]string{"init"}, stdin, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Main() code = %d, stderr = %q", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "Next steps") {
		t.Fatalf("stdout missing Next steps heading: %q", out)
	}
	if !strings.Contains(out, "fd server init my-vps") {
		t.Fatalf("stdout missing fd server init step: %q", out)
	}
	if !strings.Contains(out, "fd deploy production") {
		t.Fatalf("stdout missing fd deploy step: %q", out)
	}
	trimmed := strings.TrimRight(out, "\n")
	if !strings.HasSuffix(trimmed, "fd deploy production        — deploy your app") {
		t.Fatalf("stdout did not end with the Next steps block: %q", out)
	}
}

func TestInitRejectsColonInHostAndReprompts(t *testing.T) {
	dir := t.TempDir()
	chdir(t, dir)
	writeFile(t, filepath.Join(dir, "docker-compose.yml"), "services:\n  web:\n    image: nginx\n")

	stdin := strings.NewReader(strings.Join([]string{
		"myapp",
		"bad:host",
		"my-vps",
		"git@github.com:me/app.git",
		"docker-compose.yml",
		"web",
		"3000",
		"example.com",
	}, "\n") + "\n")
	var stdout, stderr bytes.Buffer
	code := Main([]string{"init"}, stdin, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Main() code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "must not contain") {
		t.Fatalf("stdout missing validation message for invalid host: %q", stdout.String())
	}
	got := readText(t, filepath.Join(dir, "fast-deploy.yaml"))
	if !strings.Contains(got, "host: my-vps") {
		t.Fatalf("fast-deploy.yaml did not use the re-entered host:\n%s", got)
	}
}

func TestInitRejectsHashInDomainAndReprompts(t *testing.T) {
	dir := t.TempDir()
	chdir(t, dir)
	writeFile(t, filepath.Join(dir, "docker-compose.yml"), "services:\n  web:\n    image: nginx\n")

	stdin := strings.NewReader(strings.Join([]string{
		"myapp",
		"my-vps",
		"git@github.com:me/app.git",
		"docker-compose.yml",
		"web",
		"3000",
		"bad#domain",
		"example.com",
	}, "\n") + "\n")
	var stdout, stderr bytes.Buffer
	code := Main([]string{"init"}, stdin, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Main() code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "must not contain") {
		t.Fatalf("stdout missing validation message for invalid domain: %q", stdout.String())
	}
	got := readText(t, filepath.Join(dir, "fast-deploy.yaml"))
	if !strings.Contains(got, "host: example.com") {
		t.Fatalf("fast-deploy.yaml did not use the re-entered domain:\n%s", got)
	}
}

func TestInitRejectsNonNumericPortAndReprompts(t *testing.T) {
	dir := t.TempDir()
	chdir(t, dir)
	writeFile(t, filepath.Join(dir, "docker-compose.yml"), "services:\n  web:\n    image: nginx\n")

	stdin := strings.NewReader(strings.Join([]string{
		"myapp",
		"my-vps",
		"git@github.com:me/app.git",
		"docker-compose.yml",
		"web",
		"not-a-port",
		"3000",
		"example.com",
	}, "\n") + "\n")
	var stdout, stderr bytes.Buffer
	code := Main([]string{"init"}, stdin, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Main() code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "must be a whole number") {
		t.Fatalf("stdout missing validation message for invalid port: %q", stdout.String())
	}
	got := readText(t, filepath.Join(dir, "fast-deploy.yaml"))
	if !strings.Contains(got, "port: 3000") {
		t.Fatalf("fast-deploy.yaml did not use the re-entered port:\n%s", got)
	}
}

func TestInitRejectsColonInServiceNameAndReprompts(t *testing.T) {
	dir := t.TempDir()
	chdir(t, dir)
	writeFile(t, filepath.Join(dir, "docker-compose.yml"), "services:\n  web:\n    image: nginx\n")

	stdin := strings.NewReader(strings.Join([]string{
		"myapp",
		"my-vps",
		"git@github.com:me/app.git",
		"docker-compose.yml",
		"web:x",
		"web",
		"3000",
		"example.com",
	}, "\n") + "\n")
	var stdout, stderr bytes.Buffer
	code := Main([]string{"init"}, stdin, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Main() code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "must not contain") {
		t.Fatalf("stdout missing validation message for invalid service name: %q", stdout.String())
	}
	got := readText(t, filepath.Join(dir, "fast-deploy.yaml"))
	if !strings.Contains(got, "service: web") {
		t.Fatalf("fast-deploy.yaml did not use the re-entered service name:\n%s", got)
	}
}

func TestInitWarnsWhenComposeFileDoesNotExistButDefaultDoes(t *testing.T) {
	dir := t.TempDir()
	chdir(t, dir)
	writeFile(t, filepath.Join(dir, "docker-compose.yml"), "services:\n  web:\n    image: nginx\n")

	stdin := strings.NewReader(strings.Join([]string{
		"myapp",
		"my-vps",
		"git@github.com:me/app.git",
		"nonexistent.yml",
		"web",
		"3000",
		"example.com",
	}, "\n") + "\n")
	var stdout, stderr bytes.Buffer
	code := Main([]string{"init"}, stdin, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Main() code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "nonexistent.yml") || !strings.Contains(stdout.String(), "not found") {
		t.Fatalf("stdout missing warning about missing compose file: %q", stdout.String())
	}
	got := readText(t, filepath.Join(dir, "fast-deploy.yaml"))
	if !strings.Contains(got, "nonexistent.yml") {
		t.Fatalf("fast-deploy.yaml did not reference the entered compose file:\n%s", got)
	}
}

func TestServerInstallRequiresHost(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Main([]string{"server", "install"}, strings.NewReader(""), &stdout, &stderr)
	if code != 1 {
		t.Fatalf("Main() code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "usage: fd server install") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestServerInstallParsesSetupSSHKey(t *testing.T) {
	host, options, agentBinary, acmeEmail, setupSSHKey, err := parseServerInstallArgs([]string{
		"root@example.com",
		"--setup-ssh-key",
		"--identity-file", "/tmp/id_ed25519",
		"--agent-binary", "/tmp/fastdeployd",
		"--acme-email", "ops@example.com",
	})
	if err != nil {
		t.Fatalf("parseServerInstallArgs() error = %v", err)
	}
	if host != "root@example.com" || !setupSSHKey || options.IdentityFile != "/tmp/id_ed25519" || agentBinary != "/tmp/fastdeployd" || acmeEmail != "ops@example.com" {
		t.Fatalf("parsed host=%q options=%#v agent=%q email=%q setup=%v", host, options, agentBinary, acmeEmail, setupSSHKey)
	}
}

func TestServerGitKeyRequiresApp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Main([]string{"server", "git-key", "show", "root@example.com"}, strings.NewReader(""), &stdout, &stderr)
	if code != 1 {
		t.Fatalf("Main() code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "--app is required") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestServerGitTestRequiresRepoWithoutProjectConfig(t *testing.T) {
	dir := t.TempDir()
	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd() error = %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("Chdir() error = %v", err)
	}
	defer func() {
		_ = os.Chdir(oldWD)
	}()

	var stdout, stderr bytes.Buffer
	code := Main([]string{"server", "git-test", "root@example.com", "--app", "shop"}, strings.NewReader(""), &stdout, &stderr)
	if code != 1 {
		t.Fatalf("Main() code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "--repo is required") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestGitDeployKeySettingsURL(t *testing.T) {
	for _, tc := range []struct {
		repo string
		want string
	}{
		{
			repo: "git@github.com:example/shop.git",
			want: "https://github.com/example/shop/settings/keys",
		},
		{
			repo: "ssh://git@github.com/example/shop.git",
			want: "https://github.com/example/shop/settings/keys",
		},
		{
			repo: "https://github.com/example/shop.git",
			want: "https://github.com/example/shop/settings/keys",
		},
	} {
		if got := gitDeployKeySettingsURL(tc.repo); got != tc.want {
			t.Fatalf("gitDeployKeySettingsURL(%q) = %q, want %q", tc.repo, got, tc.want)
		}
	}
}

func TestGitAccessFailureHelpIncludesActionableSteps(t *testing.T) {
	help := gitAccessFailureHelp("root@example.com", agent.GitRequest{
		App:  "shop",
		Repo: "git@github.com:example/shop.git",
	})
	for _, want := range []string{
		"Git access is not verified yet",
		"fd server git-key show root@example.com --app shop",
		"https://github.com/example/shop/settings/keys",
		"fd server git-test root@example.com --app shop --repo git@github.com:example/shop.git",
	} {
		if !strings.Contains(help, want) {
			t.Fatalf("help missing %q:\n%s", want, help)
		}
	}
}

func TestDecodeAgentResponseUsesStructuredErrorFromFailedSSHCommand(t *testing.T) {
	response, err := decodeAgentResponse(
		[]byte(`{"ok":false,"error":"git clone failed: repository not found"}`),
		errors.New("exit status 1"),
	)
	if err != nil {
		t.Fatalf("decodeAgentResponse() error = %v", err)
	}
	if response.OK {
		t.Fatal("response.OK = true, want false")
	}
	if response.Error != "git clone failed: repository not found" {
		t.Fatalf("response.Error = %q", response.Error)
	}
}

func TestDecodeAgentResponseKeepsTransportErrorWhenOutputIsNotStructured(t *testing.T) {
	_, err := decodeAgentResponse([]byte("not json"), errors.New("exit status 255: permission denied"))
	if err == nil || err.Error() != "exit status 255: permission denied" {
		t.Fatalf("decodeAgentResponse() error = %v", err)
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
}

func TestDeployTargetForHost(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "docker-compose.yml"), "services:\n  web:\n    image: nginx\n")
	writeFile(t, filepath.Join(dir, "fast-deploy.yaml"), `version: "1"
app:
  name: shop
targets:
  production:
    host: 165.232.80.9
source:
  type: git
  repo: https://github.com/example/shop.git
compose:
  files:
    - docker-compose.yml
`)
	chdir(t, dir)

	if got := deployTargetForHost("165.232.80.9"); got != "production" {
		t.Fatalf("deployTargetForHost() = %q, want %q", got, "production")
	}
	if got := deployTargetForHost("root@165.232.80.9"); got != "production" {
		t.Fatalf("deployTargetForHost(user@host) = %q, want %q", got, "production")
	}
	if got := deployTargetForHost("10.0.0.1"); got != "" {
		t.Fatalf("deployTargetForHost(no match) = %q, want empty", got)
	}
}

func TestDeployTargetForHostWithoutConfig(t *testing.T) {
	chdir(t, t.TempDir())
	if got := deployTargetForHost("165.232.80.9"); got != "" {
		t.Fatalf("deployTargetForHost() = %q, want empty without config", got)
	}
}

func TestHelpDeployPrintsCommandHelp(t *testing.T) {
	var out bytes.Buffer
	code := Main([]string{"help", "deploy"}, strings.NewReader(""), &out, io.Discard)
	if code != 0 || !strings.Contains(out.String(), "fd deploy [target]") || !strings.Contains(out.String(), "Deploys") {
		t.Fatalf("unexpected help deploy output: %s", out.String())
	}
}

func TestHelpUnknownTopicFails(t *testing.T) {
	var out, stderr bytes.Buffer
	code := Main([]string{"help", "nosuch"}, strings.NewReader(""), &out, &stderr)
	if code != 2 {
		t.Fatalf("Main() code = %d, want 2", code)
	}
	errMsg := stderr.String()
	if !strings.Contains(errMsg, `unknown help topic "nosuch"`) {
		t.Fatalf("stderr missing 'unknown help topic \"nosuch\"': %q", errMsg)
	}
	if !strings.Contains(errMsg, "available:") {
		t.Fatalf("stderr missing available topics list: %q", errMsg)
	}
}

func TestGeneralHelpHasQuickStart(t *testing.T) {
	var out bytes.Buffer
	code := Main([]string{"help"}, strings.NewReader(""), &out, io.Discard)
	if code != 0 {
		t.Fatalf("Main() code = %d, want 0", code)
	}
	help := out.String()
	if !strings.Contains(help, "Quick start") {
		t.Fatalf("help missing 'Quick start': %q", help)
	}
	// Verify command descriptions are in the general help
	if !strings.Contains(help, "init") || !strings.Contains(help, "deploy") {
		t.Fatalf("help missing command descriptions: %q", help)
	}
}

func TestRouteURL(t *testing.T) {
	cases := []struct {
		name  string
		route config.NormalizedRoute
		want  string
	}{
		{
			name:  "tls enabled",
			route: config.NormalizedRoute{Host: "shop.example.com", TLS: config.RouteTLS{Enabled: true}},
			want:  "https://shop.example.com",
		},
		{
			name:  "tls disabled",
			route: config.NormalizedRoute{Host: "shop.example.com"},
			want:  "http://shop.example.com",
		},
		{
			name:  "path prefix",
			route: config.NormalizedRoute{Host: "shop.example.com", PathPrefix: "/api", TLS: config.RouteTLS{Enabled: true}},
			want:  "https://shop.example.com/api",
		},
		{
			name:  "root path prefix dropped",
			route: config.NormalizedRoute{Host: "shop.example.com", PathPrefix: "/", TLS: config.RouteTLS{Enabled: true}},
			want:  "https://shop.example.com",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := routeURL(tc.route); got != tc.want {
				t.Fatalf("routeURL() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPrintRouteURLs(t *testing.T) {
	var buf bytes.Buffer
	printRouteURLs(&buf, []config.NormalizedRoute{
		{Host: "shop.example.com", TLS: config.RouteTLS{Enabled: true}},
		{Host: "admin.example.com"},
		{Host: ""}, // hostless route must be skipped
	})
	want := "\n  App is live at: https://shop.example.com\n  App is live at: http://admin.example.com\n"
	if buf.String() != want {
		t.Fatalf("printRouteURLs() = %q, want %q", buf.String(), want)
	}
}

func TestPrintRouteURLsNoRoutes(t *testing.T) {
	var buf bytes.Buffer
	printRouteURLs(&buf, nil)
	if buf.String() != "" {
		t.Fatalf("expected no output for zero routes, got %q", buf.String())
	}
}
