// Package sentstate keeps what a session was already sent, once per root and kind: the state
// lives in <data_dir>/<kind>/<sha256>.json (folder 0700, file 0600, written by an atomic replace,
// so two hooks of one session at once may both send a text but never corrupt the state; on Windows
// the modes carry no permissions and the private promise is the user's profile folder, as in
// instlog). A state ends when the agent loses its earlier messages (Reset), and seven days after
// its last write. Without a data dir or a session id nothing is kept.
package sentstate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/internal/replace"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
)

// Kind is one sort of sent state: the name of its folder under the data dir.
type Kind string

// The kinds; the folder names are those of the state files already on users' machines.
const (
	PathRules    Kind = "path-rules"
	SpecPhase    Kind = "spec-phase"
	FlowReminder Kind = "flow-reminder"
)

// kinds is every Kind: Reset clears them all. A new constant above belongs here too.
var kinds = [...]Kind{PathRules, SpecPhase, FlowReminder}

// maxAge is the age past which the state file of another session is removed.
const maxAge = 7 * 24 * time.Hour

// maxStateBytes is the largest state file that is read (a count of bytes).
const maxStateBytes = 1024 * 1024

// StateName is the state file name of a (root, session): the SHA-256 of the JSON array
// [root, session_id] as pycompat.JSONString writes each element (ASCII escapes, surrogates), joined with ", ".
// The bytes are kept byte-identical with 0.4.0 so the sent-rule state carries over, and tests pin them: do not
// replace this with json.Marshal.
func StateName(root, sessionID string) string {
	text := "[" + pycompat.JSONString(pycompat.Path(root)) + ", " + pycompat.JSONString(sessionID) + "]"
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:]) + ".json"
}

// State is the texts already sent in one (root, session): name -> sha256 of the text.
type State struct {
	path, root, sessionID, hook string // path "" = no state kept; hook names the log line of a failed write
}

// Open is the state file <dataDir>/<kind>/<StateName(root, sessionID)>; without a data dir or a
// session id no state is kept (Sent is empty, Add is a no-op). A failed write is logged under hook.
func Open(dataDir string, kind Kind, hook, root, sessionID string) *State {
	s := &State{root: root, sessionID: sessionID, hook: hook}
	if dataDir != "" && sessionID != "" {
		s.path = filepath.Join(dataDir, string(kind), StateName(root, sessionID))
	}
	return s
}

// Sent is the name -> sha256 map of what was sent.
func (s *State) Sent() map[string]string {
	out := map[string]string{}
	if s.path == "" {
		return out
	}
	data, err := fileio.Read(s.path, maxStateBytes) // a sent mark is far smaller; over the cap it is unusable
	if err != nil {
		return out
	}
	var doc map[string]any
	if json.Unmarshal(data, &doc) != nil {
		return out
	}
	sent, _ := doc["sent"].(map[string]any)
	for k, v := range sent {
		if str, ok := v.(string); ok {
			out[k] = str
		}
	}
	return out
}

// Add records what was sent now (never fails: a write error is logged) and removes the files of
// the kind that were last written more than seven days ago.
func (s *State) Add(ctx context.Context, added map[string]string) {
	if s.path == "" || len(added) == 0 {
		return
	}
	if err := s.write(added); err != nil {
		hooklog.Event(ctx, map[string]any{"outcome": "state_not_written", "error": string(errkind.Of(err))}, s.hook)
	}
	// an unreadable folder is pruned next time; a folder that cannot be written is logged above
	_ = replace.Prune(filepath.Dir(s.path), maxAge, nil)
}

func (s *State) write(added map[string]string) error {
	merged := s.Sent()
	for k, v := range added {
		merged[k] = v
	}
	doc, err := json.Marshal(map[string]any{"root": pycompat.Path(s.root), "session_id": s.sessionID, "sent": merged})
	if err != nil {
		return err
	}
	// the parents get default modes: only the folder itself is private
	return replace.Write(filepath.Dir(s.path), filepath.Base(s.path), doc, 0o777)
}

// Reset forgets what the session was sent, for every kind and every root, so its texts go out
// again. No data dir, session id or state is not an error. A kind that cannot be cleared does not
// stop the others; the errors come back joined.
func Reset(dataDir, sessionID string) error {
	if dataDir == "" || sessionID == "" {
		return nil
	}
	var errs []error
	for _, kind := range kinds {
		errs = append(errs, resetKind(filepath.Join(dataDir, string(kind)), sessionID))
	}
	return errors.Join(errs...)
}

// resetKind removes the state files of the session in dir. The file name is a hash of root and
// session, so the session is read from the content; pruning first bounds how many are read.
func resetKind(dir, sessionID string) error {
	if err := replace.Prune(dir, maxAge, nil); err != nil {
		// Windows gives ErrNotExist for a file in the folder's place too
		if _, statErr := os.Lstat(dir); errors.Is(statErr, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		path := filepath.Join(dir, e.Name())
		if !isStateName(e.Name()) || storedSession(path) != sessionID {
			continue
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) { // another hook may remove it first
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// isStateName reports whether name has the form StateName gives.
func isStateName(name string) bool {
	sum, ok := strings.CutSuffix(name, ".json")
	raw, err := hex.DecodeString(sum)
	return ok && err == nil && len(raw) == sha256.Size
}

// storedSession is the session id in the state file at path, "" for a file that is not a readable
// state file: Sent cannot read that one either, so it keeps no text from going out again.
func storedSession(path string) string {
	data, err := fileio.Read(path, maxStateBytes)
	if err != nil {
		return ""
	}
	var doc struct {
		SessionID string `json:"session_id"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return ""
	}
	return doc.SessionID
}
