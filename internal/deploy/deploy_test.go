package deploy

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ex2mple/FastDeploy/internal/config"
)

type call struct {
	Dir  string
	Name string
	Args []string
}

type fakeRunner struct {
	calls  []call
	fail   map[string]error
	output map[string]string
}

func (r *fakeRunner) Run(ctx context.Context, dir string, env []string, name string, args ...string) (string, error) {
	c := call{Dir: dir, Name: name, Args: append([]string(nil), args...)}
	r.calls = append(r.calls, c)
	key := name + " " + strings.Join(args, " ")
	if err := r.fail[key]; err != nil {
		return "", err
	}
	if output, ok := r.output[key]; ok {
		return output, nil
	}
	return "", nil
}

func TestRunDeploysPublicRepoAndWritesGeneratedFiles(t *testing.T) {
	dir := t.TempDir()
	appDir := filepath.Join(dir, "checkout")
	writeFile(t, filepath.Join(appDir, ".git", "HEAD"), "ref: refs/heads/main\n")
	writeFile(t, filepath.Join(appDir, "docker-compose.yml"), `services:
  web:
    image: nginx
`)
	writeFile(t, filepath.Join(dir, "env", "shop", "production.env"), "DATABASE_URL=postgres://bulk\nSESSION_SECRET=bulk\n")
	writeFile(t, filepath.Join(dir, "secrets", "env", "shop", "production.env"), "SESSION_SECRET=secret\n")
	runner := &fakeRunner{}
	plan := testPlan(appDir)
	var trace bytes.Buffer

	summary, err := Run(context.Background(), plan, Options{
		Root:   dir,
		Runner: runner,
		Now:    func() time.Time { return time.Date(2026, 6, 24, 1, 2, 3, 0, time.UTC) },
		Trace:  &trace,
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	if summary.App != "shop" || summary.Target != "production" {
		t.Fatalf("summary = %#v", summary)
	}
	envData := readFile(t, filepath.Join(dir, "generated", "shop", "production", "env.env"))
	if !strings.Contains(envData, "SESSION_SECRET=secret\n") {
		t.Fatalf("env file = %q, want secret overlay to win", envData)
	}
	if !strings.Contains(envData, "DATABASE_URL=postgres://bulk\n") {
		t.Fatalf("env file = %q", envData)
	}
	override := readFile(t, filepath.Join(dir, "generated", "shop", "production", "compose.override.yml"))
	if !strings.Contains(override, "traefik.http.routers.shop-production-web.rule=Host(`shop.example.com`)") {
		t.Fatalf("override = %q", override)
	}
	if _, err := os.Stat(filepath.Join(dir, "state", "shop", "production.json")); err != nil {
		t.Fatalf("state file missing: %v", err)
	}

	wantCommands := []string{
		"git fetch --all --prune",
		"git checkout main",
		"git pull --ff-only",
		"docker compose -p shop-production -f docker-compose.yml -f " + filepath.Join(dir, "generated", "shop", "production", "compose.override.yml") + " pull --policy missing",
		"docker compose -p shop-production -f docker-compose.yml -f " + filepath.Join(dir, "generated", "shop", "production", "compose.override.yml") + " up -d --remove-orphans",
	}
	gotCommands := make([]string, 0, len(runner.calls))
	for _, c := range runner.calls {
		gotCommands = append(gotCommands, c.Name+" "+strings.Join(c.Args, " "))
	}
	if !reflect.DeepEqual(gotCommands, wantCommands) {
		t.Fatalf("commands = %#v, want %#v", gotCommands, wantCommands)
	}
	for _, want := range []string{
		"deploy shop/production: preparing",
		"deploy shop/production: syncing repository",
		"deploy shop/production: docker compose pull",
		"deploy shop/production: docker compose up",
		"deploy shop/production: complete",
	} {
		if !strings.Contains(trace.String(), want) {
			t.Fatalf("trace missing %q:\n%s", want, trace.String())
		}
	}
}

func TestSyncRepoUsesServerSSHKeyForCloneFetchAndPull(t *testing.T) {
	dir := t.TempDir()
	appDir := filepath.Join(dir, "checkout")
	plan := testPlan(appDir)
	plan.Source.Repo = "git@github.com:example/shop.git"
	plan.Source.Auth.Method = "server_ssh_key"
	keyPath := filepath.Join(dir, "secrets", "git", "shop", "id_ed25519")
	knownHostsPath := filepath.Join(dir, "secrets", "git", "shop", "known_hosts")
	writeFile(t, keyPath, "private key\n")

	cloneRunner := &fakeRunner{}
	clonePlan := plan
	clonePlan.Source.Ref = ""
	if err := syncRepo(context.Background(), cloneRunner, dir, clonePlan); err != nil {
		t.Fatalf("syncRepo() clone error = %v", err)
	}
	if len(cloneRunner.calls) != 2 {
		t.Fatalf("clone calls = %#v", cloneRunner.calls)
	}
	cloneCommand := cloneRunner.calls[0].Name + " " + strings.Join(cloneRunner.calls[0].Args, " ")
	for _, want := range []string{
		"git -c core.sshCommand=ssh -i '" + keyPath + "'",
		"StrictHostKeyChecking=accept-new",
		"UserKnownHostsFile='" + knownHostsPath + "'",
		"clone git@github.com:example/shop.git " + appDir,
	} {
		if !strings.Contains(cloneCommand, want) {
			t.Fatalf("clone command missing %q: %s", want, cloneCommand)
		}
	}
	pullAfterCloneCommand := cloneRunner.calls[1].Name + " " + strings.Join(cloneRunner.calls[1].Args, " ")
	for _, want := range []string{
		"git -c core.sshCommand=ssh -i '" + keyPath + "'",
		"StrictHostKeyChecking=accept-new",
		"UserKnownHostsFile='" + knownHostsPath + "'",
		"pull --ff-only",
	} {
		if !strings.Contains(pullAfterCloneCommand, want) {
			t.Fatalf("pull-after-clone command missing %q: %s", want, pullAfterCloneCommand)
		}
	}

	writeFile(t, filepath.Join(appDir, ".git", "HEAD"), "ref: refs/heads/main\n")
	fetchRunner := &fakeRunner{}
	if err := syncRepo(context.Background(), fetchRunner, dir, plan); err != nil {
		t.Fatalf("syncRepo() fetch error = %v", err)
	}
	gotCommands := make([]string, 0, len(fetchRunner.calls))
	for _, c := range fetchRunner.calls {
		gotCommands = append(gotCommands, c.Name+" "+strings.Join(c.Args, " "))
	}
	if len(gotCommands) != 3 {
		t.Fatalf("commands = %#v", gotCommands)
	}
	for _, command := range []string{gotCommands[0], gotCommands[2]} {
		for _, want := range []string{
			"git -c core.sshCommand=ssh -i '" + keyPath + "'",
			"StrictHostKeyChecking=accept-new",
			"UserKnownHostsFile='" + knownHostsPath + "'",
		} {
			if !strings.Contains(command, want) {
				t.Fatalf("command missing %q: %s", want, command)
			}
		}
	}
	if !strings.Contains(gotCommands[0], "fetch --all --prune") {
		t.Fatalf("fetch command = %s", gotCommands[0])
	}
	if gotCommands[1] != "git checkout main" {
		t.Fatalf("checkout command = %s", gotCommands[1])
	}
	if !strings.Contains(gotCommands[2], "pull --ff-only") {
		t.Fatalf("pull command = %s", gotCommands[2])
	}
}

func TestSyncRepoPullsOnUpdateWithoutRef(t *testing.T) {
	dir := t.TempDir()
	appDir := filepath.Join(dir, "checkout")
	writeFile(t, filepath.Join(appDir, ".git", "HEAD"), "ref: refs/heads/main\n")
	plan := testPlan(appDir)
	plan.Source.Ref = ""

	runner := &fakeRunner{}
	if err := syncRepo(context.Background(), runner, dir, plan); err != nil {
		t.Fatalf("syncRepo() error = %v", err)
	}

	gotCommands := make([]string, 0, len(runner.calls))
	for _, c := range runner.calls {
		gotCommands = append(gotCommands, c.Name+" "+strings.Join(c.Args, " "))
	}
	wantCommands := []string{
		"git fetch --all --prune",
		"git pull --ff-only",
	}
	if !reflect.DeepEqual(gotCommands, wantCommands) {
		t.Fatalf("commands = %#v, want %#v", gotCommands, wantCommands)
	}
}

func TestSyncRepoExplainsMissingServerSSHKey(t *testing.T) {
	dir := t.TempDir()
	appDir := filepath.Join(dir, "checkout")
	plan := testPlan(appDir)
	plan.Source.Repo = "git@github.com:example/shop.git"
	plan.Source.Auth.Method = "server_ssh_key"

	err := syncRepo(context.Background(), &fakeRunner{}, dir, plan)
	if err == nil {
		t.Fatal("syncRepo() error = nil, want missing key error")
	}
	for _, want := range []string{
		`server SSH deploy key for app "shop" is missing`,
		"fd server git-key create my-vps --app shop",
		"fd server git-test my-vps --app shop --repo git@github.com:example/shop.git",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error missing %q:\n%s", want, err)
		}
	}
}

func TestRunFailsBeforeComposeWhenRequiredEnvMissing(t *testing.T) {
	dir := t.TempDir()
	appDir := filepath.Join(dir, "checkout")
	writeFile(t, filepath.Join(appDir, ".git", "HEAD"), "ref: refs/heads/main\n")
	writeFile(t, filepath.Join(appDir, "docker-compose.yml"), `services:
  web:
    image: nginx
`)
	runner := &fakeRunner{}
	plan := testPlan(appDir)
	plan.Env.Required = []string{"DATABASE_URL"}

	_, err := Run(context.Background(), plan, Options{Root: dir, Runner: runner})
	if err == nil || !strings.Contains(err.Error(), "missing required env values: DATABASE_URL") {
		t.Fatalf("Run() error = %v, want missing env error", err)
	}
	for _, c := range runner.calls {
		if c.Name == "docker" {
			t.Fatalf("docker should not run before env validation: %#v", runner.calls)
		}
	}
}

func TestRunFailsFastWhenLockExists(t *testing.T) {
	dir := t.TempDir()
	appDir := filepath.Join(dir, "checkout")
	writeFile(t, filepath.Join(dir, "state", "shop", "production.lock"), "pid=123\n")
	_, err := Run(context.Background(), testPlan(appDir), Options{Root: dir, Runner: &fakeRunner{}})
	if err == nil || !strings.Contains(err.Error(), "deployment lock is held") {
		t.Fatalf("Run() error = %v, want lock error", err)
	}
}

func TestStatusUsesStateAndComposePs(t *testing.T) {
	dir := t.TempDir()
	appDir := filepath.Join(dir, "checkout")
	plan := testPlan(appDir)
	writeFile(t, filepath.Join(dir, "state", "shop", "production.json"), `{"app":"shop"}`)
	overridePath := filepath.Join(dir, "generated", "shop", "production", "compose.override.yml")
	command := "docker compose -p shop-production -f docker-compose.yml -f " + overridePath + " ps"
	runner := &fakeRunner{output: map[string]string{command: "web running\n"}}

	status, err := Status(context.Background(), plan, Options{Root: dir, Runner: runner})
	if err != nil {
		t.Fatalf("Status() error = %v", err)
	}
	if !strings.Contains(status, `{"app":"shop"}`) || !strings.Contains(status, "web running") {
		t.Fatalf("status = %q", status)
	}
	if len(runner.calls) != 1 || runner.calls[0].Name+" "+strings.Join(runner.calls[0].Args, " ") != command {
		t.Fatalf("calls = %#v", runner.calls)
	}
}

func TestLogsUsesComposeLogsWithTail(t *testing.T) {
	dir := t.TempDir()
	appDir := filepath.Join(dir, "checkout")
	plan := testPlan(appDir)
	overridePath := filepath.Join(dir, "generated", "shop", "production", "compose.override.yml")
	command := "docker compose -p shop-production -f docker-compose.yml -f " + overridePath + " logs --tail 50"
	runner := &fakeRunner{output: map[string]string{command: "web log line\n"}}

	logs, err := Logs(context.Background(), plan, Options{Root: dir, Runner: runner}, "50")
	if err != nil {
		t.Fatalf("Logs() error = %v", err)
	}
	if logs != "web log line" {
		t.Fatalf("logs = %q", logs)
	}
}

func TestRestartAndStopUseComposeStack(t *testing.T) {
	dir := t.TempDir()
	appDir := filepath.Join(dir, "checkout")
	plan := testPlan(appDir)
	runner := &fakeRunner{}

	restart, err := Restart(context.Background(), plan, Options{Root: dir, Runner: runner})
	if err != nil {
		t.Fatalf("Restart() error = %v", err)
	}
	stop, err := Stop(context.Background(), plan, Options{Root: dir, Runner: runner})
	if err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	if restart != "restarted shop/production" || stop != "stopped shop/production" {
		t.Fatalf("restart=%q stop=%q", restart, stop)
	}

	overridePath := filepath.Join(dir, "generated", "shop", "production", "compose.override.yml")
	want := []string{
		"docker compose -p shop-production -f docker-compose.yml -f " + overridePath + " restart",
		"docker compose -p shop-production -f docker-compose.yml -f " + overridePath + " stop",
	}
	got := make([]string, 0, len(runner.calls))
	for _, c := range runner.calls {
		got = append(got, c.Name+" "+strings.Join(c.Args, " "))
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %#v, want %#v", got, want)
	}
}

func testPlan(appDir string) config.Plan {
	return config.Plan{
		App: config.App{Name: "shop"},
		Target: config.NormalizedTarget{
			Name:   "production",
			Host:   "my-vps",
			Port:   22,
			AppDir: appDir,
		},
		Source: config.Source{Type: "git", Repo: "https://github.com/example/shop.git", Ref: "main", Auth: config.Auth{Method: "none"}},
		Compose: config.NormalizedCompose{
			Project:       "shop-production",
			Files:         []string{"docker-compose.yml"},
			Pull:          "missing",
			RemoveOrphans: true,
		},
		Routes: []config.NormalizedRoute{
			{
				Name:       "shop-production-web",
				Host:       "shop.example.com",
				Service:    "web",
				Port:       3000,
				Entrypoint: "websecure",
				TLS:        config.RouteTLS{Enabled: true, CertResolver: "letsencrypt"},
			},
		},
		Env: config.Env{Profile: "production", Required: []string{"DATABASE_URL", "SESSION_SECRET"}},
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	return string(data)
}
