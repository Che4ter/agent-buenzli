// Package shell finds the files a shell call changed: a snapshot before the call (pre_shell), compared
// after it (post_shell). Stack-neutral: the suffixes come from the hook entry. The Codex adapter's
// `dirty_elixir` and `shell_edits` made one implementation for every stack and harness.
//
// A snapshot holds (ino, size, mtime_ns, ctime_ns) of every dirty or untracked file with one of the
// suffixes (`git status`, symlinks and paths outside the root skipped), and the HEAD commit. On Windows ino and ctime_ns are
// 0 (the standard library has no inode there), so only a size or mtime change shows. It lives in
// <data_dir>/shell-snapshots/<sha256([root, session_id, tool_use_id])> (folder 0700, file 0600, written
// by an atomic replace; on Windows the modes carry no permissions and the private promise is the user's
// profile folder, as in instlog), so two calls of one session never read each other's snapshot. Changed consumes
// it: the files that appeared or whose fingerprint changed. Snapshots older than 24 h (a call without
// its post event) are pruned when a new one is written. Every skip is logged to BUENZLI_CREDO_LOG;
// nothing panics and nothing is written outside the data dir.
//
// A name that is not valid UTF-8 is stored and matched in its U+FFFD-replaced form (encoding/json
// writes it so); the files are still reported under their real bytes, sorted by them.
package shell

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/internal/replace"
	"github.com/Che4ter/agent-buenzli/core/go/model"
)

const (
	// State is the folder of the snapshots inside the plugin data folder.
	State = "shell-snapshots"
	// GitTimeout bounds the one `git status` call (unit: time.Duration).
	GitTimeout = 4 * time.Second
	// StaleAfter is the age after which a snapshot without its post event is pruned (unit: time.Duration).
	StaleAfter = 86400 * time.Second
)

// skip is a shell check that cannot run; the message is the logged reason.
type skip string

func (s skip) Error() string { return string(s) }

func logRecord(ctx context.Context, record map[string]any) { hooklog.Event(ctx, record, "shell") }

// StateName is the file name of the snapshot of one (root, session, call): a hash of the three.
func StateName(root, sessionID, toolUseID string) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%q", []string{filepath.ToSlash(filepath.Clean(root)), sessionID, toolUseID}))
	return hex.EncodeToString(sum[:])
}

func snapshotPath(ev model.Event, env model.HookEnv) (string, error) {
	var missing []string
	for _, p := range []struct{ name, value string }{{"Git worktree", ev.Root}, {"data_dir", env.DataDir},
		{"session_id", ev.SessionID}, {"tool_use_id", ev.ToolUseID}} {
		if p.value == "" {
			missing = append(missing, p.name)
		}
	}
	if len(missing) > 0 {
		return "", skip("shell check without " + strings.Join(missing, ", "))
	}
	return filepath.Join(env.DataDir, State, StateName(ev.Root, ev.SessionID, ev.ToolUseID)), nil
}

// state is what `git status` says of a worktree.
type state struct {
	head  string               // the commit, "(initial)" before the first one
	files map[string][4]string // the fingerprints of the dirty and untracked files, by root-relative name
}

// dirty returns the state of the worktree root for the files with one of suffixes, git status bounded
// by timeout. It returns a skip when git fails, times out or ctx is cancelled.
func dirty(ctx context.Context, root string, suffixes []string, timeout time.Duration) (state, error) {
	if len(suffixes) == 0 {
		return state{}, skip("shell check without suffixes")
	}
	args := []string{"status", "--porcelain=v2", "--branch", "--no-ahead-behind", "-z", "--untracked-files=all", "--no-renames", "--"}
	for _, s := range suffixes {
		args = append(args, "*"+s)
	}
	// glob pathspecs on purpose: "*.ex" names every file with that suffix
	out, _, code, err := gitrun.Run(ctx, root, args, timeout, false)
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return state{}, skip("git status timed out")
	}
	if err != nil || code != 0 {
		return state{}, skip("git status failed")
	}
	now := state{files: map[string][4]string{}}
	for _, entry := range strings.Split(string(out), "\x00") {
		if commit, ok := strings.CutPrefix(entry, "# branch.oid "); ok {
			now.head = commit
			continue
		}
		name := statusName(entry)
		if name == "" {
			continue
		}
		path := filepath.Join(root, name)
		linfo, err := os.Lstat(path)
		if err != nil || linfo.Mode()&fs.ModeSymlink != 0 || !fileio.Within(root, fileio.Lenient(path)) {
			continue
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		now.files[name] = fingerprint(info)
	}
	return now, nil
}

// statusName is the path in an entry of `git status --porcelain=v2 -z --no-renames`, "" for a header. It
// stands after one field of an untracked file, eight of a changed and ten of an unmerged one
// (https://git-scm.com/docs/git-status, Porcelain Format Version 2).
func statusName(entry string) string {
	fields := map[string]int{"?": 1, "1": 8, "u": 10}
	kind, _, _ := strings.Cut(entry, " ")
	n, ok := fields[kind]
	if !ok {
		return ""
	}
	parts := strings.SplitN(entry, " ", n+1)
	if len(parts) <= n {
		return ""
	}
	return parts[n]
}

// normName is a name as encoding/json stores it (invalid UTF-8 replaced).
func normName(name string) string {
	if utf8.ValidString(name) {
		return name
	}
	raw, _ := json.Marshal(name) // cannot fail for a string
	var out string
	_ = json.Unmarshal(raw, &out) // a string literal always decodes
	return out
}

// takenAt is the name under which a snapshot holds the time it was taken, in ns, and the HEAD commit; no
// file has it.
const takenAt = ""

// clockStep is how far the time of a file may lie behind the clock (unit: time.Duration; the file
// systems of Linux take the time of the last timer tick, at most 10 ms old).
const clockStep = 10 * time.Millisecond

// write writes the snapshot of the worktree, taken at the time at.
func write(target string, now state, at time.Time) error {
	folder := filepath.Dir(target)
	// the first snapshot has no folder to prune
	if err := replace.Prune(folder, StaleAfter, nil); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	doc := make(map[string]any, len(now.files)+1)
	for name, fp := range now.files {
		doc[name] = []json.Number{json.Number(fp[0]), json.Number(fp[1]), json.Number(fp[2]), json.Number(fp[3])}
	}
	doc[takenAt] = []any{at.UnixNano(), now.head}
	data, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	return replace.Write(folder, filepath.Base(target), data, 0o777)
}

// Snapshot is the pre_shell step: record the dirty files with suffixes for this (root, session, call).
func Snapshot(ctx context.Context, ev model.Event, env model.HookEnv, suffixes []string) {
	target, err := snapshotPath(ev, env)
	var now state
	at := time.Now() // TIME-01: compared with the times of files
	if err == nil {
		now, err = dirty(ctx, ev.Root, suffixes, GitTimeout)
	}
	var s skip
	if err == nil {
		if err = write(target, now, at); err != nil {
			logRecord(ctx, map[string]any{"outcome": "error", "reason": "shell snapshot not written", "error": string(errkind.Of(err)), "cwd": ev.Root})
			return
		}
		return
	}
	if errors.As(err, &s) {
		logRecord(ctx, map[string]any{"outcome": "skipped", "reason": string(s), "cwd": cmp.Or(ev.Root, ev.Cwd)})
	}
}

// maxSnapshotBytes caps a snapshot file take reads (rule INPUT-03); a larger one is unusable, like a
// broken one.
const maxSnapshotBytes = 16 * 1024 * 1024

// take returns the snapshot's content; the file is removed (consumed once).
func take(target string) (map[string]any, error) {
	data, err := fileio.Read(target, maxSnapshotBytes)
	if fileio.IsNotExist(err, target) {
		return nil, skip("no shell snapshot for this tool call")
	}
	removeErr := error(nil)
	if err == nil {
		removeErr = os.Remove(target)
	} else {
		_ = os.Remove(target) // cleanup on a path where the primary error is already set
	}
	if err != nil || removeErr != nil || !utf8.Valid(data) {
		return nil, skip("unreadable shell snapshot")
	}
	var previous map[string]any
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.UseNumber()
	if err := dec.Decode(&previous); err != nil || previous == nil {
		return nil, skip("unreadable shell snapshot")
	}
	// anything after the object makes the snapshot unreadable: a second value, or a stray
	// closing bracket that dec.More would let through.
	var extra json.RawMessage
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, skip("unreadable shell snapshot")
	}
	return previous, nil
}

// sameFingerprint reports whether a decoded snapshot entry is a list of exactly the four numbers of fp.
// Anything else (missing, another length, another element type, a float) is a difference.
func sameFingerprint(prev any, fp [4]string) bool {
	list, ok := prev.([]any)
	if !ok || len(list) != len(fp) {
		return false
	}
	for i, v := range list {
		n, ok := v.(json.Number)
		if !ok || string(n) != fp[i] {
			return false
		}
	}
	return true
}

// movedHead is the time of a snapshot, in ns, when HEAD is another commit now; ok is false when it is the
// same one or the snapshot does not say.
func movedHead(at any, head string) (taken int64, ok bool) {
	list, _ := at.([]any)
	if len(list) != 2 || list[1] == head {
		return 0, false
	}
	n, ok := list[0].(json.Number)
	if !ok {
		return 0, false
	}
	taken, err := n.Int64()
	return taken, err == nil
}

// olderThan reports whether a file with the fingerprint fp was last touched before the time taken. Where
// HEAD moved since (`git reset --soft`), Git calls such a file changed though it still has its text. False
// where the system gives no time of the last change of a file.
func olderThan(fp [4]string, taken int64) bool {
	touched, err := strconv.ParseInt(fp[3], 10, 64)
	return err == nil && touched != 0 && touched < taken-int64(clockStep)
}

// Changed is the post_shell step: the files with suffixes that appeared or changed since this call's
// snapshot, sorted by the bytes of their names, without those that Git only lists because HEAD moved. nil
// when the check was skipped (logged); an empty slice when nothing changed.
func Changed(ctx context.Context, ev model.Event, env model.HookEnv, suffixes []string) []string {
	return changed(ctx, ev, env, suffixes, GitTimeout)
}

// changed is Changed with git status bounded by timeout (GitTimeout in the binary).
func changed(ctx context.Context, ev model.Event, env model.HookEnv, suffixes []string, timeout time.Duration) []string {
	var previous map[string]any
	var current state
	target, err := snapshotPath(ev, env)
	if err == nil {
		previous, err = take(target)
	}
	if err == nil {
		current, err = dirty(ctx, ev.Root, suffixes, timeout)
	}
	var s skip
	if errors.As(err, &s) {
		logRecord(ctx, map[string]any{"outcome": "skipped", "reason": string(s), "cwd": cmp.Or(ev.Root, ev.Cwd)})
		return nil
	}
	taken, moved := movedHead(previous[takenAt], current.head)
	names := make([]string, 0, len(current.files))
	for name, fp := range current.files {
		before, listed := previous[normName(name)]
		if !sameFingerprint(before, fp) && (listed || !moved || !olderThan(fp, taken)) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	out := make([]string, len(names))
	for i, name := range names {
		out[i] = filepath.Join(ev.Root, name)
	}
	return out
}
