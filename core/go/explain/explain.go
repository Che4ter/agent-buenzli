// Package explain collects the report of `buenzli explain <harness> <event>`: what the hooks would
// do for a payload (ADR 0006). Handlers get a *Report in HookEnv.Explain; when it is set
// they append what they would do and return an empty decision without acting (no log record, no
// state file, no child process that writes). A nil *Report is inert, so a handler can call it
// unconditionally.
//
// The report is plain text in a stable order: the payload fields read, the project root and how
// it was found, the stacks and why, the hooks that would run in order each with its decision, and
// the output budget with what would be cut.
package explain

import (
	"fmt"
	"strings"
)

// Piece is the output size one hook would add to the context, in the budget's unit.
type Piece struct {
	Hook string
	Size int
}

// Report is the text of one explain run.
type Report struct {
	lines   []string
	pieces  []Piece
	current string
}

// New returns an empty report.
func New() *Report { return &Report{} }

// Enabled reports whether r collects anything (a handler's explain branch tests this).
func (r *Report) Enabled() bool { return r != nil }

// Section starts a titled block, separated from the one before by a blank line.
func (r *Report) Section(title string) {
	if r == nil {
		return
	}
	if len(r.lines) > 0 {
		r.lines = append(r.lines, "")
	}
	r.lines = append(r.lines, title)
}

// Line adds one line (several when the text has line breaks), indented two spaces per level.
func (r *Report) Line(indent int, format string, args ...any) {
	if r == nil {
		return
	}
	pad := strings.Repeat("  ", indent)
	for _, l := range strings.Split(fmt.Sprintf(format, args...), "\n") {
		r.lines = append(r.lines, pad+l)
	}
}

// Hook starts the block of the n-th hook that would run; Output calls that follow belong to it.
func (r *Report) Hook(n int, name, call, stack string) {
	if r == nil {
		return
	}
	r.current = name
	r.Line(1, "%d. %s (%s, stack %s)", n, name, call, stack)
}

// Output records that the current hook would add size (in the budget's unit) to the context.
func (r *Report) Output(size int) {
	if r == nil || size <= 0 {
		return
	}
	if n := len(r.pieces); n > 0 && r.pieces[n-1].Hook == r.current {
		r.pieces[n-1].Size += size
		return
	}
	r.pieces = append(r.pieces, Piece{r.current, size})
}

// Pieces are the outputs the hooks would add, in hook order.
func (r *Report) Pieces() []Piece {
	if r == nil {
		return nil
	}
	return r.pieces
}

// String is the report text, every line ending in a line break.
func (r *Report) String() string {
	if r == nil || len(r.lines) == 0 {
		return ""
	}
	return strings.Join(r.lines, "\n") + "\n"
}
