package cli

import (
	"fmt"
	"io"
	"os"
)

const (
	ansiReset = "\x1b[0m"
	ansiBold  = "\x1b[1m"
	ansiDim   = "\x1b[2m"
	ansiRed   = "\x1b[31m"
	ansiGreen = "\x1b[32m"
	ansiCyan  = "\x1b[36m"
)

type styler struct{ enabled bool }

func newStyler(w io.Writer) styler { return styler{enabled: stylingEnabled(w)} }

func stylingEnabled(w io.Writer) bool {
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func (s styler) wrap(code, text string) string {
	if !s.enabled {
		return text
	}
	return code + text + ansiReset
}

// heading renders a bold section title.
func (s styler) heading(text string) string { return s.wrap(ansiBold, text) }

// step renders a "==> " progress line for a phase the tool is entering.
func (s styler) step(text string) string { return s.wrap(ansiCyan+ansiBold, "==>") + " " + text }

// ok / fail render one-line outcomes.
func (s styler) ok(text string) string   { return s.wrap(ansiGreen, "✓") + " " + text }
func (s styler) fail(text string) string { return s.wrap(ansiRed, "✗") + " " + text }

// dim renders secondary detail (remote command output, hints).
func (s styler) dim(text string) string { return s.wrap(ansiDim, text) }

// note renders an indented explanation of what a step does and why.
func (s styler) note(text string) string { return s.wrap(ansiDim, "    "+text) }

// stepf writes a styled "==> " progress line, formatting the message inline.
func (s styler) stepf(w io.Writer, format string, a ...any) {
	fmt.Fprintln(w, s.step(fmt.Sprintf(format, a...)))
}
