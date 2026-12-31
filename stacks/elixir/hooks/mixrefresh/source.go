package mixrefresh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/elixirlist"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/refresh"
	"github.com/Che4ter/agent-buenzli/core/go/refreshplan"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
)

const (
	mixExs  = "mix.exs"
	mixLock = "mix.lock"
)

// refused is a *refresh.Refused with the move of the pin in file to the release tag to, by hand.
func refused(file, to, format string, args ...any) error {
	return &refresh.Refused{Reason: fmt.Sprintf(format, args...), Steps: []string{
		fmt.Sprintf("set tag: %q on the :buenzli_elixir dependency in %s, in place of any ref:, branch: or path:", to, file),
		"run `mix deps.update buenzli_elixir` and `mix deps.get`",
		elixirlist.ConvertByHand,
		"run `mix buenzli.rules_sync`",
		"read the diff of " + mixLock + ": only the entry buenzli_elixir should differ",
		"commit " + file + ", " + mixLock + ", " + projconfig.Name + " and .claude/rules/",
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

// unlinked is err, or for a link that refreshplan.Files does not follow a *refresh.Refused; rel is the
// name that was asked for.
func unlinked(err error, rel, to string) error {
	var other *refreshplan.NotFileError
	if errors.As(err, &other) && other.Link {
		return refused(stepsFile(rel), to, "%s is a link in HEAD", other.Name)
	}
	return err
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

// readSource reads the Mix file rel. In a text it accepts, an offset in the lines of mixscan maps to
// one byte of the file.
func readSource(ctx context.Context, files refreshplan.Files, rel, to string) (data []byte, found bool, err error) {
	if data, found, err = files.Read(ctx, rel, setup.MaxFileBytes); err != nil || !found {
		return nil, false, unlinked(err, rel, to)
	}
	if !utf8.Valid(data) {
		return nil, false, refused(stepsFile(rel), to, "%s is not valid UTF-8", rel)
	}
	if bytes.Count(data, []byte("\r")) != bytes.Count(data, []byte("\r\n")) {
		return nil, false, refused(stepsFile(rel), to, "%s holds a carriage return that ends no line", rel)
	}
	return data, true, nil
}
