// Package hooklog writes the hook log: one JSON line per event to $BUENZLI_CREDO_LOG when it is
// set (the log the Elixir Credo hook and the adapters write; no new env var).
//
// The Logger of a run travels in its context (NewContext, FromContext): `buenzli explain`
// constructs a muted one, so a report writes no record, while a hook run's context carries none
// and logs. There is no process-wide switch.
package hooklog

import (
	"bytes"
	"context"
	"encoding/json"
	"os"

	"github.com/Che4ter/agent-buenzli/core/go/internal/version"
)

// Logger writes the hook log of one run. The zero Logger writes; a Muted one writes nothing, and
// so does the instruction log of package instlog under it.
type Logger struct {
	Muted bool
}

type loggerKey struct{}

// NewContext is ctx carrying l: every log of the run under the returned context goes through l.
func NewContext(ctx context.Context, l Logger) context.Context {
	return context.WithValue(ctx, loggerKey{}, l)
}

// FromContext is the Logger ctx carries, the zero Logger (one that writes) when it carries none.
func FromContext(ctx context.Context) Logger {
	l, _ := ctx.Value(loggerKey{}).(Logger)
	return l
}

// Event is FromContext(ctx).Event(record, hook).
func Event(ctx context.Context, record map[string]any, hook string) {
	FromContext(ctx).Event(record, hook)
}

// Event appends record as one JSON line with a "hook" field (hook, unless the record names one) and the binary "version".
// It never fails: a hook that cannot log still runs.
func (l Logger) Event(record map[string]any, hook string) {
	defer func() { _ = recover() }() // a log line never breaks a hook
	path := os.Getenv("BUENZLI_CREDO_LOG")
	if l.Muted || path == "" {
		return
	}
	line := make(map[string]any, len(record)+1)
	line["hook"] = hook
	for k, v := range record {
		line[k] = v
	}
	line["version"] = version.String() // the binary's, never a record's own
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(line); err != nil {
		return
	}
	// 0600 like the instruction log: the records name the user's project paths
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(buf.Bytes()) // one write per line, so concurrent hooks do not interleave
	_ = f.Close()               // best-effort log file; a failed close loses nothing the hook needs
}
