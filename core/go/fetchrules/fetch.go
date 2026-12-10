package fetchrules

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/internal/replace"
	"github.com/Che4ter/agent-buenzli/core/go/project"
	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
)

const (
	stampDir = ".stamps"
	repoName = "agent-buenzli"
)

var abbrevRe = regexp.MustCompile(`^[0-9a-fA-F]{7,39}$`)

// rename is os.rename of 0.4.0: a test replaces it to play the other process of a race.
var rename = os.Rename

// pyError is an exception 0.4.0 let escape: Main prints it as "unexpected <Name>: <Text>".
type pyError struct{ Name, Text string }

func (e *pyError) Error() string { return e.Name + ": " + e.Text }

// osFail is an OSError of 0.4.0 that was not caught (path2 is the second path of a rename).
func osFail(path, path2 string, err error) error {
	name, text, _ := pyExceptionText(&pyOSError{path: path, path2: path2, err: err})
	return &pyError{name, text}
}

// -- git ----------------------------------------------------------------------

// gitTimeout bounds one git call of fetch-rules (ls-remote, fetch, archive, ...): generous for a
// slow network, but a stall or a prompt (an SSH host key) never hangs a CI run forever (a variable
// for tests).
var gitTimeout = 10 * time.Minute

// runGit runs git with an argument list (never a shell), stdout and stderr captured: no child
// inherits the binary's stdout. At most gitTimeout, the whole process tree killed on a timeout
// (project.RunGitEnv); a timeout is an *Error naming the step. A git that cannot start is
// FileNotFoundError as in 0.4.0.
func runGit(dir string, env []string, args ...string) (stdout, stderr string, code int, err error) {
	out, errOut, code, runErr := project.RunGitEnv(context.Background(), dir, env, args, gitTimeout)
	switch {
	case runErr == nil:
		return string(out), string(errOut), code, nil
	case errors.Is(runErr, context.DeadlineExceeded):
		return "", "", -1, errf("git %s timed out after %s", gitStep(args), gitTimeout)
	case errors.Is(runErr, exec.ErrNotFound) || errors.Is(runErr, syscall.ENOENT):
		return "", "", -1, osFail("git", "", syscall.ENOENT)
	}
	return "", "", -1, osFail("git", "", runErr)
}

// gitStep is the subcommand of a git argument list (global options such as -C <dir> and -c
// <key=value> skipped), for the timeout message.
func gitStep(args []string) string {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-C" || a == "-c":
			i++
		case !strings.HasPrefix(a, "-"):
			return a
		}
	}
	return strings.Join(args, " ")
}

// gitEnv is the environment of git(): GIT_ALLOW_PROTOCOL is set to the allowed transports unless
// the caller set it (os.environ.setdefault, an empty value counts as set).
func gitEnv() []string {
	env := os.Environ()
	if _, set := os.LookupEnv("GIT_ALLOW_PROTOCOL"); !set {
		env = append(env, "GIT_ALLOW_PROTOCOL=file:git:ssh:http:https")
	}
	return env
}

// git is 0.4.0's git(): the trimmed stdout, or an Error naming the first two arguments.
func git(cwd string, args ...string) (string, error) {
	out, errOut, code, err := runGit(cwd, gitEnv(), args...)
	if err != nil {
		return "", err
	}
	if code != 0 {
		return "", errf("git %s failed: %s", strings.Join(args[:min(2, len(args))], " "), pyStrip(errOut))
	}
	return pyStrip(out), nil
}

// -- repo and ref ---------------------------------------------------------------

var schemeLikeRe = regexp.MustCompile(`^[^/]*:`)

// ResolveRepo: a relative local path is relative to base (fetch-rules: the project root); URLs and
// scp-style names stay.
func ResolveRepo(base, repo string) string { return resolveRepo(base, repo) }

// resolveRepo: a relative local path is relative to the project root; URLs and scp-style names stay.
func resolveRepo(root, repo string) string {
	if strings.Contains(repo, "://") || isAbs(repo) || schemeLikeRe.MatchString(repo) {
		return repo
	}
	return filepath.Join(root, repo)
}

// resolveRef resolves a tag, branch or full sha to a lowercase 40-hex commit sha.
func resolveRef(repo, ref string, stderr io.Writer) (string, error) {
	if hex40.MatchString(ref) {
		return strings.ToLower(ref), nil
	}
	names := []string{"refs/tags/" + ref + "^{}", "refs/tags/" + ref, "refs/heads/" + ref}
	out, err := git("", append([]string{"ls-remote", "--", repo}, names...)...)
	if err != nil {
		return "", err
	}
	byRef := map[string]string{}
	for _, line := range pycompat.SplitLines(out) {
		sha, name, ok := strings.Cut(line, "\t")
		if !ok || strings.Contains(name, "\t") {
			return "", &pyError{"ValueError", "not enough values to unpack (expected 2)"}
		}
		byRef[name] = sha
	}
	for _, name := range names {
		if sha, ok := byRef[name]; ok {
			if strings.HasPrefix(name, "refs/heads/") {
				fmt.Fprintf(stderr, "fetch-rules: warning: ref %s is a branch; the result moves with it. Pin a full sha or a tag so --check is reproducible.\n", pyReprStr(ref))
			}
			return strings.ToLower(sha), nil
		}
	}
	if abbrevRe.MatchString(ref) {
		return "", errf("ref %s is an abbreviated sha: use the full 40-character sha or a tag", pyReprStr(ref))
	}
	return "", errf("ref %s not found in %s", pyReprStr(ref), repo)
}

// neededPaths are the playbook folders to read; stacks/elixir never (its files are the mix task's).
func neededPaths(stacks []string, core bool) []string {
	var paths []string
	for _, s := range stacks {
		if s != "elixir" {
			paths = append(paths, "stacks/"+s)
		}
	}
	if core {
		paths = append(paths, "core")
	}
	return paths
}

// -- cache ----------------------------------------------------------------------

func cacheRoot() string {
	base := os.Getenv("XDG_CACHE_HOME")
	if base == "" {
		base = filepath.Join(project.HomeDir(), ".cache")
	}
	return filepath.Join(base, repoName)
}

func stampPath(dest, p string) string {
	return filepath.Join(dest, stampDir, strings.ReplaceAll(p, "/", "__"))
}

// treeShaOf is the git tree sha of the files under dest/p, computed with a throwaway index; ""
// when git cannot compute it.
func treeShaOf(dest, p string) (string, error) {
	tmp, err := os.MkdirTemp("", "fetch-rules-tree-")
	if err != nil {
		return "", osFail(os.TempDir(), "", err)
	}
	defer os.RemoveAll(tmp)
	gd := filepath.Join(tmp, "g.git")
	if _, err := git("", "init", "--bare", "-q", gd); err != nil {
		return "", err
	}
	env := append(os.Environ(), "GIT_INDEX_FILE="+filepath.Join(tmp, "index"), "GIT_DIR="+gd,
		"GIT_WORK_TREE="+dest, "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_SYSTEM="+os.DevNull)
	var tree string
	for _, args := range [][]string{{"-c", "core.autocrlf=false", "add", "-A", "-f", "--", p}, {"write-tree"}} {
		out, _, code, err := runGit(dest, env, args...)
		if err != nil {
			return "", err
		}
		if code != 0 {
			return "", nil
		}
		tree = pyStrip(out)
	}
	out, _, code, err := runGit(dest, env, "rev-parse", tree+":"+p)
	if err != nil {
		return "", err
	}
	if code != 0 {
		return "", nil
	}
	return pyStrip(out), nil
}

// cacheOK is true when dest/p is complete: its stamp holds the tree sha and the files hash to it.
// Stamps are re-hashed on every run.
func cacheOK(dest, p string) (bool, error) {
	data, err := fileio.Read(stampPath(dest, p), MaxReadBytes)
	if err != nil {
		return false, nil
	}
	if !utf8.Valid(data) {
		return false, &pyError{"UnicodeDecodeError", "'utf-8' codec can't decode " + (&pyDecodeError{data: data}).detail()}
	}
	stamped := pyStrip(string(data))
	if fi, err := os.Stat(filepath.Join(dest, p)); err != nil || !fi.IsDir() || !hex40.MatchString(stamped) {
		return false, nil
	}
	tree, err := treeShaOf(dest, p)
	return tree == stamped, err
}

func writeStamp(dest, p, tree string) error {
	sp := stampPath(dest, p)
	if err := os.MkdirAll(filepath.Dir(sp), 0o777); err != nil {
		return osFail(filepath.Dir(sp), "", err)
	}
	tmp := fmt.Sprintf("%s.%d.%s.tmp", sp, os.Getpid(), strconv.FormatUint(rand.Uint64(), 36)) // unique per call: two runs may share a pid in tests
	if err := os.WriteFile(tmp, []byte(tree+"\n"), 0o666); err != nil {
		return osFail(tmp, "", err)
	}
	if err := replace.File(tmp, sp); err != nil {
		return osFail(tmp, sp, err)
	}
	return nil
}

// removeStale removes a partial or edited cache folder (or a file or link in its place); a removal
// that fails is the error, naming the folder (GO-13: it was dropped and surfaced later as an
// unrelated rename failure).
func removeStale(target string) error {
	if err := os.RemoveAll(target); err != nil {
		return osFail(target, "", err)
	}
	if lexists(target) {
		if err := os.Remove(target); err != nil {
			return osFail(target, "", err)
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
func fetch(repo, sha string, paths []string, optional map[string]bool) (string, error) {
	dest := filepath.Join(cacheRoot(), sha)
	var missing []string
	for _, p := range paths {
		ok, err := cacheOK(dest, p)
		if err != nil {
			return "", err
		}
		if !ok {
			missing = append(missing, p)
		}
	}
	if len(missing) == 0 {
		return dest, nil
	}
	if err := os.MkdirAll(dest, 0o777); err != nil {
		return "", osFail(dest, "", err)
	}
	tmp, err := os.MkdirTemp(cacheRoot(), "tmp")
	if err != nil {
		return "", osFail(cacheRoot(), "", err)
	}
	defer os.RemoveAll(tmp)
	bare := filepath.Join(tmp, "repo.git")
	if _, err := git("", "init", "--bare", "-q", bare); err != nil {
		return "", err
	}
	if _, err := git(bare, "fetch", "-q", "--depth", "1", "--", repo, sha); err != nil {
		var e *Error
		if !errors.As(err, &e) {
			return "", err
		}
		// A server that refuses a fetch by sha: fetch every branch and tag, then find it.
		if _, err := git(bare, "fetch", "-q", "--", repo, "+refs/heads/*:refs/heads/*", "+refs/tags/*:refs/tags/*"); err != nil {
			return "", err
		}
	}
	if _, err := git(bare, "cat-file", "-e", sha+"^{commit}"); err != nil {
		var e *Error
		if !errors.As(err, &e) {
			return "", err
		}
		return "", errf("commit %s not found in %s", sha, repo)
	}
	var present []string
	for _, p := range missing {
		listed, err := git(bare, "ls-tree", "-d", "--name-only", sha, p)
		if err != nil {
			return "", err
		}
		if listed == "" {
			if optional[p] {
				continue
			}
			return "", errf("%s/ does not exist at %s of %s", p, sha, repo)
		}
		present = append(present, p)
	}
	missing = present
	if len(missing) == 0 {
		return dest, nil
	}
	trees := map[string]string{}
	for _, p := range missing {
		if trees[p], err = git(bare, "rev-parse", sha+":"+p); err != nil {
			return "", err
		}
	}
	archive := filepath.Join(tmp, "a.tar")
	if _, err := git(bare, append([]string{"archive", "--format=tar", "-o", archive, sha}, missing...)...); err != nil {
		return "", err
	}
	out := filepath.Join(tmp, "out")
	f, err := os.Open(archive)
	if err != nil {
		return "", osFail(archive, "", err)
	}
	err = extractTar(f, out)
	f.Close()
	if err != nil {
		return "", err
	}
	for _, p := range missing {
		if err := placeFolder(dest, out, p, sha, trees[p]); err != nil {
			return "", err
		}
	}
	return dest, nil
}

// placeFolder verifies and stamps out/p, then moves it into dest/p. The stamp comes before the
// rename: a concurrent run never sees a folder without its stamp (it would fetch it again), and one
// that sees the stamp without the folder treats it as missing.
func placeFolder(dest, out, p, sha, want string) error {
	got, err := treeShaOf(out, p)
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
		return osFail(filepath.Dir(target), "", err)
	}
	if lexists(target) {
		ok, err := cacheOK(dest, p)
		if err != nil {
			return err
		}
		if !ok { // partial or edited: replace it
			if err := removeStale(target); err != nil {
				return err
			}
		}
	}
	if !pycompat.IsDir(target) {
		src := filepath.Join(out, p)
		if err := rename(src, target); err != nil && !pycompat.IsDir(target) { // a concurrent run that won the race is fine
			return osFail(src, target, err)
		}
	}
	got, err = treeShaOf(dest, p) // also checks a directory a concurrent run put there
	if err != nil {
		return err
	}
	if got != want {
		return errf("cache %s does not match the tree of %s; remove it and rerun", target, sha)
	}
	return nil
}

// -- tar extraction, the `data` filter of Python's tarfile ---------------------------

// inside raises unless base/rel resolves to a path inside base.
func inside(base, rel string) error {
	base = project.Lenient(base)
	p := rel
	if !isAbs(rel) {
		p = filepath.Join(base, rel)
	}
	if !pycompat.Within(base, project.Lenient(p)) {
		return errf("path %s resolves outside %s", pyReprStr(rel), base)
	}
	return nil
}

func filterError(name, text string) error { return &pyError{name, text} }

// extractTar writes the archive under dest through the filter Python's tarfile calls `data`
// (extractall(filter="data")): a member that leaves dest, a link to an absolute path or out of dest
// and a special file stop the run; modes lose the group/other write bits and the set-id bits, and
// a file that is not user-executable loses every executable bit. On Windows the modes carry no
// permissions: a file is created with the default access and the mode arguments have no effect.
func extractTar(r io.Reader, dest string) error {
	if err := os.MkdirAll(dest, 0o777); err != nil {
		return osFail(dest, "", err)
	}
	destReal := project.Lenient(dest)
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return &pyError{"ReadError", err.Error()}
		}
		if hdr.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		orig := strings.TrimRight(hdr.Name, "/")
		name := strings.TrimLeft(orig, "/")
		if isAbs(name) {
			return filterError("AbsolutePathError", fmt.Sprintf("member %s has an absolute path", pyReprStr(orig)))
		}
		target := project.Lenient(filepath.Join(destReal, filepath.FromSlash(name)))
		if !pycompat.Within(destReal, target) {
			return filterError("OutsideDestinationError", fmt.Sprintf("%s would be extracted to %s, which is outside the destination", pyReprStr(orig), pyReprStr(target)))
		}
		switch hdr.Typeflag {
		case tar.TypeSymlink:
			if isAbs(hdr.Linkname) {
				return filterError("AbsoluteLinkError", fmt.Sprintf("%s is a link to an absolute path", pyReprStr(orig)))
			}
			linkTarget := project.Lenient(filepath.Join(destReal, filepath.FromSlash(path.Dir(name)), filepath.FromSlash(hdr.Linkname)))
			if !pycompat.Within(destReal, linkTarget) {
				return filterError("LinkOutsideDestinationError", fmt.Sprintf("%s would link to %s, which is outside the destination", pyReprStr(orig), pyReprStr(linkTarget)))
			}
		case tar.TypeLink:
			if isAbs(hdr.Linkname) {
				return filterError("AbsoluteLinkError", fmt.Sprintf("%s is a link to an absolute path", pyReprStr(orig)))
			}
			linkTarget := project.Lenient(filepath.Join(destReal, filepath.FromSlash(hdr.Linkname)))
			if !pycompat.Within(destReal, linkTarget) {
				return filterError("LinkOutsideDestinationError", fmt.Sprintf("%s would link to %s, which is outside the destination", pyReprStr(orig), pyReprStr(linkTarget)))
			}
		case tar.TypeReg, tar.TypeDir:
		default:
			return filterError("SpecialFileError", fmt.Sprintf("%s is a special file", pyReprStr(orig)))
		}
		if err := extractMember(tr, hdr, filepath.Join(destReal, filepath.FromSlash(name)), destReal); err != nil {
			return err
		}
	}
}

func extractMember(tr *tar.Reader, hdr *tar.Header, target, destReal string) error {
	if hdr.Typeflag == tar.TypeDir {
		if err := os.MkdirAll(target, 0o700); err != nil {
			return osFail(target, "", err)
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o777); err != nil {
		return osFail(filepath.Dir(target), "", err)
	}
	if lexists(target) {
		if fi, err := os.Lstat(target); err == nil && !fi.IsDir() {
			os.Remove(target) // never write through an existing link
		}
	}
	switch hdr.Typeflag {
	case tar.TypeSymlink:
		if err := os.Symlink(hdr.Linkname, target); err != nil {
			return osFail(target, "", err)
		}
	case tar.TypeLink:
		src := filepath.Join(destReal, filepath.FromSlash(hdr.Linkname))
		if err := os.Link(src, target); err != nil {
			return osFail(src, target, err)
		}
	default:
		mode := os.FileMode(hdr.Mode & 0o755)
		if mode&0o100 == 0 {
			mode &^= 0o111
		}
		mode |= 0o600
		f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return osFail(target, "", err)
		}
		_, err = io.Copy(f, tr)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			err = os.Chmod(target, mode)
		}
		if err != nil {
			return osFail(target, "", err)
		}
	}
	return nil
}

// -- local checkout -------------------------------------------------------------

// localCheckout validates a local playbook checkout (a clean work tree whose HEAD is ref) and
// returns its HEAD sha. label names it in messages: BUENZLI_CHECKOUT=<dir>, or the dependency checkout.
func localCheckout(checkout, ref string, paths []string, label, hint string) (string, error) {
	named := label + " " + checkout
	if label == "BUENZLI_CHECKOUT" {
		named = label + "=" + checkout
	}
	if !pycompat.IsDir(checkout) {
		return "", errf("%s is not a directory%s", named, hint)
	}
	g := func(args ...string) (string, int, error) {
		out, _, code, err := runGit("", nil, append([]string{"-C", checkout}, args...)...)
		return out, code, err
	}
	headOut, code, err := g("rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil {
		return "", err
	}
	if code != 0 {
		return "", errf("%s is not a git checkout; the header needs its commit sha", named)
	}
	head := pyStrip(headOut)
	wantOut, code, err := g("rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil {
		return "", err
	}
	if code != 0 || pyStrip(wantOut) != head {
		return "", errf("ref %s does not match HEAD (%s) of %s: check out the configured ref there", pyReprStr(ref), head[:min(12, len(head))], named)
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
		status, _, err := g(append([]string{"status", "--porcelain", "--ignored", "--"}, read...)...)
		if err != nil {
			return "", err
		}
		for _, l := range pycompat.SplitLines(status) {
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

// locate returns the playbook dir and sha. mode is {checkout, sha} in Elixir mode, which ignores
// BUENZLI_CHECKOUT and the cache: the dependency checkout is the only source.
func locate(root string, cfg *Config, mode *[2]string, stderr io.Writer) (string, string, error) {
	paths := neededPaths(cfg.Stacks, cfg.Core)
	if mode != nil {
		sha, err := localCheckout(mode[0], mode[1], paths, "the dependency checkout", ": run `mix deps.get` (mix.lock pins the playbook there)")
		if err != nil {
			return "", "", err
		}
		for _, p := range paths {
			if !pycompat.IsDir(filepath.Join(mode[0], p)) {
				return "", "", errf("%s/ not found in the dependency checkout %s", p, mode[0])
			}
		}
		return mode[0], sha, nil
	}
	return locatePaths(root, cfg.Repo, cfg.Ref, paths, nil, stderr)
}

// Source returns the playbook folder and commit sha for repo at ref, holding stacks/<s> of every
// stack (stacks/elixir included) and, when core is set, core: the BUENZLI_CHECKOUT folder when that
// is set (its HEAD must be ref and the read folders clean, as for fetch-rules), else the fetch
// cache, fetching what is missing. A stack folder the playbook does not have at ref is left out
// (dir/stacks/<s> is then absent), core is required. It only reads; the cache is the one
// fetch-rules writes.
func Source(root, repo, ref string, stacks []string, core bool, stderr io.Writer) (dir, sha string, err error) {
	var paths []string
	optional := map[string]bool{}
	for _, s := range stacks {
		paths = append(paths, "stacks/"+s)
		optional["stacks/"+s] = true
	}
	if core {
		paths = append(paths, "core")
	}
	return locatePaths(root, repo, ref, paths, optional, stderr)
}

// locatePaths is locate outside Elixir mode, for the given playbook paths; a path in optional may
// be absent.
func locatePaths(root, repo, ref string, paths []string, optional map[string]bool, stderr io.Writer) (string, string, error) {
	if checkout := os.Getenv("BUENZLI_CHECKOUT"); checkout != "" {
		var have []string
		for _, p := range paths {
			if !optional[p] || pycompat.IsDir(filepath.Join(checkout, p)) {
				have = append(have, p)
			}
		}
		paths = have
		sha, err := localCheckout(checkout, ref, paths, "BUENZLI_CHECKOUT", "")
		if err != nil {
			return "", "", err
		}
		for _, p := range paths {
			if !pycompat.IsDir(filepath.Join(checkout, p)) {
				return "", "", errf("%s/ not found in BUENZLI_CHECKOUT=%s", p, checkout)
			}
		}
		return checkout, sha, nil
	}
	repo = resolveRepo(root, repo)
	sha, err := resolveRef(repo, ref, stderr)
	if err != nil {
		return "", "", err
	}
	dest, err := fetch(repo, sha, paths, optional)
	return dest, sha, err
}

// pyStrip is str.strip(): Unicode white space, plus U+001C..U+001F.
func pyStrip(s string) string {
	return strings.TrimFunc(s, pycompat.IsPySpace)
}
