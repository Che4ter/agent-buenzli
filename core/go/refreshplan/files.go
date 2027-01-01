package refreshplan

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
)

// Files are the files of a project, in a commit (Commit) or on disk (Dir). Names are slash-separated and
// relative to the project's folder. Neither follows a link, which could lead out of the project.
type Files interface {
	// Read returns the file name, found false where there is none. A link, on the way to it too, and
	// anything else that is no regular file is a *NotFileError; more than limit bytes is an error.
	Read(ctx context.Context, name string, limit int64) (data []byte, found bool, err error)
	// Fetch prepares the Read of names with limit, so that many files come in one go. What is wrong with
	// one of them is the answer of its Read.
	Fetch(ctx context.Context, names []string, limit int64) error
	// List returns the names in the folder dir, sorted, found false where there is no such folder. A link, on
	// the way to it too, is a *NotFileError.
	List(ctx context.Context, dir string) (names []string, found bool, err error)
}

// NotFileError is a name that is there and that Files does not read.
type NotFileError struct {
	Name string // what is no file or folder: the name asked for, or a link on the way to it
	Link bool
}

func (e *NotFileError) Error() string {
	if e.Link {
		return e.Name + " is a link"
	}
	return e.Name + " is not a regular file"
}

// Dir is the Files of the project in the folder root on disk.
func Dir(root string) Files { return dir(root) }

type dir string

// entry is what name is; the error is a *NotFileError for a link.
func (d dir) entry(name string) (info fs.FileInfo, found bool, err error) {
	at := ""
	for part := range strings.SplitSeq(name, "/") {
		if info != nil && !info.IsDir() {
			return nil, false, nil
		}
		at = path.Join(at, part)
		info, err = os.Lstat(d.path(at))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, fmt.Errorf("read %s: %w", name, err)
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return nil, false, &NotFileError{Name: at, Link: true}
		}
	}
	return info, true, nil
}

func (d dir) path(name string) string { return filepath.Join(string(d), filepath.FromSlash(name)) }

func (d dir) Fetch(context.Context, []string, int64) error { return nil }

func (d dir) Read(_ context.Context, name string, limit int64) ([]byte, bool, error) {
	info, found, err := d.entry(name)
	if err != nil || !found {
		return nil, false, err
	}
	if !info.Mode().IsRegular() {
		return nil, false, &NotFileError{Name: name}
	}
	data, err := fileio.Read(d.path(name), limit)
	if err != nil {
		return nil, false, fmt.Errorf("read %s: %w", name, err)
	}
	return data, true, nil
}

func (d dir) List(_ context.Context, name string) ([]string, bool, error) {
	info, found, err := d.entry(name)
	if err != nil || !found || !info.IsDir() {
		return nil, false, err
	}
	entries, err := os.ReadDir(d.path(name))
	if err != nil {
		return nil, false, fmt.Errorf("list %s: %w", name, err)
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	return names, true, nil
}

// Commit is the Files of the project in rel, a folder below the Git top ("" for the top itself), as
// commit holds them. It keeps what it read, and is not for concurrent use.
func Commit(top, commit, rel string) Files {
	return commitFiles(commit, rel, func(ctx context.Context, args ...string) (string, error) {
		return git(ctx, top, false, args...)
	})
}

func commitFiles(commit, rel string, run Git) *tree {
	return &tree{git: run, commit: commit, rel: rel, asked: map[string]bool{}, entries: map[string]treeEntry{}, blobs: map[string][]byte{}}
}

type tree struct {
	git         Git
	commit, rel string
	// asked are the paths from the Git top that ls-tree was asked for, entries what it found.
	asked   map[string]bool
	entries map[string]treeEntry
	blobs   map[string][]byte // by object
}

// The modes of git-ls-tree(1) that matter here (Git 2.98.0, read 2026-12-28).
const (
	modeFolder = "040000"
	modeLink   = "120000"
)

// treeEntry is one line of `git ls-tree -l`.
type treeEntry struct{ mode, kind, object, size string }

// batch bounds the files of one Git call (policy): Windows bounds a command line at 32767 characters
// (CreateProcessW, lpCommandLine).
const batch = 64

// parts are name and the folders on the way to it, the outermost first.
func parts(name string) []string {
	var all []string
	for i, r := range name {
		if r == '/' {
			all = append(all, name[:i])
		}
	}
	return append(all, name)
}

// look asks ls-tree for names and the folders on the way to them, and for what is in folder, "" for none.
func (t *tree) look(ctx context.Context, names []string, folder string) error {
	var specs []string
	for _, name := range names {
		for _, part := range parts(name) {
			if spec := path.Join(t.rel, part); !t.asked[spec] {
				t.asked[spec] = true
				specs = append(specs, spec)
			}
		}
	}
	if folder != "" {
		specs = append(specs, path.Join(t.rel, folder)+"/")
	}
	if len(specs) == 0 {
		return nil
	}
	out, err := t.git(ctx, append([]string{"ls-tree", "-l", "-t", "-z", "--full-tree", t.commit, "--"}, specs...)...)
	if err != nil {
		return err
	}
	// "<mode> <type> <object> <size>\t<file>\0"
	for line := range strings.SplitSeq(out, "\x00") {
		meta, name, _ := strings.Cut(line, "\t")
		if f := strings.Fields(meta); len(f) == 4 {
			t.entries[name] = treeEntry{f[0], f[1], f[2], f[3]}
		}
	}
	return nil
}

// entry is what name, which look asked for, is; the error is a *NotFileError for a link.
func (t *tree) entry(name string) (e treeEntry, found bool, err error) {
	for _, part := range parts(name) {
		if e.mode != "" && e.mode != modeFolder {
			return treeEntry{}, false, nil
		}
		if e, found = t.entries[path.Join(t.rel, part)]; !found {
			return treeEntry{}, false, nil
		}
		if e.mode == modeLink {
			return treeEntry{}, false, &NotFileError{Name: part, Link: true}
		}
	}
	return e, true, nil
}

func (t *tree) Fetch(ctx context.Context, names []string, limit int64) error {
	for some := range slices.Chunk(names, batch) {
		if err := t.look(ctx, some, ""); err != nil {
			return err
		}
		var objects []string
		var sizes []int64
		for _, name := range some {
			e, found, err := t.entry(name)
			size, serr := strconv.ParseInt(e.size, 10, 64)
			if err != nil || !found || e.kind != "blob" || serr != nil || size > limit {
				continue // Read says what it is
			}
			if t.blobs[e.object] == nil && !slices.Contains(objects, e.object) {
				objects, sizes = append(objects, e.object), append(sizes, size)
			}
		}
		if len(objects) == 0 {
			continue
		}
		// For blobs it prints their plain contents, one after the other (git-show(1), DESCRIPTION).
		out, err := t.git(ctx, append([]string{"show"}, objects...)...)
		if err != nil {
			return err
		}
		rest := []byte(out)
		for i, size := range sizes {
			if int64(len(rest)) < size {
				return errors.New("git show printed less than the files in HEAD hold")
			}
			t.blobs[objects[i]] = slices.Clone(rest[:size])
			rest = rest[size:]
		}
		if len(rest) > 0 {
			return errors.New("git show printed more than the files in HEAD hold")
		}
	}
	return nil
}

func (t *tree) Read(ctx context.Context, name string, limit int64) ([]byte, bool, error) {
	if err := t.Fetch(ctx, []string{name}, limit); err != nil {
		return nil, false, err
	}
	e, found, err := t.entry(name)
	if err != nil || !found {
		return nil, false, err
	}
	if e.kind != "blob" {
		return nil, false, &NotFileError{Name: name}
	}
	size, err := strconv.ParseInt(e.size, 10, 64)
	if err != nil {
		return nil, false, fmt.Errorf("read %s in HEAD: this clone does not hold it", name)
	}
	if size > limit {
		return nil, false, fmt.Errorf("%s in HEAD has %d bytes, above the limit of %d", name, size, limit)
	}
	return slices.Clone(t.blobs[e.object]), true, nil
}

func (t *tree) List(ctx context.Context, name string) ([]string, bool, error) {
	if err := t.look(ctx, []string{name}, name); err != nil {
		return nil, false, err
	}
	e, found, err := t.entry(name)
	if err != nil || !found || e.mode != modeFolder {
		return nil, false, err
	}
	names := []string{}
	for full := range t.entries {
		if path.Dir(full) == path.Join(t.rel, name) {
			names = append(names, path.Base(full))
		}
	}
	slices.Sort(names)
	return names, true, nil
}

// Git returns the stdout of `git <args>` in the repository of a project.
type Git func(ctx context.Context, args ...string) (string, error)

// gitTimeout bounds one Git call; each only reads.
const gitTimeout = time.Minute

// git returns the stdout of `git <args>` in top, whatever a git hook's variables say; paths are names,
// not patterns. local keeps a Git that knows the variable from fetching an object that a partial clone
// lacks (git(1), GIT_NO_LAZY_FETCH): the call fails instead.
func git(ctx context.Context, top string, local bool, args ...string) (string, error) {
	env := append(gitrun.ForeignEnv(os.Environ()), "GIT_LITERAL_PATHSPECS=1", "GIT_GLOB_PATHSPECS=0", "GIT_ICASE_PATHSPECS=0")
	if local {
		env = append(env, "GIT_NO_LAZY_FETCH=1")
	}
	return gitrun.Output(ctx, top, env, args, gitTimeout)
}
