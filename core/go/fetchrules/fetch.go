package fetchrules

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/gitrun"
	"github.com/Che4ter/agent-buenzli/core/go/internal/replace"
	"github.com/Che4ter/agent-buenzli/core/go/projconfig"
	"github.com/Che4ter/agent-buenzli/core/go/rulerequest"
	"github.com/Che4ter/agent-buenzli/core/go/userdirs"
)

const (
	stampDir = ".stamps"
	repoName = "agent-buenzli"
)

var abbrevRe = regexp.MustCompile(`^[0-9a-fA-F]{7,39}$`)

// fetcher holds the seams of a fetch; the zero fetcher is the binary's.
type fetcher struct {
	// rename moves a fetched folder into the cache; nil = os.Rename (a test plays the other process
	// of a race through it).
	rename func(src, dst string) error
}

// renameDir moves src to dst with os.Rename, or with the fetcher's own rename.
func (fe fetcher) renameDir(src, dst string) error {
	rename := fe.rename
	if rename == nil {
		rename = os.Rename
	}
	return rename(src, dst)
}

// Error is a fetch or usage error, or a playbook that does not fit the config (exit 2); the refusal
// of the config itself is a *projconfig.Error.
type Error struct{ msg string }

func (e *Error) Error() string { return e.msg }

// Kind is errkind.Refused: the message says what was refused.
func (e *Error) Kind() errkind.Kind { return errkind.Refused }

func errf(format string, a ...any) *Error { return &Error{fmt.Sprintf(format, a...)} }

// MaxReadBytes caps the read of a rule source, a written rule file, the glob table and a cache stamp
// (rule INPUT-03). A FIFO or a device is never opened for a blocking read (core/go/fileio).
const MaxReadBytes = 1024 * 1024

// callFailed is the error of an operating-system call on path that failed with err; it names path
// where err does not name one itself. Windows has no word for a file where a folder is expected, so
// that is added.
func callFailed(path string, err error) error {
	if errors.Is(err, fs.ErrNotExist) && fileio.IsNotDir(err, path) {
		return fmt.Errorf("a file stands where a folder is expected: %w", err)
	}
	var call *fs.PathError
	var link *os.LinkError
	if errors.As(err, &call) || errors.As(err, &link) {
		return err
	}
	return fmt.Errorf("%s: %w", path, err)
}

// gitTimeout bounds one git call of fetch-rules (ls-remote, fetch, archive, ...): generous for a
// slow network, but a stall or a prompt (an SSH host key) never hangs a CI run forever.
const gitTimeout = 10 * time.Minute

// runGit runs git with an argument list (never a shell), stdout and stderr captured: no child
// inherits the binary's stdout. At most gitTimeout, git killed on a timeout (Unix: the git process;
// Windows: the tree; gitrun.RunEnv); a timeout, or ctx cancelled by the caller, is an *Error naming the step. A
// git that is not there is errkind.NotFound.
func runGit(ctx context.Context, dir string, env []string, args ...string) (stdout, stderr string, code int, err error) {
	return runGitWithin(ctx, gitTimeout, dir, env, args...)
}

// runGitWithin is runGit bounded by timeout instead of gitTimeout.
func runGitWithin(ctx context.Context, timeout time.Duration, dir string, env []string, args ...string) (stdout, stderr string, code int, err error) {
	out, errOut, code, runErr := gitrun.RunEnv(ctx, dir, env, args, timeout)
	if runErr != nil {
		return "", "", -1, gitDidNotRun(runErr, timeout, args)
	}
	return string(out), string(errOut), code, nil
}

// gitDidNotRun is the error of the git call args that did not run to its end.
func gitDidNotRun(err error, timeout time.Duration, args []string) error {
	switch {
	case errors.Is(err, context.Canceled):
		return errf("git %s was interrupted", gitrun.Subcommand(args))
	case errors.Is(err, context.DeadlineExceeded):
		return errf("git %s timed out after %s", gitrun.Subcommand(args), timeout)
	case errors.Is(err, exec.ErrNotFound) || errors.Is(err, syscall.ENOENT):
		return errkind.New(errkind.NotFound, "git not found: install Git or put it on PATH")
	}
	return callFailed("git", err)
}

// gitEnv is the environment of git(): GIT_ALLOW_PROTOCOL is set to the allowed transports unless
// the caller set it (an empty value counts as set). Every git call of this
// file works in another repository than the user's, so each takes gitrun.ForeignEnv. What the user or
// the system sets for new repositories and for a checkout is not meant for ours: the commits of a
// playbook have SHA-1 ids, and its files are taken as they are stored.
func gitEnv() []string {
	env := append(gitrun.ForeignEnv(os.Environ()), "GIT_DEFAULT_HASH=sha1", "GIT_ATTR_NOSYSTEM=1")
	if _, set := os.LookupEnv("GIT_ALLOW_PROTOCOL"); !set {
		env = append(env, "GIT_ALLOW_PROTOCOL=file:git:ssh:http:https")
	}
	return env
}

// git runs git: the trimmed stdout, or an Error naming the first two arguments.
func git(ctx context.Context, cwd string, args ...string) (string, error) {
	return gitWithin(ctx, gitTimeout, cwd, gitEnv(), args...)
}

// bareGit is git in the program's own bare repository at bare.
func bareGit(ctx context.Context, bare string, args ...string) (string, error) {
	return gitWithin(ctx, gitTimeout, bare, bareEnv(), args...)
}

// bareEnv is gitEnv for a call in the program's own bare repository, its working folder: GIT_DIR
// names it, since a user can forbid Git to take a bare repository for being in one
// (safe.bareRepository, git-config(1)).
func bareEnv() []string { return append(gitEnv(), "GIT_DIR=.") }

// readers are the subcommands of this file that start no hook in a repository that holds all its
// objects, as the program's own do (TestReadersStartNoHook): asking for hooks before each of them
// would double the processes, which are slow to start on Windows. In a partial clone of the user
// even a reader starts one, through the fetch of what it lacks: committedChangelog asks for them.
var readers = map[string]bool{"archive": true, "cat-file": true, "ls-remote": true, "ls-tree": true, "rev-parse": true}

// gitWithin is git bounded by timeout instead of gitTimeout. No hook of the user runs: the
// repository is the program's own, and a global hook is meant for the user's. Nor do the user's line
// endings or attributes reach `git archive`, which writes files as a checkout does: the tree check
// needs them as stored.
func gitWithin(ctx context.Context, timeout time.Duration, cwd string, env []string, args ...string) (string, error) {
	if readers[args[0]] {
		return gitWith(ctx, timeout, cwd, []string{"-c", "core.autocrlf=false", "-c", "core.eol=lf", "-c", "core.attributesFile="}, env, args...)
	}
	hooksOff, env, err := hooksOffFor(ctx, timeout, cwd, env, args)
	if err != nil {
		return "", err
	}
	return gitWith(ctx, timeout, cwd, hooksOff, env, args...)
}

// hooksOffFor is gitrun.HooksOff for the call args in cwd with env, or the first of several calls there.
func hooksOffFor(ctx context.Context, timeout time.Duration, cwd string, env, args []string) (options, envOut []string, err error) {
	options, env, err = gitrun.HooksOff(ctx, cwd, env, timeout)
	if errors.Is(err, gitrun.ErrConfig) {
		return nil, nil, errf("git %s failed: %v", strings.Join(args[:min(2, len(args))], " "), err)
	}
	if err != nil {
		return nil, nil, gitDidNotRun(err, timeout, args)
	}
	return options, env, nil
}

// gitWith runs git with the global options and the environment given: the trimmed stdout, or an
// Error naming the first two arguments.
func gitWith(ctx context.Context, timeout time.Duration, cwd string, options, env []string, args ...string) (string, error) {
	out, errOut, code, err := runGitWithin(ctx, timeout, cwd, env, slices.Concat(options, args)...)
	if err != nil {
		return "", err
	}
	if code != 0 {
		return "", errf("git %s failed: %s", strings.Join(args[:min(2, len(args))], " "), strings.TrimSpace(errOut))
	}
	return strings.TrimSpace(out), nil
}

var schemeLikeRe = regexp.MustCompile(`^[^/]*:`)

// ResolveRepo returns repo with a relative local path taken relative to base (fetch-rules: the
// project root); URLs and scp-style names stay.
func ResolveRepo(base, repo string) string { return resolveRepo(base, repo) }

// resolveRepo returns repo with a relative local path taken relative to root; URLs and scp-style
// names stay.
func resolveRepo(root, repo string) string {
	if strings.Contains(repo, "://") || fileio.IsRooted(repo) || schemeLikeRe.MatchString(repo) {
		return repo
	}
	return filepath.Join(root, repo)
}

// ShownRepo is repo for a message: a URL without its user and password, which a log would keep.
func ShownRepo(repo string) string {
	scheme, rest, isURL := strings.Cut(repo, "://")
	if !isURL {
		return repo
	}
	host, path, _ := strings.Cut(rest, "/")
	return scheme + "://" + host[strings.LastIndex(host, "@")+1:] + rest[len(host):len(rest)-len(path)] + path
}

// resolveRef resolves a tag, branch or full sha to a lowercase 40-hex commit sha.
func resolveRef(ctx context.Context, repo, ref string, stderr io.Writer) (string, error) {
	if hex40.MatchString(ref) {
		return strings.ToLower(ref), nil
	}
	names := []string{"refs/tags/" + ref + "^{}", "refs/tags/" + ref, "refs/heads/" + ref}
	out, err := git(ctx, "", append([]string{"ls-remote", "--", repo}, names...)...)
	if err != nil {
		return "", err
	}
	byRef := map[string]string{}
	for line := range strings.Lines(out) {
		line = strings.TrimRight(line, "\r\n")
		sha, name, ok := strings.Cut(line, "\t")
		if !ok || strings.Contains(name, "\t") {
			return "", errf("git ls-remote of %s printed a line that names no ref: %q", ShownRepo(repo), line)
		}
		byRef[name] = sha
	}
	for _, name := range names {
		if sha, ok := byRef[name]; ok {
			if strings.HasPrefix(name, "refs/heads/") {
				fmt.Fprintf(stderr, "fetch-rules: warning: ref %q is a branch; the result moves with it. Pin a full sha or a tag so --check is reproducible.\n", ref)
			}
			return strings.ToLower(sha), nil
		}
	}
	if abbrevRe.MatchString(ref) {
		return "", errf("ref %q is an abbreviated sha: use the full 40-character sha or a tag", ref)
	}
	return "", errf("ref %q not found in %s", ref, ShownRepo(repo))
}

var hex40 = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)

// neededPaths are the playbook folders to read: one per stack and, with core, the core.
func neededPaths(stacks []string, core bool) []string {
	var paths []string
	for _, s := range stacks {
		paths = append(paths, "stacks/"+s)
	}
	if core {
		paths = append(paths, "core")
	}
	return paths
}

func cacheRoot() (string, error) {
	base, ok := userdirs.Cache()
	if !ok {
		return "", errf("no home folder is known for the cache; set XDG_CACHE_HOME to an absolute path")
	}
	return filepath.Join(base, repoName), nil
}

func stampPath(dest, p string) string {
	return filepath.Join(dest, stampDir, strings.ReplaceAll(p, "/", "__"))
}

// settingEnv reports whether kv carries settings for Git: those of `git -c` of a parent, or the count
// without which Git reads no GIT_CONFIG_KEY_<n> (git-config(1), ENVIRONMENT).
func settingEnv(kv string) bool {
	name, _, _ := strings.Cut(kv, "=")
	return name == "GIT_CONFIG_PARAMETERS" || name == "GIT_CONFIG_COUNT"
}

// treeSHAOf is the git tree sha of the files under dest/p, computed with a throwaway index; ""
// when git cannot compute it.
func treeSHAOf(ctx context.Context, dest, p string) (string, error) {
	tmp, err := os.MkdirTemp("", "fetch-rules-tree-")
	if err != nil {
		return "", callFailed(os.TempDir(), err)
	}
	defer func() { _ = os.RemoveAll(tmp) }() // best-effort removal of our own temp folder; the result is already decided
	gd := filepath.Join(tmp, "g.git")
	// No setting reaches these calls, neither from a file nor from the environment, and the new
	// repository is made without a template: there is no hook to switch off.
	env := append(slices.DeleteFunc(gitrun.ForeignEnv(os.Environ()), settingEnv), "GIT_INDEX_FILE="+filepath.Join(tmp, "index"), "GIT_DIR="+gd,
		"GIT_WORK_TREE="+dest, "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_SYSTEM="+os.DevNull)
	add := []string{"-c", "core.autocrlf=false", "add", "-A", "-f", "--", p}
	var tree string
	for _, args := range [][]string{{"init", "-q", "--template="}, add, {"write-tree", "--prefix=" + p + "/"}} {
		out, errOut, code, err := runGit(ctx, dest, env, args...)
		switch {
		case err != nil:
			return "", err
		case code != 0 && args[0] == "init":
			return "", errf("git init failed: %s", strings.TrimSpace(errOut))
		case code != 0:
			return "", nil
		}
		tree = strings.TrimSpace(out)
	}
	return tree, nil
}

// cacheOK is true when dest/p is complete: its stamp holds the tree sha and the files hash to it.
// Stamps are re-hashed on every run.
func cacheOK(ctx context.Context, dest, p string) (bool, error) {
	data, err := fileio.Read(stampPath(dest, p), MaxReadBytes)
	if err != nil {
		return false, nil
	}
	stamped := strings.TrimSpace(string(data))
	if fi, err := os.Stat(filepath.Join(dest, p)); err != nil || !fi.IsDir() || !hex40.MatchString(stamped) {
		return false, nil
	}
	tree, err := treeSHAOf(ctx, dest, p)
	return tree == stamped, err
}

func writeStamp(dest, p, tree string) error {
	sp := stampPath(dest, p)
	// made here: a cache folder keeps the umask's mode, replace.Write would make it 0700
	if err := os.MkdirAll(filepath.Dir(sp), 0o777); err != nil {
		return callFailed(filepath.Dir(sp), err)
	}
	if err := replace.Write(filepath.Dir(sp), filepath.Base(sp), []byte(tree+"\n"), 0o777); err != nil {
		return callFailed(sp, err)
	}
	return nil
}

// removeStale removes a partial or edited cache folder (or a file or link in its place); a removal
// that fails is the error, naming the folder.
func removeStale(target string) error {
	if err := os.RemoveAll(target); err != nil {
		return callFailed(target, err)
	}
	if lexists(target) {
		if err := os.Remove(target); err != nil {
			return callFailed(target, err)
		}
	}
	return nil
}

func lexists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// fetch makes <cache>/<sha>/<path> exist for every path, fetching what is missing or fails its stamp.
// A path in optional that the commit does not have is left out, not an error.
func fetch(ctx context.Context, repo, sha string, paths []string, optional map[string]bool) (string, error) {
	return fetcher{}.fetch(ctx, repo, sha, paths, optional)
}

func (fe fetcher) fetch(ctx context.Context, repo, sha string, paths []string, optional map[string]bool) (string, error) {
	cache, err := cacheRoot()
	if err != nil {
		return "", err
	}
	dest := filepath.Join(cache, sha)
	missing, err := uncached(ctx, dest, paths)
	if err != nil {
		return "", err
	}
	if len(missing) == 0 {
		return dest, nil
	}
	if err := os.MkdirAll(dest, 0o777); err != nil {
		return "", callFailed(dest, err)
	}
	tmp, err := os.MkdirTemp(cache, "tmp")
	if err != nil {
		return "", callFailed(cache, err)
	}
	defer func() { _ = os.RemoveAll(tmp) }() // best-effort removal of our own temp folder; the result is already decided
	bare := filepath.Join(tmp, "repo.git")
	if err := fetchCommit(ctx, bare, repo, sha); err != nil {
		return "", err
	}
	if missing, err = presentFolders(ctx, bare, repo, sha, missing, optional); err != nil {
		return "", err
	}
	if len(missing) == 0 {
		return dest, nil
	}
	trees := map[string]string{}
	for _, p := range missing {
		if trees[p], err = bareGit(ctx, bare, "rev-parse", sha+":"+p); err != nil {
			return "", err
		}
	}
	out := filepath.Join(tmp, "out")
	if err := extractFolders(ctx, bare, sha, missing, filepath.Join(tmp, "a.tar"), out); err != nil {
		return "", err
	}
	for _, p := range missing {
		if err := fe.placeFolder(ctx, dest, out, p, sha, trees[p]); err != nil {
			return "", err
		}
	}
	return dest, nil
}

// uncached is the paths whose cache folder under dest is missing or not verified.
func uncached(ctx context.Context, dest string, paths []string) ([]string, error) {
	var missing []string
	for _, p := range paths {
		ok, err := cacheOK(ctx, dest, p)
		if err != nil {
			return nil, err
		}
		if !ok {
			missing = append(missing, p)
		}
	}
	return missing, nil
}

// fetchCommit creates the bare repository bare and fetches commit sha of repo into it (by sha,
// else every branch and tag), then checks that the commit is there.
func fetchCommit(ctx context.Context, bare, repo, sha string) error {
	// in our own folder: a repository of the user that git cannot read has no part in this
	if _, err := git(ctx, filepath.Dir(bare), "init", "--bare", "-q", bare); err != nil {
		return err
	}
	if _, err := bareGit(ctx, bare, "fetch", "-q", "--depth", "1", "--", repo, sha); err != nil {
		var e *Error
		if !errors.As(err, &e) {
			return err
		}
		// A server that refuses a fetch by sha: fetch every branch and tag, then find it. The refs go
		// under refs/buenzli, a name no branch or tag of a user has.
		if _, err := bareGit(ctx, bare, "fetch", "-q", "--", repo, "+refs/heads/*:refs/buenzli/heads/*", "+refs/tags/*:refs/buenzli/tags/*"); err != nil {
			return err
		}
	}
	if _, err := bareGit(ctx, bare, "cat-file", "-e", sha+"^{commit}"); err != nil {
		var e *Error
		if !errors.As(err, &e) {
			return err
		}
		return errf("commit %s not found in %s", sha, ShownRepo(repo))
	}
	return nil
}

// noSuchStack is the likely cause of a listed stack that the playbook does not know.
const noSuchStack = "the pinned playbook has no such stack"

// raiseMixTag is the way out of it where mix.exs pins the playbook.
const raiseMixTag = "raise the tag of `buenzli_elixir` in mix.exs to a release that has it and run `mix deps.update buenzli_elixir`"

// presentFolders is the folders of missing that exist at sha; an absent folder is an error unless
// optional names it.
func presentFolders(ctx context.Context, bare, repo, sha string, missing []string, optional map[string]bool) ([]string, error) {
	var present []string
	for _, p := range missing {
		listed, err := bareGit(ctx, bare, "ls-tree", "-d", "--name-only", sha, p)
		if err != nil {
			return nil, err
		}
		if listed == "" {
			if optional[p] {
				continue
			}
			cause := ""
			if strings.HasPrefix(p, "stacks/") {
				cause = ": " + noSuchStack + "; raise `ref` in " + projconfig.Name + " to a release that has it"
			}
			return nil, errf("%s/ does not exist at %s of %s%s", p, sha, ShownRepo(repo), cause)
		}
		present = append(present, p)
	}
	return present, nil
}

// extractFolders writes the folders of sha to the tar file archive and extracts it into out.
func extractFolders(ctx context.Context, bare, sha string, folders []string, archive, out string) error {
	if _, err := bareGit(ctx, bare, append([]string{"archive", "--format=tar", "-o", archive, sha}, folders...)...); err != nil {
		return err
	}
	f, err := os.Open(archive)
	if err != nil {
		return callFailed(archive, err)
	}
	defer f.Close()
	return extractTar(f, out)
}

// placeFolder verifies and stamps out/p, then moves it into dest/p. The stamp comes before the
// rename: a concurrent run never sees a folder without its stamp (it would fetch it again), and one
// that sees the stamp without the folder treats it as missing.
func (fe fetcher) placeFolder(ctx context.Context, dest, out, p, sha, want string) error {
	got, err := treeSHAOf(ctx, out, p)
	if err != nil {
		return err
	}
	if got != want {
		return errf("extracted %s does not match the tree of %s", p, sha)
	}
	if err := writeStamp(dest, p, want); err != nil {
		return err
	}
	target := filepath.Join(dest, p)
	if err := os.MkdirAll(filepath.Dir(target), 0o777); err != nil {
		return callFailed(filepath.Dir(target), err)
	}
	if lexists(target) {
		ok, err := cacheOK(ctx, dest, p)
		if err != nil {
			return err
		}
		if !ok { // partial or edited: replace it
			if err := removeStale(target); err != nil {
				return err
			}
		}
	}
	if !fileio.IsDir(target) {
		src := filepath.Join(out, p)
		if err := fe.renameDir(src, target); err != nil && !fileio.IsDir(target) { // a concurrent run that won the race is fine
			return callFailed(src, err)
		}
	}
	got, err = treeSHAOf(ctx, dest, p) // also checks a directory a concurrent run put there
	if err != nil {
		return err
	}
	if got != want {
		return errf("cache %s does not match the tree of %s; remove it and rerun", target, sha)
	}
	return nil
}

// inside returns an error unless base/rel resolves to a path inside base.
func inside(base, rel string) error {
	base = fileio.Lenient(base)
	p := rel
	if !fileio.IsRooted(rel) {
		p = filepath.Join(base, rel)
	}
	if !fileio.Within(base, fileio.Lenient(p)) {
		return errf("path %q resolves outside %s", rel, base)
	}
	return nil
}

// extractTar writes the archive under dest: a member that leaves dest, a link to an absolute path
// or out of dest and a special file stop the run; modes lose the group/other write bits and the
// set-id bits, and a file that is not user-executable loses every executable bit. On Windows the
// modes carry no permissions: a file is created with the default access and the mode arguments
// have no effect.
//
// The lexical checks give the refusals; an os.Root opened on dest enforces them under the calls
// Go 1.24's Root has (Lstat, Remove, OpenFile), so a link swapped in after a check cannot move a
// write out of dest. The calls Root gains only in Go 1.25 (MkdirAll, Symlink, Link, Chmod) keep
// the lexical checks alone.
func extractTar(r io.Reader, dest string) error {
	if err := os.MkdirAll(dest, 0o777); err != nil {
		return callFailed(dest, err)
	}
	destReal := fileio.Lenient(dest)
	root, err := os.OpenRoot(destReal)
	if err != nil {
		return callFailed(destReal, err)
	}
	defer func() { _ = root.Close() }() // the files are written and closed one by one below; closing the root handle writes nothing
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("the archive of git cannot be read: %w", err)
		}
		if hdr.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		orig := strings.TrimRight(hdr.Name, "/")
		name := strings.TrimLeft(orig, "/")
		if fileio.IsRooted(name) {
			return errf("archive member %q has an absolute path", orig)
		}
		target := fileio.Lenient(filepath.Join(destReal, filepath.FromSlash(name)))
		if !fileio.Within(destReal, target) {
			return errf("archive member %q would be extracted to %q, which is outside the destination", orig, target)
		}
		switch hdr.Typeflag {
		case tar.TypeSymlink:
			if fileio.IsRooted(hdr.Linkname) {
				return errf("archive member %q is a link to an absolute path", orig)
			}
			linkTarget := fileio.Lenient(filepath.Join(destReal, filepath.FromSlash(path.Dir(name)), filepath.FromSlash(hdr.Linkname)))
			if !fileio.Within(destReal, linkTarget) {
				return errf("archive member %q would link to %q, which is outside the destination", orig, linkTarget)
			}
		case tar.TypeLink:
			if fileio.IsRooted(hdr.Linkname) {
				return errf("archive member %q is a link to an absolute path", orig)
			}
			linkTarget := fileio.Lenient(filepath.Join(destReal, filepath.FromSlash(hdr.Linkname)))
			if !fileio.Within(destReal, linkTarget) {
				return errf("archive member %q would link to %q, which is outside the destination", orig, linkTarget)
			}
		case tar.TypeReg, tar.TypeDir:
		default:
			return errf("archive member %q is a special file", orig)
		}
		if err := extractMember(tr, hdr, root, filepath.Clean(filepath.FromSlash(name)), destReal); err != nil {
			return err
		}
	}
}

// extractMember writes one member at rel, its path below root (destReal) cleaned as filepath.Join
// cleans it, so rel names the target the checks of extractTar passed.
func extractMember(tr *tar.Reader, hdr *tar.Header, root *os.Root, rel, destReal string) error {
	target := filepath.Join(destReal, rel)
	if hdr.Typeflag == tar.TypeDir {
		if err := os.MkdirAll(target, 0o700); err != nil {
			return callFailed(target, err)
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o777); err != nil {
		return callFailed(filepath.Dir(target), err)
	}
	if fi, err := root.Lstat(rel); err == nil && !fi.IsDir() {
		_ = root.Remove(rel) // never write through an existing link; a failed removal fails the exclusive create below
	}
	switch hdr.Typeflag {
	case tar.TypeSymlink:
		if err := os.Symlink(hdr.Linkname, target); err != nil {
			return callFailed(target, err)
		}
	case tar.TypeLink:
		src := filepath.Join(destReal, filepath.FromSlash(hdr.Linkname))
		if err := os.Link(src, target); err != nil {
			return callFailed(src, err)
		}
	default:
		mode := os.FileMode(hdr.Mode & 0o755)
		if mode&0o100 == 0 {
			mode &^= 0o111
		}
		mode |= 0o600
		f, err := root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return callFailed(target, atTarget(target, err))
		}
		_, err = io.Copy(f, tr)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			err = os.Chmod(target, mode)
		}
		if err != nil {
			return callFailed(target, err)
		}
	}
	return nil
}

// atTarget re-roots the error of an os.Root call, which names the root-relative path, at the
// absolute target, so the classifiers that look at the path (fileio.IsNotDir on Windows stats its
// parent) look at the right place. An error without a path is returned as is.
func atTarget(target string, err error) error {
	var pe *fs.PathError
	if !errors.As(err, &pe) {
		return err
	}
	return &fs.PathError{Op: pe.Op, Path: target, Err: pe.Err}
}

// localCheckout validates a local playbook checkout (a clean work tree whose HEAD is ref) and
// returns its HEAD sha. label names it in messages: BUENZLI_CHECKOUT=<dir>, or the dependency checkout.
func localCheckout(ctx context.Context, checkout, ref string, paths []string, label, hint string) (string, error) {
	named := label + " " + checkout
	if label == "BUENZLI_CHECKOUT" {
		named = label + "=" + checkout
	}
	if !fileio.IsDir(checkout) {
		return "", errf("%s is not a directory%s", named, hint)
	}
	// Nothing is fetched into a partial clone (git(1), GIT_NO_LAZY_FETCH): a ref it lacks is not its
	// HEAD, and a fetch would start the user's hooks.
	env := append(gitrun.ForeignEnv(os.Environ()), "GIT_NO_LAZY_FETCH=1")
	g := func(args ...string) (stdout, stderr string, code int, err error) {
		return runGit(ctx, "", env, gitrun.ReadOnly(append([]string{"-C", checkout}, args...)...)...)
	}
	headOut, errOut, code, err := g("rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil {
		return "", err
	}
	if code != 0 {
		if reason := strings.TrimSpace(errOut); reason != "" && !strings.Contains(reason, "not a git repository") {
			return "", errf("git cannot read %s, and the header needs its commit sha: %s", named, reason)
		}
		return "", errf("%s is not a git checkout; the header needs its commit sha", named)
	}
	head := strings.TrimSpace(headOut)
	want := ref
	if ref != head { // the commit id itself needs no look-up
		out, _, code, err := g("rev-parse", "--verify", "--quiet", ref+"^{commit}")
		if err != nil {
			return "", err
		}
		if code != 0 {
			out = ""
		}
		want = strings.TrimSpace(out)
	}
	if want != head {
		return "", errf("ref %q does not match HEAD (%s) of %s: check out the configured ref there", ref, head[:min(12, len(head))], named)
	}
	// Only the folders the build reads count; a bytecode cache inside one cannot change the
	// output either. A read folder that was deleted shows as ` D` lines, so every read path goes to
	// git status, present or not.
	var read []string
	for _, p := range paths {
		if p == "core" {
			read = append(read, "core/rules")
		} else {
			read = append(read, p+"/rules", p+"/modules")
		}
	}
	var dirty []string
	if len(read) > 0 {
		status, errOut, code, err := g(append([]string{"status", "--porcelain", "--ignored", "--untracked-files=normal", "--"}, read...)...)
		if err != nil {
			return "", err
		}
		if code != 0 { // no output is then no sign of a clean work tree
			return "", errf("git status of %s failed: %s", named, strings.TrimSpace(errOut))
		}
		for l := range strings.Lines(status) {
			l = strings.TrimRight(l, "\r\n")
			if len(l) >= 3 && !slices.Contains(strings.Split(l[3:], "/"), "__pycache__") {
				dirty = append(dirty, l)
			}
		}
	}
	if len(dirty) > 0 {
		return "", errf("%s has uncommitted changes or ignored files under %s: commit or revert them (the header would stamp a sha the text does not match)", named, strings.Join(read, ", "))
	}
	return head, nil
}

// locate returns the playbook dir and sha. A request names the checkout, the only source then:
// BUENZLI_CHECKOUT and the cache are ignored.
func locate(ctx context.Context, root string, cfg *projconfig.Config, req *rulerequest.Request, stderr io.Writer) (string, string, error) {
	paths := neededPaths(cfg.Stacks, cfg.Core)
	if req != nil {
		checkout := req.Playbook.Path
		sha, err := localCheckout(ctx, checkout, req.Playbook.Version, paths, "the dependency checkout", ": run `mix deps.get` (mix.lock pins the playbook there)")
		if err != nil {
			return "", "", err
		}
		for _, p := range paths {
			if !fileio.IsDir(filepath.Join(checkout, p)) {
				cause := ""
				if strings.HasPrefix(p, "stacks/") {
					cause = ": " + noSuchStack + "; " + raiseMixTag
				}
				return "", "", errf("%s/ not found in the dependency checkout %s%s", p, checkout, cause)
			}
		}
		return checkout, sha, nil
	}
	return locatePaths(ctx, origin{root: root, repo: cfg.Repo, ref: cfg.Ref}, paths, nil, stderr)
}

// SourceRequest names the playbook Source returns: Repo at Ref, as the project at Root names it
// (a relative Repo is resolved against Root), with stacks/<s> of every stack in Stacks and, when
// Core is set, core.
type SourceRequest struct {
	Root, Repo, Ref string
	Stacks          []string
	Core            bool
}

// Source returns the playbook folder and commit sha for req.Repo at req.Ref, holding stacks/<s> of
// every stack of req.Stacks (stacks/elixir included) and, when req.Core is set, core: the
// BUENZLI_CHECKOUT folder when that is set (its HEAD must be the ref and the read folders clean, as
// for fetch-rules), else the fetch cache, fetching what is missing. A stack folder the playbook
// does not have at the ref is left out (dir/stacks/<s> is then absent), core is required. It only
// reads; the cache is the one fetch-rules writes.
func Source(ctx context.Context, req SourceRequest, stderr io.Writer) (dir, sha string, err error) {
	var paths []string
	optional := map[string]bool{}
	for _, s := range req.Stacks {
		paths = append(paths, "stacks/"+s)
		optional["stacks/"+s] = true
	}
	if req.Core {
		paths = append(paths, "core")
	}
	return locatePaths(ctx, origin{root: req.Root, repo: req.Repo, ref: req.Ref}, paths, optional, stderr)
}

// origin is where the playbook comes from: repo at ref, as the project at root names it.
type origin struct {
	root, repo, ref string
}

// locatePaths is locate without a request, for the given playbook paths; a path in optional may
// be absent.
func locatePaths(ctx context.Context, from origin, paths []string, optional map[string]bool, stderr io.Writer) (string, string, error) {
	root, repo, ref := from.root, from.repo, from.ref
	if checkout := os.Getenv("BUENZLI_CHECKOUT"); checkout != "" {
		var have []string
		for _, p := range paths {
			if !optional[p] || fileio.IsDir(filepath.Join(checkout, p)) {
				have = append(have, p)
			}
		}
		paths = have
		sha, err := localCheckout(ctx, checkout, ref, paths, "BUENZLI_CHECKOUT", "")
		if err != nil {
			return "", "", err
		}
		for _, p := range paths {
			if !fileio.IsDir(filepath.Join(checkout, p)) {
				return "", "", errf("%s/ not found in BUENZLI_CHECKOUT=%s", p, checkout)
			}
		}
		return checkout, sha, nil
	}
	repo = resolveRepo(root, repo)
	sha, err := resolveRef(ctx, repo, ref, stderr)
	if err != nil {
		return "", "", err
	}
	dest, err := fetch(ctx, repo, sha, paths, optional)
	return dest, sha, err
}
