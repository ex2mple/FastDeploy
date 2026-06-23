package envstore

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPushSetSecretAndList(t *testing.T) {
	dir := t.TempDir()
	store := Store{Root: dir}

	if err := store.Push("shop", "production", []byte("DATABASE_URL=postgres://bulk\nSESSION_SECRET=bulk\n")); err != nil {
		t.Fatalf("Push() error = %v", err)
	}
	if err := store.SetSecret("shop", "production", "SESSION_SECRET", "secret"); err != nil {
		t.Fatalf("SetSecret() error = %v", err)
	}
	keys, err := store.List("shop", "production")
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if want := []string{"DATABASE_URL", "SESSION_SECRET"}; !reflect.DeepEqual(keys, want) {
		t.Fatalf("keys = %#v, want %#v", keys, want)
	}

	secretData, err := os.ReadFile(filepath.Join(dir, "secrets", "env", "shop", "production.env"))
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if string(secretData) != "SESSION_SECRET=secret\n" {
		t.Fatalf("secret file = %q", string(secretData))
	}
}

func TestPushRejectsInvalidEnv(t *testing.T) {
	err := (Store{Root: t.TempDir()}).Push("shop", "production", []byte("BROKEN\n"))
	if err == nil || !strings.Contains(err.Error(), "must be KEY=VALUE") {
		t.Fatalf("Push() error = %v, want invalid env error", err)
	}
}
