// Package toolrun runs a tool as a child process, with its output captured and bounded, and says how
// it ended. The hooks of every stack start their tools through it; git has a runner of its own
// (package gitrun).
package toolrun

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"os/exec"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/capbuf"
	"github.com/Che4ter/agent-buenzli/core/go/childenv"
	"github.com/Che4ter/agent-buenzli/core/go/proctree"
)

const (
	// pipeWait is how long a child's pipes are waited for without a Call.PipeWait (unit:
	// time.Duration; unmeasured).
	pipeWait = 2 * time.Second
	// maxStderr is what is kept of a child's stderr without a Call.MaxErr (unit: bytes; unmeasured).
	maxStderr = 256 << 10
	// maxLine is the longest line a Call.Line gets (unit: bytes; unmeasured).
	maxLine = 1 << 20
)

// A Call is one run of a tool.
type Call struct {
	Dir  string
	Env  []string // the whole environment, nil is the process's own; PWD becomes Dir (not on Windows)
	Name string
	Args []string
	// Stdin is what the child reads; nil is nothing.
	Stdin  []byte
	MaxOut int64 // cap of Output.Stdout in bytes
	MaxErr int64 // cap of Output.Stderr in bytes; 0 is 256 KiB
	// Line, when set, gets stdout line by line, without the newline, and Output.Stdout stays
	// empty. The slice is only valid during the call. A line over 1 MiB is dropped. It is called
	// from another goroutine than the caller's (the last line, without a newline, from Run's own),
	// never two calls at once and never after Run returned. It must not panic, since a recover of
	// the caller does not catch that, and must not block, since Run waits for it.
	Line func(line []byte)
	// Merged puts stderr into Output.Stdout, in the order the child wrote both. Not with Line.
	Merged bool
	// Stderr, when set, gets stderr, and Output.Stderr stays empty. It must not block.
	Stderr io.Writer
	// NoStderr drops stderr. A process the child leaves behind that holds only its stderr is then not
	// waited for.
	NoStderr bool
	// Scope is what the end of the run kills. Only a child of proctree.Process hears a Ctrl-C of the
	// terminal.
	Scope proctree.Scope
	// Limit bounds the run, 0 is ctx alone.
	Limit time.Duration
	// PipeWait is how long the pipes are waited for after the child ended or was killed, when a
	// process it started still holds them; 0 is 2 s.
	PipeWait time.Duration
}

// Output is what a child printed and how it ended.
type Output struct {
	Stdout, Stderr []byte // the first bytes of each, up to the caps of the Call
	// Code is the exit code. It is -1 when there is none, which is never a clean run: with an
	// error, and with a nil error for a child that a signal killed.
	Code int
	// Status says a Code other than 0 in words: "exit status 3", "signal: killed".
	Status string
	// Something of the stream is missing: bytes past its cap, or for stdout a whole line too.
	StdoutTruncated, StderrTruncated bool
}

// Run runs c and waits for it. A non-zero exit is no error, and neither is a child that a signal
// killed: its Code is -1. A child that exited and left a process holding its pipes is its own exit,
// read as it is. A program that is not there is an error wrapping exec.ErrNotFound. The output is
// returned with an error too.
//
// When ctx or the Limit ends, the child is killed with what Scope says and the error is
// context.Canceled or context.DeadlineExceeded, also when the child had already exited and only its
// pipes were still awaited. Run may then return up to PipeWait after that. A child that a Ctrl-C ended
// before ctx was cancelled counts as cancelled.
func Run(ctx context.Context, c Call) (Output, error) {
	limited := ctx
	if c.Limit > 0 {
		var cancel context.CancelFunc
		limited, cancel = context.WithTimeout(ctx, c.Limit)
		defer cancel()
	}
	cmd := exec.CommandContext(limited, c.Name, c.Args...)
	cmd.Dir = c.Dir
	cmd.Env = childenv.WithPWD(c.Env, c.Dir)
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
	switch {
	case c.Merged:
		cmd.Stderr = cmd.Stdout
	case c.NoStderr:
		cmd.Stderr = nil
	case c.Stderr != nil:
		cmd.Stderr = c.Stderr
	}
	cmd.WaitDelay = cmp.Or(c.PipeWait, pipeWait)
	err := proctree.Run(limited, cmd, c.Scope)
	ended := limited.Err()
	if ended == nil && c.Scope == proctree.Process {
		proctree.AfterExit(ctx, err, true)
		ended = ctx.Err() // the caller's end only: the clock of the Limit no longer counts
	}
	if lines != nil && ended == nil {
		lines.end()
	}
	out := Output{
		Stdout:          stdout.Bytes(),
		Stderr:          stderr.Bytes(),
		StdoutTruncated: stdout.Cut() || (lines != nil && lines.dropped),
		StderrTruncated: stderr.Cut(),
	}
	var exit *exec.ExitError
	switch {
	case ended != nil:
		out.Code = -1
		return out, ended
	case errors.As(err, &exit):
		out.Code, out.Status = exit.ExitCode(), exit.String()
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
