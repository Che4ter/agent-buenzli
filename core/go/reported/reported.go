// Package reported is the per-agent "already reported" set of the hooks that name findings
// (the Go vet hook, the Credo hook): a finding an agent was told once is not told again to the
// same agent of the session. The main agent and each subagent (Claude's agent_id on tool events)
// have their own set, since none sees the hook messages of another. The state is one file per
// session and agent in the plugin data folder, cleared when the agent loses its earlier messages
// (session start with source clear or compact). A hook without a data folder or a session id has
// no set and reports every finding.
package reported

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/internal/replace"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/projlock"
)

const (
	folder = "reported"
	// maxAge is the age past which a state file of another session is removed on write.
	maxAge = 7 * 24 * time.Hour
	// stateWait is how long Record waits for another hook of the session that updates the state file.
	stateWait = 2 * time.Second
)

// Key identifies one finding: where it is and what it says.
type Key struct {
	File    string
	Line    int
	Message string
}

// Set is the reported findings of one agent of a session. The zero value and a nil *Set report everything and
// store nothing.
type Set struct {
	dir  string // the reported folder; "" = no set
	path string
}

// Open is the Set of the agent agentID of sessionID under dataDir; an empty agentID is the main
// agent. With an empty dataDir or sessionID it returns a Set that reports every finding and stores
// nothing.
func Open(dataDir, sessionID, agentID string) *Set {
	if dataDir == "" || sessionID == "" {
		return &Set{}
	}
	dir := filepath.Join(dataDir, folder)
	return &Set{dir: dir, path: filepath.Join(dir, fileName(sessionID, agentID))}
}

// fileName is the state file of an agent of a session; the main agent's name is the session's
// alone (the name before sets were kept per agent).
func fileName(sessionID, agentID string) string {
	id := sessionID
	if agentID != "" {
		id += "\x00" + agentID
	}
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:])[:16] + ".json"
}

// Unseen returns the keys not reported before to this agent of the session, in their order and each once (a
// key given twice is returned once, with or without a set). It records nothing: the hook records
// with Record the keys it actually shows, once its message is final, so a finding it cuts or a
// message it drops is told again later. A state file that cannot be read counts as empty; every
// Unseen marks the session's own file as used.
func (s *Set) Unseen(ctx context.Context, keys []Key) []Key {
	if s == nil || s.path == "" {
		return unique(keys)
	}
	seen := s.load(ctx)
	var fresh []Key
	for _, k := range unique(keys) {
		if _, ok := seen[k]; !ok {
			fresh = append(fresh, k)
		}
	}
	now := time.Now()                // TIME-01: a file's age is real-world time
	_ = os.Chtimes(s.path, now, now) // best effort: a session with no file yet has nothing to keep
	return fresh
}

// Record adds keys, the findings the agent was told, to its set and saves it. A state
// file that cannot be written is logged, not an error. State files of other sessions older than
// seven days are removed on write. Hooks of one session may call Record at the same time: each
// waits up to two seconds for the other's update (after that it goes on unguarded, logged), so no
// entry is lost.
func (s *Set) Record(ctx context.Context, keys []Key) {
	if s == nil || s.path == "" || len(keys) == 0 {
		return
	}
	defer s.lock(ctx)()
	seen := s.load(ctx)
	added := false
	for _, k := range keys {
		if _, ok := seen[k]; !ok {
			seen[k] = struct{}{}
			added = true
		}
	}
	if !added {
		return
	}
	if err := s.save(seen); err != nil {
		hooklog.Event(ctx, map[string]any{"outcome": "state_not_written", "error": string(errkind.Of(err))}, "reported")
	}
	s.prune()
}

// lock takes the session's state lock (a file next to the state file) and returns its release; a
// lock that cannot be taken is logged and Record goes on without it.
func (s *Set) lock(ctx context.Context) (release func()) {
	none := func() {}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return none // save reports the folder
	}
	lctx, cancel := context.WithTimeout(ctx, stateWait)
	defer cancel()
	release, got, err := projlock.Acquire(lctx, s.path+".lock")
	switch {
	case err != nil:
		hooklog.Event(ctx, map[string]any{"outcome": "state_unlocked", "error": string(errkind.Of(err))}, "reported")
		return none
	case !got:
		hooklog.Event(ctx, map[string]any{"outcome": "state_unlocked", "reason": "lock busy"}, "reported")
		return none
	}
	now := time.Now()                        // TIME-01: a file's age is real-world time
	_ = os.Chtimes(s.path+".lock", now, now) // best effort: a held lock is never older than maxAge, so prune keeps it
	return release
}

// unique is keys without repeats, in their order.
func unique(keys []Key) []Key {
	var out []Key
	for _, k := range keys {
		if !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out
}

// maxState bounds the state file read; a larger file is treated as unreadable.
const maxState = 1 << 20

func (s *Set) load(ctx context.Context) map[Key]struct{} {
	seen := map[Key]struct{}{}
	data, err := fileio.Read(s.path, maxState)
	if errors.Is(err, fs.ErrNotExist) {
		return seen
	}
	var list []Key
	if err == nil {
		err = json.Unmarshal(data, &list)
	}
	if err != nil {
		hooklog.Event(ctx, map[string]any{"outcome": "state_unreadable", "error": string(errkind.Of(err))}, "reported")
		return seen
	}
	for _, k := range list {
		seen[k] = struct{}{}
	}
	return seen
}

func (s *Set) save(seen map[Key]struct{}) (err error) {
	list := make([]Key, 0, len(seen))
	for k := range seen {
		list = append(list, k)
	}
	slices.SortFunc(list, func(a, b Key) int {
		if a.File != b.File {
			return strings.Compare(a.File, b.File)
		}
		if a.Line != b.Line {
			return a.Line - b.Line
		}
		return strings.Compare(a.Message, b.Message)
	})
	doc, err := json.Marshal(list)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir, ".tmp-*.part")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name()) // cleanup after a failure; the original error is what is returned
		}
	}()
	if _, err = tmp.Write(doc); err != nil {
		_ = tmp.Close() // the write error is what is returned
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	return replace.File(tmp.Name(), s.path)
}

// prune removes the files of the folder that are older than maxAge: state files and leftover
// temporary files, and a lock file only when its state file is gone (Record refreshes the lock it
// holds, so an old lock file is held by no one). Best effort.
func (s *Set) prune() {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil || time.Since(info.ModTime()) <= maxAge { // TIME-01: file age is real-world time
			continue
		}
		name := filepath.Join(s.dir, e.Name())
		if state, isLock := strings.CutSuffix(name, ".lock"); isLock && fileio.IsFile(state) {
			continue
		}
		_ = os.Remove(name) // best effort; a file that stays is pruned next time
	}
}

// Reset forgets what the agent agentID of the session (empty: the main agent) was told. An agent
// with no state is not an error.
func Reset(dataDir, sessionID, agentID string) error {
	if dataDir == "" || sessionID == "" {
		return nil
	}
	err := os.Remove(filepath.Join(dataDir, folder, fileName(sessionID, agentID)))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// HandleReset is the hook core.reported_reset: on session start after clear or compact the agent
// no longer has the earlier messages, so the session's findings are reported again.
func HandleReset(ctx context.Context, ev model.Event, env model.HookEnv) (model.Decision, error) {
	if ev.Source != "clear" && ev.Source != "compact" {
		return model.Decision{}, nil
	}
	if err := Reset(env.DataDir, ev.SessionID, ev.AgentID); err != nil {
		hooklog.Event(ctx, map[string]any{"outcome": "reset_failed", "error": string(errkind.Of(err))}, "reported")
	}
	return model.Decision{}, nil
}
