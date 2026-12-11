// Package shell finds the files a shell call changed: a snapshot before the call (pre_shell), compared
// after it (post_shell). Stack-neutral: the suffixes come from the hook entry. The Codex adapter's
// `dirty_elixir` and `shell_edits` made one implementation for every stack and harness.
//
// A snapshot holds (ino, size, mtime_ns, ctime_ns) of every dirty or untracked file with one of the
// suffixes (`git status`, symlinks and paths outside the root skipped). On Windows ino and ctime_ns are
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
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/internal/replace"
	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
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

// StateName is the file name of the snapshot of one (root, session, call): the SHA-256 of the JSON array
// [root, session_id, tool_use_id] as pycompat.JSONString writes each element (ASCII escapes, surrogates), joined with ", ".
// The bytes are kept byte-identical with 0.4.0 so the snapshot carries over, and tests pin them: do not
// replace this with json.Marshal.
func StateName(root, sessionID, toolUseID string) string {
	text := "[" + pycompat.JSONString(pycompat.Path(root)) + ", " + pycompat.JSONString(sessionID) + ", " + pycompat.JSONString(toolUseID) + "]"
	sum := sha256.Sum256([]byte(text))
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

// under reports whether path is root or below it.
func under(path, root string) bool {
	root = strings.TrimRight(root, string(filepath.Separator))
	return path == root || strings.HasPrefix(path, root+string(filepath.Separator))
}

// dirty returns the fingerprints of the dirty and untracked files with one of suffixes, by
// root-relative name, git status bounded by timeout. It returns a skip when git fails, times out or
// ctx is cancelled.
func dirty(ctx context.Context, root string, suffixes []string, timeout time.Duration) (map[string][4]string, error) {
	if len(suffixes) == 0 {
		return nil, skip("shell check without suffixes")
	}
	args := []string{"status", "--porcelain=v1", "-z", "--untracked-files=all", "--no-renames", "--"}
	for _, s := range suffixes {
		args = append(args, "*"+s)
	}
	// glob pathspecs on purpose: "*.ex" names every file with that suffix
	out, _, code, err := project.RunGit(ctx, root, args, timeout, false)
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return nil, skip("git status timed out")
	}
	if err != nil || code != 0 {
		return nil, skip("git status failed")
	}
	files := map[string][4]string{}
	for _, entry := range strings.Split(string(out), "\x00") {
		if len(entry) < 4 { // "XY name": a name needs at least one byte
			continue
		}
		name := entry[3:]
		path := filepath.Join(root, name)
		linfo, err := os.Lstat(path)
		if err != nil || linfo.Mode()&fs.ModeSymlink != 0 || !under(project.Lenient(path), root) {
			continue
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		files[name] = fingerprint(info)
	}
	return files, nil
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

func prune(folder string) error {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return err
	}
	cutoff := time.Now().Add(-StaleAfter) // TIME-01: file mtimes are wall-clock, so is their age
	for _, e := range entries {
		if info, err := os.Stat(filepath.Join(folder, e.Name())); err == nil && info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(folder, e.Name())) // a snapshot that stays is pruned next time
		}
	}
	return nil
}

func write(target string, files map[string][4]string) (err error) {
	folder := filepath.Dir(target)
	if err := os.MkdirAll(filepath.Dir(folder), 0o777); err != nil {
		return err
	}
	if err := os.Mkdir(folder, 0o700); err != nil {
		if info, statErr := os.Stat(folder); statErr != nil || !info.IsDir() {
			return err
		}
	}
	if err := prune(folder); err != nil {
		return err
	}
	doc := make(map[string][]json.Number, len(files))
	for name, fp := range files {
		doc[name] = []json.Number{json.Number(fp[0]), json.Number(fp[1]), json.Number(fp[2]), json.Number(fp[3])}
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(folder, ".tmp-*.part") // mode 0600
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(temp.Name()) // cleanup of a temp file after a failure; the original error is what is returned
		}
	}()
	if _, err = temp.Write(data); err != nil {
		_ = temp.Close() // the write error is what is returned; a close error adds nothing
		return err
	}
	if err = temp.Close(); err != nil {
		return err
	}
	return replace.File(temp.Name(), target)
}

// Snapshot is the pre_shell step: record the dirty files with suffixes for this (root, session, call).
func Snapshot(ctx context.Context, ev model.Event, env model.HookEnv, suffixes []string) {
	target, err := snapshotPath(ev, env)
	var files map[string][4]string
	if err == nil {
		files, err = dirty(ctx, ev.Root, suffixes, GitTimeout)
	}
	var s skip
	if err == nil {
		if err = write(target, files); err != nil {
			logRecord(ctx, map[string]any{"outcome": "error", "reason": "shell snapshot not written", "error": string(errkind.Of(err)), "cwd": ev.Root})
			return
		}
		return
	}
	if errors.As(err, &s) {
		logRecord(ctx, map[string]any{"outcome": "skipped", "reason": string(s), "cwd": firstNonEmpty(ev.Root, ev.Cwd)})
	}
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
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

// Changed is the post_shell step: the files with suffixes that appeared or changed since this call's
// snapshot, sorted by the bytes of their names. nil when the check was skipped (logged); an empty slice
// when nothing changed.
func Changed(ctx context.Context, ev model.Event, env model.HookEnv, suffixes []string) []string {
	return changed(ctx, ev, env, suffixes, GitTimeout)
}

// changed is Changed with git status bounded by timeout (GitTimeout in the binary).
func changed(ctx context.Context, ev model.Event, env model.HookEnv, suffixes []string, timeout time.Duration) []string {
	var previous map[string]any
	var current map[string][4]string
	target, err := snapshotPath(ev, env)
	if err == nil {
		previous, err = take(target)
	}
	if err == nil {
		current, err = dirty(ctx, ev.Root, suffixes, timeout)
	}
	var s skip
	if errors.As(err, &s) {
		logRecord(ctx, map[string]any{"outcome": "skipped", "reason": string(s), "cwd": firstNonEmpty(ev.Root, ev.Cwd)})
		return nil
	}
	names := make([]string, 0, len(current))
	for name, fp := range current {
		if !sameFingerprint(previous[normName(name)], fp) {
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
