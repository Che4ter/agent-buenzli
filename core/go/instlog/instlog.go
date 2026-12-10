// Package instlog is the instruction log: which instruction files and digests reach which
// (sub)agent. A port of 0.4.0 instlog.py (instructions-log.sh in shell before that).
//
// Append writes one JSON line per record to $BUENZLI_INSTRUCTIONS_LOG, default
// ${XDG_STATE_HOME:-~/.local/state}/agent-buenzli/instructions.log. Folders the log creates are
// mode 0700 and a file it creates is 0600 (on Windows the mode arguments carry no permissions; the
// per-user profile folder is the protection there). An existing folder keeps its mode. Above
// RotateBytes the log is rotated once to <log>.1 (two hooks at once may both rotate; the log is
// best-effort). Append never fails and never panics.
package instlog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/internal/replace"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/project"
)

// RotateBytes is the size above which the log is rotated (unit: bytes).
const RotateBytes = 5 * 1024 * 1024

// Version is the binary's version, set by package cli at start from its build-time cli.Version
// (this package cannot import cli). Every record carries it as "version".
var Version = "0.0.0-dev"

// LogPath is where the log is written.
func LogPath() string {
	if configured := os.Getenv("BUENZLI_INSTRUCTIONS_LOG"); configured != "" {
		return configured
	}
	state := os.Getenv("XDG_STATE_HOME")
	if state == "" {
		state = filepath.Join(project.HomeDir(), ".local", "state")
	}
	return filepath.Join(state, "agent-buenzli", "instructions.log")
}

// privateDirs creates the missing folders of folder, each mode 0700 (before the umask).
func privateDirs(folder string) error {
	var missing []string
	for {
		if st, err := os.Stat(folder); err == nil && st.IsDir() {
			break
		}
		missing = append(missing, folder)
		parent := filepath.Dir(folder)
		if parent == folder {
			break
		}
		folder = parent
	}
	for i := len(missing) - 1; i >= 0; i-- {
		if err := os.Mkdir(missing[i], 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
	}
	return nil
}

// Append writes record as one line. It never fails: a hook that cannot log still runs.
func Append(record map[string]any) {
	defer func() { _ = recover() }() // the log is best-effort and never breaks a hook
	if hooklog.Muted {
		return
	}
	path := LogPath()
	if privateDirs(filepath.Dir(path)) != nil {
		return
	}
	if st, err := os.Stat(path); err == nil {
		if st.Size() > RotateBytes {
			if replace.File(path, path+".1") != nil { // retries a transient Windows lock, like every state file
				return
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return
	}
	line0 := make(map[string]any, len(record)+1)
	for k, v := range record {
		line0[k] = v
	}
	line0["version"] = Version // the binary's, never the payload's own
	record = line0
	var line bytes.Buffer
	enc := json.NewEncoder(&line)
	enc.SetEscapeHTML(false) // ensure_ascii=False, no HTML escaping, as 0.4.0
	if enc.Encode(record) != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(line.Bytes()) // one write per line, so concurrent hooks do not interleave
	_ = f.Close()
}

// Handle is the core hook "instlog" (instructions_loaded): it logs the payload record the entry kept.
func Handle(_ context.Context, ev model.Event, env model.HookEnv) model.Decision {
	if env.Explain.Enabled() {
		env.Explain.Line(2, "decision: append one record to %s (not written by explain)", LogPath())
		return model.Decision{}
	}
	Append(ev.Record)
	return model.Decision{}
}
