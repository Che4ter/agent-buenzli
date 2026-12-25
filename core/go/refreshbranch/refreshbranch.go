// Package refreshbranch names the branch `buenzli refresh` makes and looks it up. The command and
// the setup check share it.
package refreshbranch

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path"
	"strings"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
)

const (
	prefix = "buenzli/refresh-v"
	// maxSlug bounds the folder part of a name (policy): a ref is a file, and file systems bound a
	// file name.
	maxSlug = 100
	timeout = time.Minute
)

// Name is the branch of a refresh to version (with or without "v") of the project in rel, its
// folder below the Git top (slash-separated; "" or "." for the top). Every folder has a name of
// its own, so the roots of a monorepo do not meet.
func Name(version, rel string) string {
	name := prefix + strings.TrimPrefix(version, "v")
	if rel = path.Clean(rel); rel == "." {
		return name
	}
	return name + "-" + slug(rel)
}

// slug is rel as a part of a ref name (git-check-ref-format(1), DESCRIPTION; Git 2.56.1, read
// 2026-12-24): a-z, 0-9, "." and "-" stay, the rest becomes "-". Where that changed anything, or
// the end is one git refuses, a hash of the path ends it, so two folders never share a slug.
func slug(rel string) string {
	s := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '-' {
			return r
		}
		return '-'
	}, rel)
	for strings.Contains(s, "..") {
		s = strings.ReplaceAll(s, "..", ".-")
	}
	s = s[:min(len(s), maxSlug)]
	if s == rel && !strings.HasSuffix(s, ".") && !strings.HasSuffix(s, ".lock") {
		return s
	}
	sum := sha256.Sum256([]byte(rel))
	return fmt.Sprintf("%s-%x", s, sum[:4])
}

// Exists reports whether the repository of the folder top has the branch name (one of Name), as a
// local branch or as the remote-tracking ref of one of its remotes. It changes nothing.
func Exists(ctx context.Context, top, name string) (bool, error) {
	found, err := find(ctx, top, name, func(branch string) bool { return branch == name })
	return found != "", err
}

// FindMinor is Exists for the branch of a refresh of the project in rel to any patch of the minor
// version that version belongs to; it returns the branch's name, "" for none.
func FindMinor(ctx context.Context, top, version, rel string) (string, error) {
	name := Name(version, rel)
	version = strings.TrimPrefix(version, "v")
	folder := name[len(prefix)+len(version):]
	minor := prefix + version[:strings.LastIndex(version, ".")+1]
	return find(ctx, top, minor+"*", func(branch string) bool {
		patch, ok := strings.CutPrefix(branch, minor)
		if !ok {
			return false
		}
		patch, ok = strings.CutSuffix(patch, folder)
		return ok && patch != "" && strings.Trim(patch, "0123456789") == ""
	})
}

// find is the first branch that pattern lists, local or remote-tracking, and match accepts; "" for
// none.
func find(ctx context.Context, top, pattern string, match func(branch string) bool) (string, error) {
	remotes, err := git(ctx, top, "remote")
	if err != nil {
		return "", err
	}
	folders := []string{"refs/heads/"}
	// One remote per line; a remote's name is part of a ref name, so it holds no space.
	for _, remote := range strings.Fields(remotes) {
		folders = append(folders, "refs/remotes/"+remote+"/")
	}
	args := []string{"for-each-ref", "--format=%(refname)"}
	for _, folder := range folders {
		args = append(args, folder+pattern)
	}
	refs, err := git(ctx, top, args...)
	if err != nil {
		return "", err
	}
	// A pattern without a wildcard also lists the refs below it, so each answer is compared again
	// (git-for-each-ref(1), <pattern>; Git 2.56.1, read 2026-12-24).
	for ref := range strings.SplitSeq(refs, "\n") {
		for _, folder := range folders {
			if branch, ok := strings.CutPrefix(ref, folder); ok && match(branch) {
				return branch, nil
			}
		}
	}
	return "", nil
}

// git returns the stdout of `git <args>` in top, whatever a git hook's variables say.
func git(ctx context.Context, top string, args ...string) (string, error) {
	return gitrun.Output(ctx, top, gitrun.ForeignEnv(os.Environ()), args, timeout)
}
