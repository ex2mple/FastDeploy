package envstore

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ex2mple/FastDeploy/internal/config"
)

type Store struct {
	Root string
}

func (s Store) root() string {
	if s.Root == "" {
		return config.DefaultServerRoot
	}
	return s.Root
}

func (s Store) Push(app, profile string, content []byte) error {
	if err := validateAppProfile(app, profile); err != nil {
		return err
	}
	if _, err := parseEnv(content); err != nil {
		return err
	}
	return atomicWrite(s.profilePath(app, profile), content, 0o600)
}

func (s Store) SetSecret(app, profile, key, value string) error {
	if err := validateAppProfile(app, profile); err != nil {
		return err
	}
	if key == "" || strings.ContainsAny(key, "=\n\r\t ") {
		return fmt.Errorf("invalid secret key %q", key)
	}
	path := s.secretPath(app, profile)
	values := map[string]string{}
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err == nil {
		values, err = parseEnv(data)
		if err != nil {
			return err
		}
	}
	values[key] = value
	return writeEnvMap(path, values)
}

func (s Store) List(app, profile string) ([]string, error) {
	if err := validateAppProfile(app, profile); err != nil {
		return nil, err
	}
	values := map[string]string{}
	for _, path := range []string{s.profilePath(app, profile), s.secretPath(app, profile)} {
		data, err := os.ReadFile(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		parsed, err := parseEnv(data)
		if err != nil {
			return nil, err
		}
		for key := range parsed {
			values[key] = ""
		}
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys, nil
}

func (s Store) profilePath(app, profile string) string {
	return filepath.Join(s.root(), "env", app, profile+".env")
}

func (s Store) secretPath(app, profile string) string {
	return filepath.Join(s.root(), "secrets", "env", app, profile+".env")
}

func validateAppProfile(app, profile string) error {
	if app == "" {
		return fmt.Errorf("app is required")
	}
	if profile == "" {
		return fmt.Errorf("env profile is required")
	}
	return nil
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

func writeEnvMap(path string, values map[string]string) error {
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
