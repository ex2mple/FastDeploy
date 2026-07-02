package cli

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestStylerDisabledForNonTTY(t *testing.T) {
	var buf bytes.Buffer
	s := newStyler(&buf) // bytes.Buffer — не терминал
	if got := s.step("Deploying"); got != "==> Deploying" {
		t.Fatalf("expected plain text, got %q", got)
	}
}

func TestStylerDisabledPlainText(t *testing.T) {
	s := styler{enabled: false}

	if got := s.fail("boom"); got != "✗ boom" {
		t.Fatalf("expected plain fail text, got %q", got)
	}
	if got := s.dim("detail"); got != "detail" {
		t.Fatalf("expected plain dim text, got %q", got)
	}
	if got := s.note("explanation"); got != "    explanation" {
		t.Fatalf("expected indented plain note text, got %q", got)
	}
	if got := s.heading("Title"); got != "Title" {
		t.Fatalf("expected plain heading text, got %q", got)
	}
	if got := s.ok("done"); got != "✓ done" {
		t.Fatalf("expected plain ok text, got %q", got)
	}

	for name, got := range map[string]string{
		"fail":    s.fail("boom"),
		"dim":     s.dim("detail"),
		"note":    s.note("explanation"),
		"heading": s.heading("Title"),
		"ok":      s.ok("done"),
		"step":    s.step("Deploying"),
	} {
		if strings.Contains(got, "\x1b[") {
			t.Fatalf("%s: expected no ANSI codes when disabled, got %q", name, got)
		}
	}
}

func TestStylerEmitsANSIWhenForced(t *testing.T) {
	s := styler{enabled: true}
	if got := s.ok("done"); !strings.Contains(got, "\x1b[32m") || !strings.Contains(got, "done") {
		t.Fatalf("expected green ANSI, got %q", got)
	}
}

func TestStylerEnabledIncludesReset(t *testing.T) {
	s := styler{enabled: true}

	for name, got := range map[string]string{
		"step": s.step("Deploying"),
		"ok":   s.ok("done"),
		"fail": s.fail("boom"),
	} {
		if !strings.Contains(got, "\x1b[0m") {
			t.Fatalf("%s: expected ANSI reset when enabled, got %q", name, got)
		}
	}
}

func TestStylerRespectsNoColor(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	if stylingEnabled(os.Stdout) {
		t.Fatal("NO_COLOR must disable styling")
	}
}
