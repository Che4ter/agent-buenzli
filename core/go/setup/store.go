package setup

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
	"github.com/Che4ter/agent-buenzli/core/go/internal/replace"
)

// The decline store: the user's no to a setup item, written by `buenzli setup decline`
// and read by the hook. One file in the plugin data folder:
//
//	{"version": 1, "declined": [{"item": "<id>"}, {"item": "<id>", "root": "<absolute root>"}]}
//
// A project item is declined for one root, a machine item (or a decline without a root) for the
// whole machine. Roots are compared after filepath.Clean, filepath.EvalSymlinks when the path
// resolves and, on Windows, case folding. The file is rewritten whole through a temp file in the
// same folder and a rename (WRITE-01); a repeated decline of the same (id, root) is a no-op, the
// writer rejecting it against its own file (WRITE-02 natural key, WRITE-06). Two parallel
// declines may lose one record (the last rename wins): accepted.

// StoreFile is the decline file's name inside the data folder.
const StoreFile = "setup-declines.json"

// MaxStoreBytes is the largest decline file read (unit: bytes; rule INPUT-03).
const MaxStoreBytes = 65536

const storeVersion = 1

type record struct {
	Item string `json:"item"`
	Root string `json:"root,omitempty"`
}

type document struct {
	Version  int      `json:"version"`
	Declined []record `json:"declined"`
}

// Declines is the declined (item, root) pairs read from the store; roots are normalised.
type Declines struct {
	list []record
}

// normRoot is root cleaned, with links resolved when it resolves and case folded on Windows.
func normRoot(root string) string { return normRootFor(runtime.GOOS, root) }

// normRootFor is normRoot for the operating system goos (a runtime.GOOS value).
func normRootFor(goos, root string) string {
	if root == "" {
		return ""
	}
	root = filepath.Clean(root)
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	if goos == "windows" {
		root = strings.ToLower(root)
	}
	return root
}

// Has reports whether item is declined for root. A decline written without a root covers every
// root; machine items are asked with root "".
func (d Declines) Has(id, root string) bool {
	root = normRoot(root)
	for _, r := range d.list {
		if r.Item != id {
			continue
		}
		if r.Root == "" || r.Root == root {
			return true
		}
	}
	return false
}

// Len is the number of declined pairs.
func (d Declines) Len() int { return len(d.list) }

func logStore(log hooklog.Logger, reason string, err error) {
	rec := map[string]any{"event": "setup_check", "outcome": "skipped", "reason": reason, "file": StoreFile}
	if err != nil {
		rec["error"] = string(errkind.Of(err))
	}
	log.Event(rec, "setup_check")
}

// errFutureVersion is a decline file written by a newer binary.
var errFutureVersion = errors.New("decline file has a newer version")

// errTooLarge is a decline file over MaxStoreBytes.
var errTooLarge = errors.New("decline file is over the size cap")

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
		out.list = append(out.list, record{Item: r.Item, Root: normRoot(r.Root)})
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
		logStore(log, "decline file not readable", err)
		return Declines{}
	}
	return d
}

// Decline records that item is declined for root ("" = the whole machine). added is false when the
// pair is already there (nothing is written). A decline file that cannot be read is an error, not
// overwritten: `buenzli setup reset` clears it.
func Decline(dataDir, id, root string) (added bool, err error) {
	if dataDir == "" {
		return false, errors.New("no data folder")
	}
	current, err := read(dataDir)
	if err != nil {
		return false, fmt.Errorf("%s is not readable (%w); run buenzli setup reset", StoreFile, err)
	}
	root = normRoot(root)
	for _, r := range current.list {
		if r.Item == id && r.Root == root {
			return false, nil
		}
	}
	doc := document{Version: storeVersion, Declined: append(current.list, record{Item: id, Root: root})}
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
		return 0, fmt.Errorf("%s is not readable (%w); run buenzli setup reset", StoreFile, err)
	}
	root = normRoot(root)
	kept := []record{}
	for _, r := range current.list {
		if r.Item == id && (root == "" || r.Root == root) {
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

// write replaces the store whole: a temp file in the same folder, then replace.File (the replace
// step of every state file). The folder is
// created 0700 and the file 0600 (POSIX).
func write(dataDir string, doc document) error {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dataDir, StoreFile+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, err = tmp.Write(append(data, '\n'))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(name, 0o600)
	}
	if err == nil {
		err = replace.File(name, filepath.Join(dataDir, StoreFile)) // retries a transient Windows lock
	}
	if err != nil {
		_ = os.Remove(name) // cleanup of a temp file after a failure; the original error is what is returned
	}
	return err
}
