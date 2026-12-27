package cargoproj

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"os/exec"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/capbuf"
	"github.com/Che4ter/agent-buenzli/core/go/proctree"
)

const (
	// waitDelay is how long a child's pipes are waited for after it ended or was killed (unit:
	// time.Duration).
	waitDelay = 2 * time.Second
	// maxStderr is what is kept of a child's stderr without a Call.MaxErr (unit: bytes).
	maxStderr = 256 << 10
	// maxLine is the longest line a Call.Line gets (unit: bytes).
	maxLine = 1 << 20
)

// A Call is one child process.
type Call struct {
	Dir, Name string
	Args      []string
	Stdin     []byte
	MaxOut    int64 // cap of Output.Stdout in bytes
	MaxErr    int64 // cap of Output.Stderr in bytes; 0 is 256 KiB
	// Line, when set, gets stdout line by line, without the newline, and Output.Stdout stays
	// empty. The slice is only valid during the call. A line over 1 MiB is dropped. It is called
	// from another goroutine than the caller's (the last line, without a newline, from Run's own),
	// never two calls at once and never after Run returned. It must not panic, since a recover of
	// the caller does not catch that, and must not block, since Run waits for it.
	Line func(line []byte)
}

// Output is what a child printed and how it ended.
type Output struct {
	Stdout, Stderr []byte // the first bytes of each: Stdout up to Call.MaxOut, Stderr up to Call.MaxErr
	// Code is the exit code. It is -1 when there is none, which is never a clean run: with an
	// error, and with a nil error for a child that a signal killed.
	Code int
	// Something of the stream is missing: bytes past its cap, or for stdout a whole line too.
	StdoutTruncated, StderrTruncated bool
}

// A RunFunc runs a Call as Run does.
type RunFunc func(ctx context.Context, c Call) (Output, error)

// Run runs c in the process environment with rustup's toolchain downloads off and cargo's
// terminal settings fixed (no colour, no progress bar, neither quiet nor verbose, whatever a
// .cargo/config.toml says), and waits for it. A non-zero exit is no error, and neither is a child
// that a signal killed: its Code is -1, which is not a clean run. A program that is not there is an
// error wrapping exec.ErrNotFound. The output is returned with an error too.
//
// When ctx ends, the child is killed with everything in its process group and the error is
// ctx.Err(), also when the child had already exited and only its pipes were still awaited.
// Run may then return up to 2 s after ctx ended. A process that left the group, or one that a
// child left behind when it exited by itself, lives on.
func Run(ctx context.Context, c Call) (Output, error) {
	cmd := exec.CommandContext(ctx, c.Name, c.Args...)
	cmd.Dir = c.Dir
	// Environ, read after Dir is set, holds the PWD of Dir. Of two entries for one name the child
	// gets the last.
	cmd.Env = append(cmd.Environ(),
		"RUSTUP_AUTO_INSTALL=0",
		"CARGO_TERM_COLOR=never",
		"CARGO_TERM_PROGRESS_WHEN=never",
		"CARGO_TERM_QUIET=false",
		"CARGO_TERM_VERBOSE=false",
	)
	if c.Stdin != nil {
		cmd.Stdin = bytes.NewReader(c.Stdin)
	}
	stdout, stderr := capbuf.New(int(c.MaxOut)), capbuf.New(int(cmp.Or(c.MaxErr, maxStderr)))
	cmd.Stdout, cmd.Stderr = stdout, stderr
	var lines *lineWriter
	if c.Line != nil {
		lines = &lineWriter{line: c.Line}
		cmd.Stdout = lines
	}
	cmd.WaitDelay = waitDelay
	err := proctree.Run(ctx, cmd, proctree.Group)
	if lines != nil && ctx.Err() == nil {
		lines.end()
	}
	out := Output{
		Stdout:          stdout.Bytes(),
		Stderr:          stderr.Bytes(),
		StdoutTruncated: stdout.Cut() || (lines != nil && lines.dropped),
		StderrTruncated: stderr.Cut(),
	}
	var exit *exec.ExitError
	switch ctxErr := ctx.Err(); {
	case ctxErr != nil:
		out.Code = -1
		return out, ctxErr
	case errors.As(err, &exit):
		out.Code = exit.ExitCode()
	// The child exited with 0 and left a process that held its pipes: what it printed is read.
	case errors.Is(err, exec.ErrWaitDelay):
	case err != nil:
		out.Code = -1
		return out, err
	}
	return out, nil
}

// lineWriter cuts what is written to it into lines of at most maxLine bytes. It has no ReadFrom,
// so every byte of a child passes Write.
type lineWriter struct {
	line    func([]byte)
	buf     []byte // the line so far
	skip    bool   // the line so far is over maxLine: drop up to its end
	dropped bool   // a line was dropped
}

// Write takes all of p, so the child is not stopped.
func (w *lineWriter) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		part, rest, ends := bytes.Cut(p, []byte{'\n'})
		switch {
		case w.skip:
		case len(w.buf)+len(part) > maxLine:
			w.skip, w.dropped = true, true
			w.buf = w.buf[:0]
		default:
			w.buf = append(w.buf, part...)
		}
		if ends {
			if !w.skip {
				w.line(w.buf)
			}
			w.buf, w.skip = w.buf[:0], false
		}
		p = rest
	}
	return n, nil
}

// end gives a last line that has no newline.
func (w *lineWriter) end() {
	if len(w.buf) > 0 {
		w.line(w.buf)
		w.buf = w.buf[:0]
	}
}
