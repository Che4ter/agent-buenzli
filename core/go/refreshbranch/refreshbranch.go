// Package refreshbranch names the branch `buenzli refresh` makes, looks it up and reads the files the
// command starts from. The command and the setup check share it.
package refreshbranch

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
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
	found, err := findName(ctx, top, name)
	return len(found) > 0, err
}

// FindMinor is Exists for the branch of a refresh of the project in rel to any patch of the minor
// version that version belongs to; it returns the branch's name, "" for none.
func FindMinor(ctx context.Context, top, version, rel string) (string, error) {
	name := Name(version, rel)
	version = strings.TrimPrefix(version, "v")
	folder := name[len(prefix)+len(version):]
	minor := prefix + version[:strings.LastIndex(version, ".")+1]
	found, err := find(ctx, top, minor+"*", func(branch string) bool {
		patch, ok := strings.CutPrefix(branch, minor)
		if !ok {
			return false
		}
		patch, ok = strings.CutSuffix(patch, folder)
		return ok && patch != "" && strings.Trim(patch, "0123456789") == ""
	})
	if err != nil || len(found) == 0 {
		return "", err
	}
	return found[0].branch, nil
}

// Merge says where the commits of a refresh branch are merged; the zero value is nowhere, or not all
// of them in one place, so the branch waits for its merge.
type Merge struct {
	// Here is whether HEAD holds them.
	Here bool
	// Into is the default branch that holds them, local ("main") or remote-tracking ("origin/main").
	// Another branch that holds them is not named: it can be work started from the refresh branch. ""
	// where HEAD holds one of them: what HEAD undid does not come back with that branch.
	Into string
}

// Merged looks for the commits of the refresh branch name, the local one and that of each remote as
// last fetched; without that branch the answer is the zero value. A squashed or rebased merge makes
// another commit, so it is not seen. It changes nothing.
func Merged(ctx context.Context, top, name string) (Merge, error) {
	found, err := findName(ctx, top, name)
	if err != nil || len(found) == 0 {
		return Merge{}, err
	}
	var commits []string
	for _, f := range found {
		if !slices.Contains(commits, f.commit) {
			commits = append(commits, f.commit)
		}
	}
	here := 0
	for _, commit := range commits {
		missing, err := git(ctx, top, "rev-list", "--max-count=1", commit, "--not", "HEAD")
		if err != nil {
			return Merge{}, err
		}
		if missing == "" {
			here++
		}
	}
	if here > 0 {
		return Merge{Here: here == len(commits)}, nil
	}
	places, err := defaultBranches(ctx, top)
	if err != nil {
		return Merge{}, err
	}
	for _, commit := range commits {
		refs, err := git(ctx, top, append([]string{"for-each-ref", "--format=%(refname)", "--contains", commit}, places...)...)
		if err != nil {
			return Merge{}, err
		}
		holding := strings.Split(refs, "\n")
		places = slices.DeleteFunc(places, func(place string) bool { return !slices.Contains(holding, place) })
		if len(places) == 0 { // without a pattern for-each-ref lists every ref
			return Merge{}, nil
		}
	}
	return Merge{Into: strings.TrimPrefix(strings.TrimPrefix(places[0], localRefs), remoteRefs)}, nil
}

// defaultBranches is the refs that may be the default branch of the repository, the likeliest first:
// what each remote names as its own (refs/remotes/<remote>/HEAD; git-remote(1), set-head; Git 2.98.0,
// read 2026-12-28), then main and master, each local before remote-tracking. Not every one exists.
func defaultBranches(ctx context.Context, top string) ([]string, error) {
	folders, err := remoteFolders(ctx, top)
	if err != nil {
		return nil, err
	}
	var out []string
	if len(folders) > 0 {
		args := []string{"for-each-ref", "--format=%(refname) %(symref)"}
		for _, folder := range folders {
			args = append(args, folder+"HEAD")
		}
		heads, err := git(ctx, top, args...)
		if err != nil {
			return nil, err
		}
		for line := range strings.SplitSeq(heads, "\n") {
			head, target, _ := strings.Cut(line, " ")
			if branch, ok := strings.CutPrefix(target, strings.TrimSuffix(head, "HEAD")); ok && branch != "" {
				out = append(out, localRefs+branch, target)
			}
		}
	}
	for _, branch := range []string{"main", "master"} {
		out = append(out, localRefs+branch)
		for _, folder := range folders {
			out = append(out, folder+branch)
		}
	}
	return out, nil
}

// Obstacle is a ref that keeps Git from making a branch; the zero value is none.
type Obstacle struct {
	Ref string // its full name
	// File is the file of a ref that Git can neither read nor delete, as a crash can leave one empty;
	// "" for a branch.
	File string
}

// InTheWay returns what keeps Git from making the local branch name: that branch itself, as another
// session can have made it, or another ref. A ref can be a file or a folder of refs, not both, so a
// branch "buenzli" and one below name block it. Of several it names one. It changes nothing.
func InTheWay(ctx context.Context, top, name string) (Obstacle, error) {
	// each part of name that ends at a slash, from the shortest, then name itself
	var parts []string
	for i, r := range name {
		if r == '/' {
			parts = append(parts, name[:i])
		}
	}
	parts = append(parts, name)
	// for-each-ref leaves out a ref it cannot read and exits 0, so the files are looked for. That comes
	// first: a branch made meanwhile is then listed, not taken for one of these. A repository with
	// another store of refs has no such file.
	var unread Obstacle
	args := []string{"for-each-ref", "--format=%(refname)"}
	for _, part := range parts {
		args = append(args, localRefs+part)
		file, err := git(ctx, top, "rev-parse", "--git-path", localRefs+part)
		if err != nil {
			return Obstacle{}, err
		}
		if file = strings.TrimSuffix(file, "\n"); !filepath.IsAbs(file) {
			file = filepath.Join(top, file)
		}
		if info, err := os.Lstat(file); err == nil && !info.IsDir() && unread.File == "" {
			unread = Obstacle{Ref: localRefs + part, File: file}
		}
	}
	refs, err := git(ctx, top, args...)
	if err != nil {
		return Obstacle{}, err
	}
	for full := range strings.SplitSeq(refs, "\n") {
		branch := strings.TrimPrefix(full, localRefs)
		if branch == name || strings.HasPrefix(name, branch+"/") || strings.HasPrefix(branch, name+"/") {
			return Obstacle{Ref: full}, nil
		}
	}
	return unread, nil
}

// HeadFile returns the file at name (slash-separated, below the Git top) in the commit HEAD, found
// false where HEAD has none. One above limit bytes is an error.
func HeadFile(ctx context.Context, top, name string, limit int64) (data []byte, found bool, err error) {
	// "<mode> <type> <object> <size>\t<file>\0" (git-ls-tree(1), -l; Git 2.98.0, read 2026-12-28)
	entry, err := git(ctx, top, "ls-tree", "-l", "-z", "--full-tree", "HEAD", "--", name)
	if err != nil || entry == "" {
		return nil, false, err
	}
	meta, _, _ := strings.Cut(entry, "\t")
	fields := strings.Fields(meta)
	if len(fields) != 4 || fields[1] != "blob" {
		return nil, false, fmt.Errorf("%s is no file in HEAD", name)
	}
	size, err := strconv.ParseInt(fields[3], 10, 64)
	if err != nil {
		return nil, false, fmt.Errorf("read the size of %s in HEAD: %w", name, err)
	}
	if size > limit {
		return nil, false, fmt.Errorf("%s in HEAD has %d bytes, above the limit of %d", name, size, limit)
	}
	text, err := git(ctx, top, "cat-file", "blob", fields[2])
	if err != nil {
		return nil, false, err
	}
	return []byte(text), true, nil
}

// The folders of local branches and of remote-tracking refs.
const (
	localRefs  = "refs/heads/"
	remoteRefs = "refs/remotes/"
)

// ref is one ref of a branch.
type ref struct {
	branch string // the branch's name, without the remote's
	commit string // the object id it holds
}

// findName is the refs of the branch name.
func findName(ctx context.Context, top, name string) ([]ref, error) {
	return find(ctx, top, name, func(branch string) bool { return branch == name })
}

// find is the branches that pattern lists, local or remote-tracking, and match accepts. Local ones
// come first, since for-each-ref sorts by the ref's name.
func find(ctx context.Context, top, pattern string, match func(branch string) bool) ([]ref, error) {
	remotes, err := remoteFolders(ctx, top)
	if err != nil {
		return nil, err
	}
	folders := append([]string{localRefs}, remotes...)
	args := []string{"for-each-ref", "--format=%(objectname) %(refname)"}
	for _, folder := range folders {
		args = append(args, folder+pattern)
	}
	refs, err := git(ctx, top, args...)
	if err != nil {
		return nil, err
	}
	var found []ref
	// A pattern without a wildcard also lists the refs below it, so each answer is compared again
	// (git-for-each-ref(1), <pattern>; Git 2.56.1, read 2026-12-24).
	for line := range strings.SplitSeq(refs, "\n") {
		commit, full, _ := strings.Cut(line, " ")
		for _, folder := range folders {
			if branch, ok := strings.CutPrefix(full, folder); ok && match(branch) {
				found = append(found, ref{branch: branch, commit: commit})
				break
			}
		}
	}
	return found, nil
}

// remoteFolders is the folder of the remote-tracking refs of each remote.
func remoteFolders(ctx context.Context, top string) ([]string, error) {
	remotes, err := git(ctx, top, "remote")
	if err != nil {
		return nil, err
	}
	var folders []string
	// One remote per line; a remote's name is part of a ref name, so it holds no space.
	for _, remote := range strings.Fields(remotes) {
		folders = append(folders, remoteRefs+remote+"/")
	}
	return folders, nil
}

// git returns the stdout of `git <args>` in top, whatever a git hook's variables say.
func git(ctx context.Context, top string, args ...string) (string, error) {
	return gitrun.Output(ctx, top, gitrun.ForeignEnv(os.Environ()), args, timeout)
}
