package fetchrules

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Che4ter/agent-buenzli/core/go/elixirlist"
	"github.com/Che4ter/agent-buenzli/core/go/ruleids"
)

// WriteRequest names the project Write and Drift work on.
type WriteRequest struct {
	Root     string // the folder that holds buenzli.toml and takes .claude/rules/
	RepoBase string // what a relative `repo` of that buenzli.toml resolves against
}

// Written is what Write did.
type Written struct {
	Paths  []string // the files written and removed, slash-separated and relative to the root
	Commit string   // the playbook commit they come from, 40 hex digits
}

// Write generates the rules of the project at r.Root as `fetch-rules` does. A project that lists
// "elixir" is refused. It does not warn about files that Git ignores. On an error nothing is
// returned; a failure between two writes can leave some files written.
func (o Options) Write(ctx context.Context, r WriteRequest, stderr io.Writer) (Written, error) {
	p, err := o.prepareRequest(ctx, r, stderr)
	if err != nil {
		return Written{}, err
	}
	if err := writeAll(r.Root, p.files, p.stale, stderr); err != nil {
		return Written{}, err
	}
	return Written{Paths: append(relsOf(p.files), p.stale...), Commit: p.sha}, nil
}

// Drift returns the paths that `fetch-rules --check` would report for the project at r.Root
// (missing, changed or extra), relative to r.Root, but not a file that differs only in the notes on
// rules that the project replaces: nobody edited it. It writes nothing below r.Root. It refuses what
// Write refuses.
func (o Options) Drift(ctx context.Context, r WriteRequest, stderr io.Writer) ([]string, error) {
	p, err := o.prepareRequest(ctx, r, stderr)
	if err != nil {
		return nil, err
	}
	found, err := differences(r.Root, p.files, p.stale, ruleids.WithoutNotes)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, d := range found {
		paths = append(paths, d.rel)
	}
	return paths, nil
}

// prepareRequest is prepare for the buenzli.toml at r.Root, of a project without Elixir.
func (o Options) prepareRequest(ctx context.Context, r WriteRequest, stderr io.Writer) (prepared, error) {
	cfg, err := elixirlist.LoadConverted(r.Root)
	if err != nil {
		return prepared{}, err
	}
	if cfg.Elixir != nil {
		return prepared{}, errElixirConfig()
	}
	return prepare(ctx, r, cfg, nil, stderr)
}

const changelogName = "CHANGELOG.md"

// MaxChangelog caps a CHANGELOG.md of the playbook (unit: bytes; policy).
const MaxChangelog = 4 << 20

// errNoChangelog is the answer of Changelog for a commit without a CHANGELOG.md file at its root.
var errNoChangelog = errors.New("the playbook has no CHANGELOG.md at this ref")

// Changelog returns the bytes of the root CHANGELOG.md of req.Repo at req.Ref, at most 4 MiB
// (a larger one is an error); req.Stacks and req.Core are not read. With BUENZLI_CHECKOUT set it
// reads the committed file of that folder, whose HEAD must be the ref, without the network.
// Otherwise it fetches the commit into a temporary repository, which it removes: one fetch of
// depth 1, after an `ls-remote` unless the ref is a commit. The fetch cache is not touched.
func Changelog(ctx context.Context, req SourceRequest, stderr io.Writer) ([]byte, error) {
	if checkout := os.Getenv("BUENZLI_CHECKOUT"); checkout != "" {
		sha, err := localCheckout(ctx, checkout, req.Ref, nil, "BUENZLI_CHECKOUT", "")
		if err != nil {
			return nil, err
		}
		return committedChangelog(ctx, checkout, gitEnv(), sha)
	}
	repo := resolveRepo(req.Root, req.Repo)
	sha, err := resolveRef(ctx, repo, req.Ref, stderr)
	if err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "fetch-rules-changelog-")
	if err != nil {
		return nil, callFailed(os.TempDir(), err)
	}
	defer func() { _ = os.RemoveAll(tmp) }() // best-effort removal of our own temp folder; the result is already decided
	bare := filepath.Join(tmp, "repo.git")
	if err := fetchCommit(ctx, bare, repo, sha); err != nil {
		return nil, err
	}
	return committedChangelog(ctx, bare, bareEnv(), sha)
}

// committedChangelog reads CHANGELOG.md of commit sha in the repository at dir, git run with env; its
// size is asked first, so a larger file is never read.
func committedChangelog(ctx context.Context, dir string, env []string, sha string) ([]byte, error) {
	// dir can be a checkout of the user, and a partial clone: there a read fetches what is missing,
	// which starts the hook reference-transaction.
	list := []string{"ls-tree", sha, "--", changelogName}
	hooksOff, env, err := hooksOffFor(ctx, gitTimeout, dir, env, list)
	if err != nil {
		return nil, err
	}
	listed, err := gitWith(ctx, gitTimeout, dir, hooksOff, env, list...)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(listed, "100") { // the mode of a regular file; nothing listed, a folder or a link has none
		return nil, errNoChangelog
	}
	object := sha + ":" + changelogName
	out, err := gitWith(ctx, gitTimeout, dir, hooksOff, env, "cat-file", "-s", object)
	if err != nil {
		return nil, err
	}
	size, err := strconv.ParseInt(out, 10, 64)
	if err != nil {
		return nil, errf("git cat-file -s %s: %v", object, err)
	}
	if size > MaxChangelog {
		return nil, errf("%s is %d bytes, above the limit of %d", object, size, MaxChangelog)
	}
	// Not git(), which trims: `git show` of a blob prints its plain contents (git-show(1),
	// DESCRIPTION; Git 2.56.1, read 2026-12-24).
	text, errOut, code, err := runGit(ctx, dir, env, append(hooksOff, "show", object)...)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, errf("git show %s failed: %s", object, strings.TrimSpace(errOut))
	}
	return []byte(text), nil
}
