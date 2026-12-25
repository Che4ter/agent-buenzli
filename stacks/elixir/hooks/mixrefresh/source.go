package mixrefresh

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/refresh"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixscan"
)

const (
	mixExs  = "mix.exs"
	mixLock = "mix.lock"
)

// refused is a *refresh.Refused with the move of the pin in file to the release tag to, by hand.
func refused(file, to, format string, args ...any) error {
	return &refresh.Refused{Reason: fmt.Sprintf(format, args...), Steps: []string{
		fmt.Sprintf("set tag: %q on the :buenzli_elixir dependency in %s, in place of any ref:, branch: or path:", to, file),
		"run `mix deps.update buenzli_elixir`, `mix deps.get` and `mix buenzli.rules_sync`",
		"read the diff of " + mixLock + ": only the entry buenzli_elixir should differ",
		"commit " + file + ", " + mixLock + " and .claude/rules/",
	}}
}

// stepsFile returns the mix.exs the steps by hand name when the file rel cannot be read: rel itself
// when it is one, else the project's own.
func stepsFile(rel string) string {
	if path.Base(rel) == mixExs {
		return rel
	}
	return mixExs
}

// entry returns what rel, a slash-separated path below root, is. A link on the way is a
// *refresh.Refused: it could lead out of the temporary worktree, and Git commits no file through it.
func entry(root, rel, to string) (info fs.FileInfo, found bool, err error) {
	at := ""
	for part := range strings.SplitSeq(rel, "/") {
		if info != nil && !info.IsDir() {
			return nil, false, nil
		}
		at = path.Join(at, part)
		info, err = os.Lstat(filepath.Join(root, filepath.FromSlash(at)))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, fmt.Errorf("read %s: %w", rel, err)
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return nil, false, refused(stepsFile(rel), to, "%s is a link in HEAD", at)
		}
	}
	return info, true, nil
}

// noLinks is a *refresh.Refused when rel, a folder of root, is or holds a link: Mix writes below it,
// and through a link that would be outside the temporary worktree. A missing rel holds none.
func noLinks(root, rel, to string) error {
	top := filepath.Join(root, rel)
	return filepath.WalkDir(top, func(at string, d fs.DirEntry, err error) error { // follows no link
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read %s: %w", rel, err)
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return refused(mixExs, to, "%s is a link in HEAD", path.Join(rel, filepath.ToSlash(strings.TrimPrefix(at, top))))
		}
		return nil
	})
}

// readSource reads the Mix file rel below root. In a text it accepts, an offset in the lines of
// mixscan maps to one byte of the file.
func readSource(root, rel, to string) (data []byte, found bool, err error) {
	if _, found, err = entry(root, rel, to); err != nil || !found {
		return nil, false, err
	}
	data, err = mixscan.ReadCapped(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return nil, false, fmt.Errorf("read %s: %w", rel, err)
	}
	if !utf8.Valid(data) {
		return nil, false, refused(stepsFile(rel), to, "%s is not valid UTF-8", rel)
	}
	if bytes.Count(data, []byte("\r")) != bytes.Count(data, []byte("\r\n")) {
		return nil, false, refused(stepsFile(rel), to, "%s holds a carriage return that ends no line", rel)
	}
	return data, true, nil
}
