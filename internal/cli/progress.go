package cli

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
)

const (
	// ansiEraseLine returns the cursor to column 0 and erases the line, so a
	// transient line can be painted over or removed.
	ansiEraseLine = "\r\x1b[2K"

	defaultProgressWidth = 80
)

// agentPhasePattern matches the agent's phase trace lines, e.g.
// "deploy shop/production: syncing repository". App and target segments
// follow config.namePattern.
var agentPhasePattern = regexp.MustCompile(`^[a-z][a-z0-9-]* [a-z0-9][a-z0-9._-]*/[a-z0-9][a-z0-9._-]*: .+`)

func isAgentPhaseLine(line string) bool {
	return agentPhasePattern.MatchString(line)
}

// collapsingWriter reshapes the remote agent's stderr stream for a terminal:
// phase lines become permanent "==>" steps, everything else is a single dim
// line rewritten in place so command noise does not scroll the screen. The
// raw stream is buffered so it can be replayed when the agent fails. When
// the destination is not a terminal the stream passes through unchanged.
type collapsingWriter struct {
	out       io.Writer
	st        styler
	enabled   bool
	width     int
	raw       bytes.Buffer
	line      bytes.Buffer
	transient bool
}

func newCollapsingWriter(out io.Writer) *collapsingWriter {
	width := defaultProgressWidth
	if cols, err := strconv.Atoi(os.Getenv("COLUMNS")); err == nil && cols > 20 {
		width = cols
	}
	st := newStyler(out)
	return &collapsingWriter{
		out:     out,
		st:      st,
		enabled: st.enabled,
		width:   width,
	}
}

func (w *collapsingWriter) Write(p []byte) (int, error) {
	if !w.enabled {
		return w.out.Write(p)
	}
	w.raw.Write(p)
	for _, b := range p {
		if b == '\n' || b == '\r' {
			w.handleLine(w.line.String())
			w.line.Reset()
			continue
		}
		w.line.WriteByte(b)
	}
	return len(p), nil
}

func (w *collapsingWriter) handleLine(line string) {
	if strings.TrimSpace(line) == "" {
		return
	}
	if isAgentPhaseLine(line) {
		w.clearTransient()
		// Keep "==>" and the phase text inside one style span so the step
		// renders as a single unit.
		fmt.Fprintln(w.out, w.st.wrap(ansiCyan+ansiBold, "==> "+line))
		return
	}
	w.transient = true
	fmt.Fprint(w.out, ansiEraseLine+w.st.dim(truncateLine("    "+line, w.width)))
}

func (w *collapsingWriter) clearTransient() {
	if !w.transient {
		return
	}
	fmt.Fprint(w.out, ansiEraseLine)
	w.transient = false
}

// finish flushes an unterminated trailing line and clears the transient
// line. Call once after the remote command returns, before printing the
// outcome.
func (w *collapsingWriter) finish() {
	if !w.enabled {
		return
	}
	if w.line.Len() > 0 {
		w.handleLine(w.line.String())
		w.line.Reset()
	}
	w.clearTransient()
}

// replayOnFailure writes the buffered raw stream after a failed command so
// the operator sees the output that was collapsed away. No-op in
// passthrough mode, where everything was already shown.
func (w *collapsingWriter) replayOnFailure() {
	if !w.enabled || w.raw.Len() == 0 {
		return
	}
	fmt.Fprintln(w.out, w.st.dim("--- remote output ---"))
	fmt.Fprint(w.out, w.raw.String())
	if !strings.HasSuffix(w.raw.String(), "\n") {
		fmt.Fprintln(w.out)
	}
}

func truncateLine(s string, width int) string {
	runes := []rune(s)
	if len(runes) <= width {
		return s
	}
	if width <= 1 {
		return string(runes[:width])
	}
	return string(runes[:width-1]) + "…"
}
