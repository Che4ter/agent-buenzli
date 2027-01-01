package setup

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/internal/replace"
	"github.com/Che4ter/agent-buenzli/core/go/project"
)

// The decline store: the user's no to a setup item, written by `buenzli setup decline`
// and read by the hook. One file in the plugin data folder:
//
//	{"version": 1, "declined": [{"item": "<id>"}, {"item": "<id>", "root": "<absolute root>"},
//	  {"item": "<id>", "root": "<absolute root>", "for": "v<major>.<minor>"}]}
//
// A project item is declined for one root, in every worktree of its repository: the root is kept as the
// main worktree has it (project.InMainWorktree). A machine item (or a decline without a root) is
// declined for the whole machine. With "for" the no counts only while the plugin has that minor version, without it
// for good. Roots are compared after filepath.Clean, filepath.EvalSymlinks when the path
// resolves and, on Windows, case folding. The file is rewritten whole through a temp file in the
// same folder and a rename (WRITE-01); a repeated decline of the same (id, root, for) is a no-op, the
// writer rejecting it against its own file (WRITE-02 natural key, WRITE-06). Two parallel
// declines may lose one record (the last rename wins): accepted.

// The fallback store: without a plugin data folder (hand registration, or a harness that gives
// none) the same pairs are kept in the project, in FallbackFile under the project root, one JSON
// object per line, {"id": "<id>", "root": "<absolute root>", "for": "v<major>.<minor>", "at": "<UTC time>"} ("root"
// absent for a machine item, "for" as above). The key is the data store's: (id, normalised root,
// for), so both stores agree
// for one project; "at" is only for the reader. The hook reads the data folder first, then this
// file, and honours either. The file is written only when the data folder is "". It belongs in
// .gitignore: it holds absolute local paths, and a committed machine record would silence that
// item for every clone. A machine item
// declined here is declined for this project only, the only place this file is read. In a linked
// worktree the file of the main one is read too, and a no is written to the worktree's own, since an
// agent may not be allowed to write outside its folder.

// FallbackFile is the fallback decline file's path under the project root, slash-separated.
const FallbackFile = ".claude/buenzli-setup-declines"

type fallbackRecord struct {
	ID   string `json:"id"`
	Root string `json:"root,omitempty"`
	For  string `json:"for,omitempty"`
	At   string `json:"at,omitempty"`
}

// StoreFile is the decline file's name inside the data folder.
const StoreFile = "setup-declines.json"

// MaxStoreBytes is the largest decline file read (unit: bytes; rule INPUT-03).
const MaxStoreBytes = 65536

const storeVersion = 1

type record struct {
	Item string `json:"item"`
	Root string `json:"root,omitempty"`
	For  string `json:"for,omitempty"`
}

type document struct {
	Version  int      `json:"version"`
	Declined []record `json:"declined"`
}

// Declines is the declines read from the store; roots are normalised.
type Declines struct {
	list []record
	// minor is the plugin's minor version ("v0.8"): a record for another one does not count.
	minor string
}

// normRoot is root cleaned, as the main worktree of its repository has it, with links resolved when it
// resolves and case folded on Windows.
func normRoot(root string) string { return normRootFor(runtime.GOOS, root) }

// normRootFor is normRoot for the operating system goos (a runtime.GOOS value).
func normRootFor(goos, root string) string {
	if root == "" {
		return ""
	}
	root = resolved(project.InMainWorktree(resolved(filepath.Clean(root))))
	if goos == "windows" {
		root = strings.ToLower(root)
	}
	return root
}

// resolved is path with its links resolved, or path when it does not resolve.
func resolved(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}

// Has reports whether item is declined for root. A decline written without a root covers every
// root, one for a minor version counts for that one only; machine items are asked with root "".
func (d Declines) Has(id, root string) bool {
	root = normRoot(root)
	for _, r := range d.list {
		if r.Item != id || r.For != "" && r.For != d.minor {
			continue
		}
		if r.Root == "" || r.Root == root {
			return true
		}
	}
	return false
}

// Len is the number of declines, those for another minor version included.
func (d Declines) Len() int { return len(d.list) }

func logStore(log hooklog.Logger, file, reason string, err error) {
	rec := map[string]any{"event": "setup_check", "outcome": "skipped", "reason": reason, "file": file}
	if err != nil {
		rec["error"] = string(errkind.Of(err))
	}
	log.Event(rec, "setup_check")
}

// errFutureVersion is a decline file written by a newer binary.
var errFutureVersion = errkind.New(errkind.Refused, "decline file has a newer version")

// errTooLarge is a decline file over MaxStoreBytes.
var errTooLarge = errkind.New(errkind.TooLarge, "decline file is over the size cap")

// UnreadableError is a decline file that cannot be read, so it is not written either;
// `buenzli setup reset` without an item removes it.
type UnreadableError struct {
	File   string // StoreFile or FallbackFile
	Folder string // the data folder or the project folder it is of
	Err    error
}

func (e *UnreadableError) Error() string {
	return fmt.Sprintf("%s is not readable (%v)", e.File, e.Err)
}

// Unwrap is why the file cannot be read.
func (e *UnreadableError) Unwrap() error { return e.Err }

// read parses the store. A missing file is empty and no error.
func read(dataDir string) (Declines, error) {
	path := filepath.Join(dataDir, StoreFile)
	data, err := fileio.Read(path, MaxStoreBytes)
	var big *fileio.TooLargeError
	switch {
	case fileio.IsNotExist(err, path):
		return Declines{}, nil
	case errors.As(err, &big):
		return Declines{}, errTooLarge
	case err != nil:
		return Declines{}, err
	}
	var doc document
	if err := json.Unmarshal(data, &doc); err != nil {
		return Declines{}, err
	}
	if doc.Version != storeVersion {
		return Declines{}, errFutureVersion
	}
	out := Declines{}
	for _, r := range doc.Declined {
		if r.Item == "" {
			continue
		}
		out.list = append(out.list, record{Item: r.Item, Root: normRoot(r.Root), For: r.For})
	}
	return out, nil
}

// loadDeclines reads the store of dataDir. It never fails: a missing file is empty, and a file
// that cannot be read (corrupt, over the cap, a newer version) reads as no declines, one line
// logged through log (rule INPUT-01: the items show again, nothing crashes). dataDir "" is empty.
func loadDeclines(log hooklog.Logger, dataDir string) Declines {
	if dataDir == "" {
		return Declines{}
	}
	d, err := read(dataDir)
	if err != nil {
		logStore(log, StoreFile, "decline file not readable", err)
		return Declines{}
	}
	return d
}

// Decline records that item is declined for root ("" = the whole machine) while the plugin has the
// minor version minor ("v0.8"; "" = for good). added is false when the same decline is already there (nothing is written). A decline file that cannot be read is an error, not
// overwritten: `buenzli setup reset` clears it.
func Decline(dataDir, id, root, minor string) (added bool, err error) {
	if dataDir == "" {
		return false, errors.New("no data folder")
	}
	current, err := read(dataDir)
	if err != nil {
		return false, &UnreadableError{StoreFile, dataDir, err}
	}
	root = normRoot(root)
	for _, r := range current.list {
		if r.Item == id && r.Root == root && r.For == minor {
			return false, nil
		}
	}
	doc := document{Version: storeVersion, Declined: append(current.list, record{Item: id, Root: root, For: minor})}
	return true, write(dataDir, doc)
}

// Reset forgets every decline and returns how many there were (0 for a missing or unreadable file).
func Reset(dataDir string) (n int, err error) {
	if dataDir == "" {
		return 0, errors.New("no data folder")
	}
	if d, rerr := read(dataDir); rerr == nil {
		n = d.Len()
	}
	path := filepath.Join(dataDir, StoreFile)
	if err := os.Remove(path); err != nil && !fileio.IsNotExist(err, path) {
		return 0, err
	}
	return n, nil
}

// names reports whether a record of id is one of item: of its own id or of the name a no to one of
// its findings is kept under (DeclineAs).
func names(item, id string) bool {
	return id == item || item == "core.stacks" && id == stacksOff
}

// ResetItem forgets the declines of one item and returns how many it removed: with root "" every
// record of the item (any root, and the machine-wide one), else only the record of that root. A
// missing store, or an item without a record, is a no-op (nothing is written). An unreadable store
// is an error: `buenzli setup reset` without an item clears it.
func ResetItem(dataDir, id, root string) (n int, err error) {
	if dataDir == "" {
		return 0, errors.New("no data folder")
	}
	current, err := read(dataDir)
	if err != nil {
		return 0, &UnreadableError{StoreFile, dataDir, err}
	}
	root = normRoot(root)
	kept := []record{}
	for _, r := range current.list {
		if names(id, r.Item) && (root == "" || r.Root == root) {
			n++
			continue
		}
		kept = append(kept, r)
	}
	if n == 0 {
		return 0, nil
	}
	return n, write(dataDir, document{Version: storeVersion, Declined: kept})
}

// write replaces the store whole with replace.Write. The folder is created 0700 and the file 0600
// (POSIX).
func write(dataDir string, doc document) error {
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return replace.Write(dataDir, StoreFile, append(data, '\n'), 0o700)
}

func fallbackPath(projectRoot string) string {
	return filepath.Join(projectRoot, filepath.FromSlash(FallbackFile))
}

// readFallback parses the project's fallback file. A missing file is empty and no error; a line
// that is no record is skipped, so a damaged file loses only that line.
func readFallback(projectRoot string) ([]fallbackRecord, error) {
	path := fallbackPath(projectRoot)
	data, err := fileio.Read(path, MaxStoreBytes)
	var big *fileio.TooLargeError
	switch {
	case fileio.IsNotExist(err, path):
		return nil, nil
	case errors.As(err, &big):
		return nil, errTooLarge
	case err != nil:
		return nil, err
	}
	var out []fallbackRecord
	for _, line := range strings.Split(string(data), "\n") {
		var r fallbackRecord
		if strings.TrimSpace(line) == "" || json.Unmarshal([]byte(line), &r) != nil || r.ID == "" {
			continue
		}
		r.Root = normRoot(r.Root)
		out = append(out, r)
	}
	return out, nil
}

func writeFallback(projectRoot string, recs []fallbackRecord) error {
	var b strings.Builder
	for _, r := range recs {
		line, err := json.Marshal(r)
		if err != nil {
			return err
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	path := fallbackPath(projectRoot)
	return replace.Write(filepath.Dir(path), filepath.Base(path), []byte(b.String()), 0o700)
}

// loadAllDeclines reads the data folder store and then the project's fallback files; each
// one's decline counts. None fails: an unreadable file reads as no declines, one line logged.
func loadAllDeclines(log hooklog.Logger, dataDir, projectRoot string) Declines {
	d := loadDeclines(log, dataDir)
	if projectRoot == "" {
		return d
	}
	for _, folder := range FallbackFolders(projectRoot) {
		recs, err := readFallback(folder)
		if err != nil {
			logStore(log, FallbackFile, "decline file not readable", err)
			continue
		}
		for _, r := range recs {
			d.list = append(d.list, record{Item: r.ID, Root: r.Root, For: r.For})
		}
	}
	return d
}

// FallbackFolders are the folders whose fallback file counts in the project at projectRoot: its own
// and, in a linked worktree, the same folder of the main one.
func FallbackFolders(projectRoot string) []string {
	folders := []string{projectRoot}
	if real := resolved(projectRoot); project.InMainWorktree(real) != real {
		folders = append(folders, project.InMainWorktree(real))
	}
	return folders
}

// DeclineFallback is Decline for the fallback file under projectRoot.
func DeclineFallback(projectRoot, id, root, minor string) (added bool, err error) {
	if projectRoot == "" {
		return false, errors.New("no project folder")
	}
	recs, err := readFallback(projectRoot)
	if err != nil {
		return false, &UnreadableError{FallbackFile, projectRoot, err}
	}
	root = normRoot(root)
	for _, r := range recs {
		if r.ID == id && r.Root == root && r.For == minor {
			return false, nil
		}
	}
	recs = append(recs, fallbackRecord{ID: id, Root: root, For: minor, At: time.Now().UTC().Format(time.RFC3339)})
	return true, writeFallback(projectRoot, recs)
}

// ResetFallback is Reset (item "") or ResetItem for the fallback file under projectRoot; the
// file is removed when nothing is left. An unreadable file is cleared by a reset of everything.
func ResetFallback(projectRoot, id, root string) (n int, err error) {
	if projectRoot == "" {
		return 0, errors.New("no project folder")
	}
	recs, rerr := readFallback(projectRoot)
	if rerr != nil && id != "" {
		return 0, &UnreadableError{FallbackFile, projectRoot, rerr}
	}
	root = normRoot(root)
	kept := []fallbackRecord{}
	for _, r := range recs {
		if id == "" || (names(id, r.ID) && (root == "" || r.Root == root)) {
			n++
			continue
		}
		kept = append(kept, r)
	}
	if n == 0 && rerr == nil {
		return 0, nil
	}
	if len(kept) == 0 {
		path := fallbackPath(projectRoot)
		if err := os.Remove(path); err != nil && !fileio.IsNotExist(err, path) {
			return 0, err
		}
		return n, nil
	}
	return n, writeFallback(projectRoot, kept)
}
