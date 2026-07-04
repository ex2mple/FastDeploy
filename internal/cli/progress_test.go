package cli

import (
	"bytes"
	"strings"
	"testing"
)

// enabledWriter returns a collapsingWriter forced into TTY mode with a
// deterministic width, writing to buf.
func enabledWriter(buf *bytes.Buffer, width int) *collapsingWriter {
	return &collapsingWriter{out: buf, st: styler{enabled: true}, enabled: true, width: width}
}

func TestCollapsingWriterPassthroughWhenDisabled(t *testing.T) {
	var buf bytes.Buffer
	w := &collapsingWriter{out: &buf, st: styler{enabled: false}, enabled: false, width: 80}

	input := "deploy shop/production: preparing\nContainer shop-web-1 Started\npartial"
	if _, err := w.Write([]byte(input)); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	w.finish()
	if buf.String() != input {
		t.Fatalf("passthrough output = %q, want %q", buf.String(), input)
	}
}

func TestCollapsingWriterPhaseLinesBecomeSteps(t *testing.T) {
	var buf bytes.Buffer
	w := enabledWriter(&buf, 80)

	if _, err := w.Write([]byte("deploy shop/production: syncing repository\ndeploy shop/production: docker compose up\n")); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	w.finish()

	got := buf.String()
	for _, want := range []string{
		"==> deploy shop/production: syncing repository",
		"==> deploy shop/production: docker compose up",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("output %q missing %q", got, want)
		}
	}
}

func TestCollapsingWriterNoiseIsTransient(t *testing.T) {
	var buf bytes.Buffer
	w := enabledWriter(&buf, 80)

	if _, err := w.Write([]byte("deploy shop/production: docker compose up\n Container shop-web-1 Starting\n Container shop-web-1 Started\n")); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	w.finish()

	got := buf.String()
	// Noise lines are painted over the same line and erased at the end:
	// each starts with erase-line, none is committed with a newline.
	if !strings.Contains(got, ansiEraseLine+"\x1b[2m     Container shop-web-1 Starting"+ansiReset) {
		t.Fatalf("output %q missing transient render of first noise line", got)
	}
	if strings.Contains(got, "Started\n") {
		t.Fatalf("noise line was committed with a newline: %q", got)
	}
	if !strings.HasSuffix(got, ansiEraseLine) {
		t.Fatalf("finish() must erase the transient line, got %q", got)
	}
}

func TestCollapsingWriterPhaseAfterNoiseClearsTransient(t *testing.T) {
	var buf bytes.Buffer
	w := enabledWriter(&buf, 80)

	if _, err := w.Write([]byte("noise line\ndeploy shop/production: complete\n")); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	w.finish()

	// The step line must start at column 0 of an erased line, not append
	// to the transient noise.
	if !strings.Contains(buf.String(), ansiEraseLine+"\x1b[36m") {
		t.Fatalf("expected erase before step line, got %q", buf.String())
	}
}

func TestCollapsingWriterHandlesChunkedWrites(t *testing.T) {
	var buf bytes.Buffer
	w := enabledWriter(&buf, 80)

	for _, chunk := range []string{"deploy shop/produc", "tion: preparing\nCont", "ainer x Started\n"} {
		if _, err := w.Write([]byte(chunk)); err != nil {
			t.Fatalf("Write() error = %v", err)
		}
	}
	w.finish()
	if !strings.Contains(buf.String(), "==> deploy shop/production: preparing") {
		t.Fatalf("chunked phase line not assembled: %q", buf.String())
	}
}

func TestCollapsingWriterTruncatesLongTransientLines(t *testing.T) {
	var buf bytes.Buffer
	w := enabledWriter(&buf, 20)

	if _, err := w.Write([]byte(strings.Repeat("x", 100) + "\n")); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	w.finish()
	if strings.Contains(buf.String(), strings.Repeat("x", 17)) {
		t.Fatalf("transient line was not truncated to width: %q", buf.String())
	}
	if !strings.Contains(buf.String(), "…") {
		t.Fatalf("expected ellipsis marker, got %q", buf.String())
	}
}

func TestCollapsingWriterReplayOnFailureDumpsRawStream(t *testing.T) {
	var buf bytes.Buffer
	w := enabledWriter(&buf, 80)

	input := "deploy shop/production: docker compose up\nError response from daemon: boom\n"
	if _, err := w.Write([]byte(input)); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	w.finish()
	w.replayOnFailure()

	got := buf.String()
	if !strings.Contains(got, "--- remote output ---") {
		t.Fatalf("missing replay heading: %q", got)
	}
	if !strings.Contains(got, "Error response from daemon: boom") {
		t.Fatalf("raw stream not replayed: %q", got)
	}
}

func TestCollapsingWriterReplayOnFailureNoopWhenDisabled(t *testing.T) {
	var buf bytes.Buffer
	w := &collapsingWriter{out: &buf, st: styler{enabled: false}, enabled: false, width: 80}

	if _, err := w.Write([]byte("already shown\n")); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	w.finish()
	w.replayOnFailure()
	if got := buf.String(); got != "already shown\n" {
		t.Fatalf("passthrough mode must not replay, got %q", got)
	}
}

func TestCollapsingWriterFlushesTrailingPartialPhaseLine(t *testing.T) {
	var buf bytes.Buffer
	w := enabledWriter(&buf, 80)
	if _, err := w.Write([]byte("deploy shop/production: complete")); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	w.finish()
	if !strings.Contains(buf.String(), "==> deploy shop/production: complete") {
		t.Fatalf("trailing partial phase line was dropped: %q", buf.String())
	}
}

func TestCollapsingWriterTreatsCarriageReturnAsLineBoundary(t *testing.T) {
	var buf bytes.Buffer
	w := enabledWriter(&buf, 80)
	if _, err := w.Write([]byte("Downloading [>   ]\rDownloading [==> ]\rDownloading done\n")); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	w.finish()
	got := buf.String()
	if !strings.Contains(got, ansiEraseLine+"\x1b[2m    Downloading [==> ]"+ansiReset) {
		t.Fatalf("\\r-separated update not rendered as its own transient line: %q", got)
	}
	if strings.Contains(got, "Downloading done\n") {
		t.Fatalf("transient line was committed with a newline: %q", got)
	}
}

func TestIsAgentPhaseLine(t *testing.T) {
	cases := map[string]bool{
		"deploy shop/production: syncing repository":                                    true,
		"deploy my-app/staging: docker compose up":                                      true,
		"Container shop-web-1 Started":                                                  false,
		"Warning: Permanently added 'github.com' (ED25519) to the list of known hosts.": false,
		"git access OK for shop":                                                        false,
		"":                                                                              false,
	}
	for line, want := range cases {
		if got := isAgentPhaseLine(line); got != want {
			t.Fatalf("isAgentPhaseLine(%q) = %v, want %v", line, got, want)
		}
	}
}
