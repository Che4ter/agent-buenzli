// Package hooklog writes the hook log: one JSON line per event to $BUENZLI_CREDO_LOG when it is
// set (the log the Elixir Credo hook and the adapters write; no new env var).
package hooklog

import (
	"bytes"
	"encoding/json"
	"os"
)

// Version is the binary's version, set by package cli at start from its build-time cli.Version
// (this package cannot import cli). Every record carries it as "version".
var Version = "0.0.0-dev"

// Muted switches every log of the process off (the hook log here and the instruction log of
// package instlog): `buenzli explain` sets it first, so a report writes no record.
var Muted bool

// Event appends record as one JSON line with a "hook" field (hook, unless the record names one) and the binary "version".
// It never fails: a hook that cannot log still runs.
func Event(record map[string]any, hook string) {
	defer func() { _ = recover() }() // a log line never breaks a hook
	path := os.Getenv("BUENZLI_CREDO_LOG")
	if Muted || path == "" {
		return
	}
	line := make(map[string]any, len(record)+1)
	line["hook"] = hook
	for k, v := range record {
		line[k] = v
	}
	line["version"] = Version // the binary's, never a record's own
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(line); err != nil {
		return
	}
	// 0600 like the instruction log: the records name the user's project paths (GO-15)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(buf.Bytes()) // one write per line, so concurrent hooks do not interleave
	_ = f.Close()
}
