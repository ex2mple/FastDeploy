package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	DefaultSSHPort        = 22
	DefaultPullPolicy     = "missing"
	DefaultCertResolver   = "letsencrypt"
	DefaultProxyNetwork   = "fastdeploy_proxy"
	DefaultServerRoot     = "/var/lib/fast-deploy"
	DefaultConfigFilename = "fast-deploy.yaml"
)

var (
	namePattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)
	secretPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// nameHint explains namePattern in human terms, for use in error messages.
const nameHint = "may contain lowercase letters, digits, '.', '_' and '-', must start with a letter or digit, max 63 chars"

// secretKeyHint explains secretPattern in human terms, for use in error messages.
const secretKeyHint = "letters, digits and '_', starting with a letter or '_'"

// DefaultComposeFilenames are probed in order when compose.files is omitted.
var DefaultComposeFilenames = []string{"docker-compose.yml", "docker-compose.yaml", "compose.yml", "compose.yaml"}

// DetectComposeFile returns the first default Compose filename that exists in dir.
func DetectComposeFile(dir string) (string, bool) {
	for _, name := range DefaultComposeFilenames {
		if info, err := os.Stat(filepath.Join(dir, name)); err == nil && !info.IsDir() {
			return name, true
		}
	}
	return "", false
}

type Config struct {
	Version string            `yaml:"version"`
	App     App               `yaml:"app"`
	Targets map[string]Target `yaml:"targets"`
	Source  Source            `yaml:"source"`
	Compose Compose           `yaml:"compose"`
	Routes  []Route           `yaml:"routes"`
	Env     Env               `yaml:"env"`
	Hooks   Hooks             `yaml:"hooks"`

	baseDir string
}

type App struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
}

type Target struct {
	Host    string        `yaml:"host"`
	Port    int           `yaml:"port"`
	User    string        `yaml:"user"`
	AppDir  string        `yaml:"app_dir"`
	Source  *TargetSource `yaml:"source"`
	Compose *Compose      `yaml:"compose"`
	Routes  []Route       `yaml:"routes"`
	Env     *Env          `yaml:"env"`
}

type Source struct {
	Type   string `yaml:"type"`
	Repo   string `yaml:"repo"`
	Ref    string `yaml:"ref"`
	Subdir string `yaml:"subdir"`
	Auth   Auth   `yaml:"auth"`
}

type TargetSource struct {
	Ref    string `yaml:"ref"`
	Subdir string `yaml:"subdir"`
}

type Auth struct {
	Method string `yaml:"method"`
	Secret string `yaml:"secret"`
}

type Compose struct {
	Project       string   `yaml:"project"`
	Files         []string `yaml:"files"`
	Profiles      []string `yaml:"profiles"`
	Pull          string   `yaml:"pull"`
	Build         *bool    `yaml:"build"`
	RemoveOrphans *bool    `yaml:"remove_orphans"`
}

type Env struct {
	Profile  string   `yaml:"profile"`
	Required []string `yaml:"required"`
}

type Hooks struct {
	PreDeploy  []string `yaml:"preDeploy"`
	PostDeploy []string `yaml:"postDeploy"`
}

type Route struct {
	Name        string   `yaml:"name"`
	Host        string   `yaml:"host"`
	Service     string   `yaml:"service"`
	Port        int      `yaml:"port"`
	PathPrefix  string   `yaml:"pathPrefix"`
	Entrypoint  string   `yaml:"entrypoint"`
	TLS         *TLS     `yaml:"tls"`
	Middlewares []string `yaml:"middlewares"`
	Normalized  RouteTLS `yaml:"-"`
}

type TLS struct {
	Enabled      *bool       `yaml:"enabled"`
	CertResolver string      `yaml:"certResolver"`
	Options      string      `yaml:"options"`
	Domains      []TLSDomain `yaml:"domains"`
}

type TLSDomain struct {
	Main string   `yaml:"main"`
	SANs []string `yaml:"sans"`
}

type RouteTLS struct {
	Enabled      bool
	CertResolver string
	Options      string
	Domains      []TLSDomain
}

type Plan struct {
	App     App
	Target  NormalizedTarget
	Source  Source
	Compose NormalizedCompose
	Routes  []NormalizedRoute
	Env     Env
	Hooks   Hooks
}

type NormalizedTarget struct {
	Name   string
	Host   string
	Port   int
	User   string
	AppDir string
}

type NormalizedCompose struct {
	Project       string
	Files         []string
	Profiles      []string
	Pull          string
	Build         bool
	RemoveOrphans bool
}

type NormalizedRoute struct {
	Name        string
	Host        string
	Service     string
	Port        int
	PathPrefix  string
	Entrypoint  string
	TLS         RouteTLS
	Middlewares []string
}

func LoadProject(path string) (*Config, error) {
	if path == "" {
		path = DefaultConfigFilename
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("no %s found in this directory — run `fd init` to create one", filepath.Base(path))
		}
		return nil, err
	}

	var cfg Config
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}

	cfg.baseDir = filepath.Dir(path)
	if len(cfg.Compose.Files) == 0 {
		if name, ok := DetectComposeFile(cfg.baseDir); ok {
			cfg.Compose.Files = []string{name}
		} else {
			return nil, fmt.Errorf("no Docker Compose file found next to %s — create docker-compose.yml or list your files under compose.files", path)
		}
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if err := cfg.validateComposeFilePaths(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (c *Config) Validate() error {
	if c.Version != "1" {
		return fmt.Errorf("unsupported config version %q — set: version: \"1\"", c.Version)
	}
	if !namePattern.MatchString(c.App.Name) {
		return fmt.Errorf("app.name %q is invalid: %s (example: my-api)", c.App.Name, nameHint)
	}
	if len(c.Targets) == 0 {
		return fmt.Errorf("at least one target is required")
	}
	if err := validateSource(c.Source, "source"); err != nil {
		return err
	}
	if err := validateCompose(c.Compose, "compose", true); err != nil {
		return err
	}
	if err := validateEnv(c.Env, "env"); err != nil {
		return err
	}
	if err := validateRoutes(c.Routes, "routes"); err != nil {
		return err
	}

	for name, target := range c.Targets {
		if !namePattern.MatchString(name) {
			return fmt.Errorf("target name %q is invalid: %s", name, nameHint)
		}
		if target.Host == "" {
			return fmt.Errorf("targets.%s.host is required — the SSH destination of your server, e.g. root@203.0.113.10 or an ~/.ssh/config alias", name)
		}
		if target.Port != 0 && (target.Port < 1 || target.Port > 65535) {
			return fmt.Errorf("targets.%s.port must be between 1 and 65535", name)
		}
		if target.Source != nil {
			if target.Source.Ref == "" && target.Source.Subdir == "" {
				return fmt.Errorf("targets.%s.source must set ref or subdir", name)
			}
			if err := validateSourceSubdir(target.Source.Subdir, "targets."+name+".source"); err != nil {
				return err
			}
		}
		if target.Compose != nil {
			if err := validateCompose(*target.Compose, "targets."+name+".compose", false); err != nil {
				return err
			}
		}
		if target.Env != nil {
			if err := validateEnv(*target.Env, "targets."+name+".env"); err != nil {
				return err
			}
		}
		if target.Routes != nil {
			if err := validateRoutes(target.Routes, "targets."+name+".routes"); err != nil {
				return err
			}
		}
		if _, err := c.Plan(name); err != nil {
			return err
		}
	}

	return nil
}

func (c *Config) Plan(targetName string) (Plan, error) {
	target, ok := c.Targets[targetName]
	if !ok {
		return Plan{}, fmt.Errorf("target %q not found", targetName)
	}

	source := c.Source
	if target.Source != nil {
		if target.Source.Ref != "" {
			source.Ref = target.Source.Ref
		}
		if target.Source.Subdir != "" {
			source.Subdir = target.Source.Subdir
		}
	}
	source.Auth.Method = normalizeAuthMethod(source.Repo, source.Auth.Method)

	compose := mergeCompose(c.Compose, target.Compose)
	if compose.Project == "" {
		compose.Project = composeProjectDefault(c.App.Name, targetName)
	}
	if compose.Pull == "" {
		compose.Pull = DefaultPullPolicy
	}
	build := false
	if compose.Build != nil {
		build = *compose.Build
	}
	removeOrphans := true
	if compose.RemoveOrphans != nil {
		removeOrphans = *compose.RemoveOrphans
	}

	env := c.Env
	if target.Env != nil {
		if target.Env.Profile != "" {
			env.Profile = target.Env.Profile
		}
		if target.Env.Required != nil {
			env.Required = append([]string(nil), target.Env.Required...)
		}
	}
	if env.Profile == "" {
		env.Profile = targetName
	}

	routes := c.Routes
	if target.Routes != nil {
		routes = target.Routes
	}
	normalizedRoutes, err := normalizeRoutes(c.App.Name, targetName, routes)
	if err != nil {
		return Plan{}, err
	}

	port := target.Port
	if port == 0 {
		port = DefaultSSHPort
	}
	appDir := target.AppDir
	if appDir == "" {
		appDir = filepath.Join(DefaultServerRoot, "apps", c.App.Name, targetName)
	}

	return Plan{
		App: c.App,
		Target: NormalizedTarget{
			Name:   targetName,
			Host:   target.Host,
			Port:   port,
			User:   target.User,
			AppDir: appDir,
		},
		Source: source,
		Compose: NormalizedCompose{
			Project:       compose.Project,
			Files:         append([]string(nil), compose.Files...),
			Profiles:      append([]string(nil), compose.Profiles...),
			Pull:          compose.Pull,
			Build:         build,
			RemoveOrphans: removeOrphans,
		},
		Routes: normalizedRoutes,
		Env:    env,
		Hooks:  c.Hooks,
	}, nil
}

// composeProjectDefault builds the default Compose project name for a target.
// app.name and target names may contain dots (namePattern allows them), but
// Docker Compose project names must match ^[a-z0-9][a-z0-9_-]*$, so dots are
// replaced with dashes.
func composeProjectDefault(appName, targetName string) string {
	return strings.ReplaceAll(appName, ".", "-") + "-" + strings.ReplaceAll(targetName, ".", "-")
}

func (c *Config) TargetNames() []string {
	names := make([]string, 0, len(c.Targets))
	for name := range c.Targets {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (c *Config) validateComposeFilePaths() error {
	for _, targetName := range c.TargetNames() {
		plan, err := c.Plan(targetName)
		if err != nil {
			return err
		}
		for _, file := range plan.Compose.Files {
			if filepath.IsAbs(file) {
				return fmt.Errorf("target %s compose file %q must be relative", targetName, file)
			}
			clean := filepath.Clean(file)
			if clean == "." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || clean == ".." {
				return fmt.Errorf("target %s compose file %q must stay inside the project", targetName, file)
			}
		}
	}
	return nil
}

func validateSource(source Source, path string) error {
	if source.Type != "git" {
		return fmt.Errorf("%s.type must be git", path)
	}
	if source.Repo == "" {
		return fmt.Errorf("%s.repo is required", path)
	}
	if err := validateSourceSubdir(source.Subdir, path); err != nil {
		return err
	}
	method := source.Auth.Method
	if method != "" && method != "none" && method != "server_ssh_key" && method != "ssh_agent_forwarding" && method != "https_token" {
		return fmt.Errorf("%s.auth.method is invalid", path)
	}
	if source.Auth.Secret != "" && !secretPattern.MatchString(source.Auth.Secret) {
		return fmt.Errorf("%s.auth.secret %q is invalid: secret names use %s", path, source.Auth.Secret, secretKeyHint)
	}
	return nil
}

func validateSourceSubdir(subdir, path string) error {
	if subdir == "" {
		return nil
	}
	if filepath.IsAbs(subdir) {
		return fmt.Errorf("%s.subdir must be relative", path)
	}
	clean := filepath.Clean(subdir)
	if clean == "." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || clean == ".." {
		return fmt.Errorf("%s.subdir must stay inside the project", path)
	}
	return nil
}

func validateCompose(compose Compose, path string, filesRequired bool) error {
	if compose.Project != "" && !namePattern.MatchString(compose.Project) {
		return fmt.Errorf("%s.project %q is invalid: %s", path, compose.Project, nameHint)
	}
	if filesRequired && len(compose.Files) == 0 {
		return fmt.Errorf("%s.files must contain at least one file", path)
	}
	for i, file := range compose.Files {
		if strings.TrimSpace(file) == "" {
			return fmt.Errorf("%s.files[%d] must not be empty", path, i)
		}
	}
	if compose.Pull != "" && compose.Pull != "missing" && compose.Pull != "always" && compose.Pull != "never" {
		return fmt.Errorf("%s.pull %q is invalid — use one of: missing, always, never", path, compose.Pull)
	}
	return nil
}

func validateEnv(env Env, path string) error {
	for i, key := range env.Required {
		if !secretPattern.MatchString(key) {
			return fmt.Errorf("%s.required[%d] %q is invalid: env keys use %s (example: DATABASE_URL)", path, i, key, secretKeyHint)
		}
	}
	return nil
}

func validateRoutes(routes []Route, path string) error {
	seen := map[string]struct{}{}
	for i, route := range routes {
		routePath := fmt.Sprintf("%s[%d]", path, i)
		if route.Name != "" {
			if !namePattern.MatchString(route.Name) {
				return fmt.Errorf("%s.name %q is invalid: %s", routePath, route.Name, nameHint)
			}
			if _, ok := seen[route.Name]; ok {
				return fmt.Errorf("%s.name %q is duplicated", routePath, route.Name)
			}
			seen[route.Name] = struct{}{}
		}
		if route.Host == "" {
			return fmt.Errorf("%s.host is required", routePath)
		}
		if route.Service == "" {
			return fmt.Errorf("%s.service is required", routePath)
		}
		if route.Port < 1 || route.Port > 65535 {
			return fmt.Errorf("%s.port must be between 1 and 65535", routePath)
		}
		if route.PathPrefix != "" && !strings.HasPrefix(route.PathPrefix, "/") {
			return fmt.Errorf("%s.pathPrefix must start with /", routePath)
		}
		for j, middleware := range route.Middlewares {
			if middleware == "" {
				return fmt.Errorf("%s.middlewares[%d] must not be empty", routePath, j)
			}
		}
		if route.TLS != nil {
			for j, domain := range route.TLS.Domains {
				if domain.Main == "" {
					return fmt.Errorf("%s.tls.domains[%d].main is required", routePath, j)
				}
			}
		}
	}
	return nil
}

func mergeCompose(base Compose, override *Compose) Compose {
	merged := base
	if override == nil {
		return merged
	}
	if override.Project != "" {
		merged.Project = override.Project
	}
	if override.Files != nil {
		merged.Files = append([]string(nil), override.Files...)
	}
	if override.Profiles != nil {
		merged.Profiles = append([]string(nil), override.Profiles...)
	}
	if override.Pull != "" {
		merged.Pull = override.Pull
	}
	if override.Build != nil {
		merged.Build = override.Build
	}
	if override.RemoveOrphans != nil {
		merged.RemoveOrphans = override.RemoveOrphans
	}
	return merged
}

func normalizeRoutes(appName, targetName string, routes []Route) ([]NormalizedRoute, error) {
	normalized := make([]NormalizedRoute, 0, len(routes))
	seen := map[string]struct{}{}
	for _, route := range routes {
		name := route.Name
		if name == "" {
			name = generatedRouteName(route)
		}
		routerName := generatedTraefikName(appName, targetName, name)
		if _, ok := seen[routerName]; ok {
			return nil, fmt.Errorf("generated route name %q is duplicated", routerName)
		}
		seen[routerName] = struct{}{}

		tls := normalizeTLS(route.TLS)
		entrypoint := route.Entrypoint
		if entrypoint == "" {
			if tls.Enabled {
				entrypoint = "websecure"
			} else {
				entrypoint = "web"
			}
		}

		normalized = append(normalized, NormalizedRoute{
			Name:        routerName,
			Host:        route.Host,
			Service:     route.Service,
			Port:        route.Port,
			PathPrefix:  route.PathPrefix,
			Entrypoint:  entrypoint,
			TLS:         tls,
			Middlewares: append([]string(nil), route.Middlewares...),
		})
	}
	return normalized, nil
}

func normalizeTLS(tls *TLS) RouteTLS {
	normalized := RouteTLS{
		Enabled:      true,
		CertResolver: DefaultCertResolver,
	}
	if tls == nil {
		return normalized
	}
	if tls.Enabled != nil {
		normalized.Enabled = *tls.Enabled
	}
	normalized.CertResolver = tls.CertResolver
	if normalized.CertResolver == "" && normalized.Enabled {
		normalized.CertResolver = DefaultCertResolver
	}
	if !normalized.Enabled {
		normalized.CertResolver = ""
	}
	normalized.Options = tls.Options
	normalized.Domains = append([]TLSDomain(nil), tls.Domains...)
	return normalized
}

func normalizeAuthMethod(repo, method string) string {
	if method != "" {
		return method
	}
	if strings.HasPrefix(repo, "git@") || strings.HasPrefix(repo, "ssh://") {
		return "server_ssh_key"
	}
	return "none"
}

func generatedRouteName(route Route) string {
	source := strings.Join([]string{route.Host, route.PathPrefix, route.Service, fmt.Sprint(route.Port)}, "-")
	slug := slugify(source)
	if len(slug) > 44 {
		slug = slug[:44]
		slug = strings.Trim(slug, "-._")
	}
	if slug == "" {
		return "route"
	}
	return slug
}

func generatedTraefikName(appName, targetName, routeName string) string {
	name := slugify(appName + "-" + targetName + "-" + routeName)
	if len(name) > 63 {
		name = name[:63]
		name = strings.Trim(name, "-._")
	}
	return name
}

func slugify(value string) string {
	value = strings.ToLower(value)
	var builder strings.Builder
	lastDash := false
	for _, r := range value {
		// Dots are intentionally NOT preserved: the slug becomes a Traefik
		// router/service name, and Traefik uses '.' as the label-key separator.
		// A name like "...-deploy.example.com-..." would be parsed as nested keys,
		// the loadbalancer port would never bind to the service, and the route
		// would return 503. Underscores and digits are safe in Traefik names.
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			builder.WriteRune(r)
			lastDash = false
			continue
		}
		if !lastDash {
			builder.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(builder.String(), "-._")
}
