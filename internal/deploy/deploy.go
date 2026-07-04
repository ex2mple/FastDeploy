package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	fdcompose "github.com/ex2mple/FastDeploy/internal/compose"
	"github.com/ex2mple/FastDeploy/internal/config"
	"github.com/ex2mple/FastDeploy/internal/gitssh"
)

type CommandRunner interface {
	Run(ctx context.Context, dir string, env []string, name string, args ...string) (string, error)
}

type Options struct {
	Root   string
	Runner CommandRunner
	Now    func() time.Time
	Trace  io.Writer
}

type Summary struct {
	App         string `json:"app"`
	Target      string `json:"target"`
	Project     string `json:"project"`
	Ref         string `json:"ref,omitempty"`
	Override    string `json:"override"`
	EnvFile     string `json:"envFile"`
	DeployedAt  string `json:"deployedAt"`
	ComposePath string `json:"composePath"`
}

func Run(ctx context.Context, plan config.Plan, opts Options) (Summary, error) {
	root := opts.Root
	if root == "" {
		root = config.DefaultServerRoot
	}
	if opts.Runner == nil {
		opts.Runner = OSRunner{Trace: opts.Trace, TraceStdout: true}
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}

	if err := validatePlan(plan); err != nil {
		return Summary{}, err
	}
	tracef(opts.Trace, "deploy %s/%s: preparing", plan.App.Name, plan.Target.Name)

	paths := buildPaths(root, plan)
	for _, dir := range []string{paths.StateDir, paths.GeneratedDir, filepath.Dir(paths.EnvProfile), filepath.Dir(paths.SecretOverlay), filepath.Dir(paths.TraefikPlaceholder)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return Summary{}, err
		}
	}

	tracef(opts.Trace, "deploy %s/%s: acquiring lock", plan.App.Name, plan.Target.Name)
	lock, err := acquireLock(paths.Lock)
	if err != nil {
		return Summary{}, err
	}
	defer lock.release()

	tracef(opts.Trace, "deploy %s/%s: syncing repository", plan.App.Name, plan.Target.Name)
	if err := syncRepo(ctx, opts.Runner, root, plan); err != nil {
		return Summary{}, err
	}

	composeRoot := composeRoot(plan)
	tracef(opts.Trace, "deploy %s/%s: loading Compose files", plan.App.Name, plan.Target.Name)
	project, err := loadComposeProject(composeRoot, plan.Compose.Files)
	if err != nil {
		return Summary{}, err
	}

	tracef(opts.Trace, "deploy %s/%s: loading environment", plan.App.Name, plan.Target.Name)
	envValues, err := loadEnv(paths.EnvProfile, paths.SecretOverlay)
	if err != nil {
		return Summary{}, err
	}
	if err := checkRequiredEnv(plan.Env.Required, envValues); err != nil {
		return Summary{}, err
	}
	if err := writeEnvFile(paths.GeneratedEnv, envValues); err != nil {
		return Summary{}, err
	}

	tracef(opts.Trace, "deploy %s/%s: generating Compose override", plan.App.Name, plan.Target.Name)
	override, err := fdcompose.GenerateOverride(plan, project, paths.GeneratedEnv)
	if err != nil {
		return Summary{}, err
	}
	if err := atomicWrite(paths.Override, override, 0o644); err != nil {
		return Summary{}, err
	}

	if err := runCompose(ctx, opts.Runner, composeRoot, plan, paths.Override, opts.Trace); err != nil {
		return Summary{}, err
	}

	summary := Summary{
		App:         plan.App.Name,
		Target:      plan.Target.Name,
		Project:     plan.Compose.Project,
		Ref:         plan.Source.Ref,
		Override:    paths.Override,
		EnvFile:     paths.GeneratedEnv,
		DeployedAt:  now().UTC().Format(time.RFC3339),
		ComposePath: composeRoot,
	}
	data, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		return Summary{}, err
	}
	if err := atomicWrite(paths.State, append(data, '\n'), 0o644); err != nil {
		return Summary{}, err
	}
	tracef(opts.Trace, "deploy %s/%s: complete", plan.App.Name, plan.Target.Name)
	return summary, nil
}

func tracef(writer io.Writer, format string, args ...any) {
	if writer == nil {
		return
	}
	fmt.Fprintf(writer, format+"\n", args...)
}

func Status(ctx context.Context, plan config.Plan, opts Options) (string, error) {
	root := opts.Root
	if root == "" {
		root = config.DefaultServerRoot
	}
	if opts.Runner == nil {
		opts.Runner = OSRunner{Trace: opts.Trace}
	}
	if err := validatePlan(plan); err != nil {
		return "", err
	}

	paths := buildPaths(root, plan)
	state := "no FastDeploy state file found"
	if data, err := os.ReadFile(paths.State); err == nil {
		state = strings.TrimSpace(string(data))
	} else if !os.IsNotExist(err) {
		return "", err
	}

	ps, err := opts.Runner.Run(ctx, composeRoot(plan), nil, "docker", append(composeBaseArgs(plan, paths.Override), "ps")...)
	if err != nil {
		return "", fmt.Errorf("docker compose ps: %w", err)
	}
	return state + "\n\n" + strings.TrimSpace(ps), nil
}

func Logs(ctx context.Context, plan config.Plan, opts Options, tail string) (string, error) {
	root := opts.Root
	if root == "" {
		root = config.DefaultServerRoot
	}
	if opts.Runner == nil {
		opts.Runner = OSRunner{Trace: opts.Trace}
	}
	if err := validatePlan(plan); err != nil {
		return "", err
	}
	if tail == "" {
		tail = "100"
	}

	paths := buildPaths(root, plan)
	args := append(composeBaseArgs(plan, paths.Override), "logs", "--tail", tail)
	output, err := opts.Runner.Run(ctx, composeRoot(plan), nil, "docker", args...)
	if err != nil {
		return "", fmt.Errorf("docker compose logs: %w", err)
	}
	return strings.TrimSpace(output), nil
}

func List(ctx context.Context, plan config.Plan, opts Options) (string, error) {
	output, err := composeCommand(ctx, plan, opts, "ps")
	if err != nil {
		return "", fmt.Errorf("docker compose ps: %w", err)
	}
	return strings.TrimSpace(output), nil
}

func Restart(ctx context.Context, plan config.Plan, opts Options) (string, error) {
	output, err := composeCommand(ctx, plan, opts, "restart")
	if err != nil {
		return "", fmt.Errorf("docker compose restart: %w", err)
	}
	if strings.TrimSpace(output) == "" {
		return fmt.Sprintf("restarted %s/%s", plan.App.Name, plan.Target.Name), nil
	}
	return strings.TrimSpace(output), nil
}

func Stop(ctx context.Context, plan config.Plan, opts Options) (string, error) {
	output, err := composeCommand(ctx, plan, opts, "stop")
	if err != nil {
		return "", fmt.Errorf("docker compose stop: %w", err)
	}
	if strings.TrimSpace(output) == "" {
		return fmt.Sprintf("stopped %s/%s", plan.App.Name, plan.Target.Name), nil
	}
	return strings.TrimSpace(output), nil
}

func validatePlan(plan config.Plan) error {
	if plan.App.Name == "" {
		return fmt.Errorf("plan app name is required")
	}
	if plan.Target.Name == "" {
		return fmt.Errorf("plan target name is required")
	}
	if plan.Target.AppDir == "" {
		return fmt.Errorf("plan target app dir is required")
	}
	if plan.Source.Type != "git" {
		return fmt.Errorf("only git source is supported")
	}
	if plan.Source.Repo == "" {
		return fmt.Errorf("source repo is required")
	}
	if len(plan.Compose.Files) == 0 {
		return fmt.Errorf("at least one compose file is required")
	}
	if plan.Compose.Project == "" {
		return fmt.Errorf("compose project is required")
	}
	return nil
}

func syncRepo(ctx context.Context, runner CommandRunner, root string, plan config.Plan) error {
	if err := ensureServerSSHKey(root, plan); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(plan.Target.AppDir, ".git")); os.IsNotExist(err) {
		if err := os.MkdirAll(filepath.Dir(plan.Target.AppDir), 0o755); err != nil {
			return err
		}
		args := gitArgs(plan, root, "clone", plan.Source.Repo, plan.Target.AppDir)
		if _, err := runner.Run(ctx, "", nil, "git", args...); err != nil {
			return fmt.Errorf("git clone: %w", err)
		}
	} else {
		args := gitArgs(plan, root, "fetch", "--all", "--prune")
		if _, err := runner.Run(ctx, plan.Target.AppDir, nil, "git", args...); err != nil {
			return fmt.Errorf("git fetch: %w", err)
		}
	}

	if plan.Source.Ref != "" {
		if _, err := runner.Run(ctx, plan.Target.AppDir, nil, "git", "checkout", plan.Source.Ref); err != nil {
			return fmt.Errorf("git checkout %s: %w", plan.Source.Ref, err)
		}
	}
	args := gitArgs(plan, root, "pull", "--ff-only")
	if _, err := runner.Run(ctx, plan.Target.AppDir, nil, "git", args...); err != nil {
		return fmt.Errorf("git pull: %w", err)
	}
	return nil
}

func ensureServerSSHKey(root string, plan config.Plan) error {
	if plan.Source.Auth.Method != "server_ssh_key" {
		return nil
	}
	keyPath := serverSSHKeyPath(root, plan.App.Name)
	if _, err := os.Stat(keyPath); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("check server SSH deploy key: %w", err)
	}

	var builder strings.Builder
	fmt.Fprintf(&builder, "server SSH deploy key for app %q is missing at %s\n\n", plan.App.Name, keyPath)
	fmt.Fprintf(&builder, "Create it on the server:\n  fd server git-key create %s --app %s\n\n", plan.Target.Host, plan.App.Name)
	fmt.Fprintln(&builder, "Add the printed public key to the repository as a Deploy key.")
	fmt.Fprintf(&builder, "Then verify access:\n  fd server git-test %s --app %s --repo %s", plan.Target.Host, plan.App.Name, plan.Source.Repo)
	return fmt.Errorf("%s", builder.String())
}

func gitArgs(plan config.Plan, root string, args ...string) []string {
	args = append([]string(nil), args...)
	if plan.Source.Auth.Method != "server_ssh_key" {
		return args
	}
	keyPath := serverSSHKeyPath(root, plan.App.Name)
	return append([]string{"-c", "core.sshCommand=" + gitssh.Command(keyPath)}, args...)
}

func serverSSHKeyPath(root, app string) string {
	return filepath.Join(root, "secrets", "git", app, "id_ed25519")
}

func loadComposeProject(root string, files []string) (fdcompose.Project, error) {
	merged := fdcompose.Project{Services: map[string]fdcompose.Service{}}
	for _, file := range files {
		path := filepath.Join(root, file)
		data, err := os.ReadFile(path)
		if err != nil {
			return fdcompose.Project{}, fmt.Errorf("read compose file %s: %w", file, err)
		}
		project, err := fdcompose.ParseProject(data)
		if err != nil {
			return fdcompose.Project{}, fmt.Errorf("parse compose file %s: %w", file, err)
		}
		for name, service := range project.Services {
			merged.Services[name] = service
		}
	}
	return merged, nil
}

func runCompose(ctx context.Context, runner CommandRunner, workDir string, plan config.Plan, overridePath string, trace io.Writer) error {
	base := composeBaseArgs(plan, overridePath)
	if plan.Compose.Pull != "never" {
		tracef(trace, "deploy %s/%s: docker compose pull", plan.App.Name, plan.Target.Name)
		args := append(append([]string{}, base...), "pull", "--policy", plan.Compose.Pull)
		if _, err := runner.Run(ctx, workDir, nil, "docker", args...); err != nil {
			return fmt.Errorf("docker compose pull: %w", err)
		}
	}
	if plan.Compose.Build {
		tracef(trace, "deploy %s/%s: docker compose build", plan.App.Name, plan.Target.Name)
		args := append(append([]string{}, base...), "build")
		if _, err := runner.Run(ctx, workDir, nil, "docker", args...); err != nil {
			return fmt.Errorf("docker compose build: %w", err)
		}
	}
	tracef(trace, "deploy %s/%s: docker compose up", plan.App.Name, plan.Target.Name)
	up := append(append([]string{}, base...), "up", "-d")
	if plan.Compose.RemoveOrphans {
		up = append(up, "--remove-orphans")
	}
	if _, err := runner.Run(ctx, workDir, nil, "docker", up...); err != nil {
		return fmt.Errorf("docker compose up: %w", err)
	}
	return nil
}

func composeBaseArgs(plan config.Plan, overridePath string) []string {
	base := []string{"compose", "-p", plan.Compose.Project}
	for _, profile := range plan.Compose.Profiles {
		base = append(base, "--profile", profile)
	}
	for _, file := range plan.Compose.Files {
		base = append(base, "-f", file)
	}
	return append(base, "-f", overridePath)
}

func composeCommand(ctx context.Context, plan config.Plan, opts Options, command string) (string, error) {
	root := opts.Root
	if root == "" {
		root = config.DefaultServerRoot
	}
	if opts.Runner == nil {
		opts.Runner = OSRunner{Trace: opts.Trace}
	}
	if err := validatePlan(plan); err != nil {
		return "", err
	}
	paths := buildPaths(root, plan)
	args := append(composeBaseArgs(plan, paths.Override), command)
	return opts.Runner.Run(ctx, composeRoot(plan), nil, "docker", args...)
}

func composeRoot(plan config.Plan) string {
	root := plan.Target.AppDir
	if plan.Source.Subdir != "" {
		root = filepath.Join(root, plan.Source.Subdir)
	}
	return root
}

type paths struct {
	StateDir           string
	GeneratedDir       string
	EnvProfile         string
	SecretOverlay      string
	GeneratedEnv       string
	Override           string
	Lock               string
	State              string
	TraefikPlaceholder string
}

func buildPaths(root string, plan config.Plan) paths {
	appTarget := filepath.Join(plan.App.Name, plan.Target.Name)
	return paths{
		StateDir:           filepath.Join(root, "state", plan.App.Name),
		GeneratedDir:       filepath.Join(root, "generated", appTarget),
		EnvProfile:         filepath.Join(root, "env", plan.App.Name, plan.Env.Profile+".env"),
		SecretOverlay:      filepath.Join(root, "secrets", "env", plan.App.Name, plan.Env.Profile+".env"),
		GeneratedEnv:       filepath.Join(root, "generated", appTarget, "env.env"),
		Override:           filepath.Join(root, "generated", appTarget, "compose.override.yml"),
		Lock:               filepath.Join(root, "state", plan.App.Name, plan.Target.Name+".lock"),
		State:              filepath.Join(root, "state", plan.App.Name, plan.Target.Name+".json"),
		TraefikPlaceholder: filepath.Join(root, "traefik", ".keep"),
	}
}

type fileLock struct {
	path string
	file *os.File
}

func acquireLock(path string) (fileLock, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fileLock{}, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		if os.IsExist(err) {
			holder, _ := os.ReadFile(path)
			return fileLock{}, fmt.Errorf("deployment lock is held at %s: %s", path, strings.TrimSpace(string(holder)))
		}
		return fileLock{}, err
	}
	_, _ = fmt.Fprintf(file, "pid=%d time=%s\n", os.Getpid(), time.Now().UTC().Format(time.RFC3339))
	return fileLock{path: path, file: file}, nil
}

func (l fileLock) release() {
	if l.file != nil {
		_ = l.file.Close()
	}
	_ = os.Remove(l.path)
}

func loadEnv(paths ...string) (map[string]string, error) {
	values := map[string]string{}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		parsed, err := parseEnv(data)
		if err != nil {
			return nil, fmt.Errorf("parse env file %s: %w", path, err)
		}
		for key, value := range parsed {
			values[key] = value
		}
	}
	return values, nil
}

func parseEnv(data []byte) (map[string]string, error) {
	values := map[string]string{}
	lines := strings.Split(string(data), "\n")
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("line %d must be KEY=VALUE", i+1)
		}
		key = strings.TrimSpace(key)
		if key == "" {
			return nil, fmt.Errorf("line %d has empty key", i+1)
		}
		values[key] = strings.TrimSpace(value)
	}
	return values, nil
}

func checkRequiredEnv(required []string, values map[string]string) error {
	missing := []string{}
	for _, key := range required {
		if _, ok := values[key]; !ok {
			missing = append(missing, key)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return fmt.Errorf("missing required env values: %s", strings.Join(missing, ", "))
	}
	return nil
}

func writeEnvFile(path string, values map[string]string) error {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var builder strings.Builder
	for _, key := range keys {
		builder.WriteString(key)
		builder.WriteByte('=')
		builder.WriteString(values[key])
		builder.WriteByte('\n')
	}
	return atomicWrite(path, []byte(builder.String()), 0o600)
}

func atomicWrite(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() {
		_ = os.Remove(tmpPath)
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}
