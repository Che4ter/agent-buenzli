package fetchrules

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/gitrun/gitruntest"
)

// gitEnvForTest gives git an identity and no user or system config; the tests use local repos only.
func gitEnvForTest(t *testing.T) {
	t.Helper()
	for k, v := range map[string]string{
		"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.invalid",
		"GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.invalid",
		"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_SYSTEM": os.DevNull,
	} {
		t.Setenv(k, v)
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
}

func mustGit(t testing.TB, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// tinyRepo is a one-commit playbook with a core/ folder; it returns the repo and the commit sha.
func tinyRepo(t *testing.T) (string, string) {
	t.Helper()
	return committed(t, map[string]string{"core/a.md": "x\n"}, "")
}

func cacheEnv(t *testing.T) string {
	t.Helper()
	cache := filepath.Join(t.TempDir(), "cache")
	t.Setenv("XDG_CACHE_HOME", cache)
	return cache
}

func TestTheStampExistsBeforeTheFolderIsMovedIntoPlace(t *testing.T) {
	gitEnvForTest(t)
	cacheEnv(t)
	repo, sha := tinyRepo(t)
	var seen []bool
	f := fetcher{rename: func(src, dst string) error {
		_, err := os.Stat(stampPath(filepath.Dir(dst), "core"))
		seen = append(seen, err == nil)
		return os.Rename(src, dst)
	}}
	dest, err := f.fetch(context.Background(), repo, sha, []string{"core"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(seen) != 1 || !seen[0] {
		t.Errorf("a folder must never be visible without its stamp: %v", seen)
	}
	if ok, err := cacheOK(context.Background(), dest, "core"); !ok || err != nil {
		t.Errorf("cacheOK = %v, %v", ok, err)
	}
}

func TestAWinnerWithWrongContentIsAnErrorNotACacheHit(t *testing.T) {
	gitEnvForTest(t)
	cacheEnv(t)
	repo, sha := tinyRepo(t)
	f := fetcher{rename: func(src, dst string) error { // the other process "wins" with other content
		if err := os.MkdirAll(dst, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, "a.md"), []byte("tampered\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return &os.LinkError{Op: "rename", Old: src, New: dst, Err: errNotEmpty}
	}}
	_, err := f.fetch(context.Background(), repo, sha, []string{"core"}, nil)
	var e *Error
	if err == nil || !asError(err, &e) || !strings.Contains(err.Error(), "does not match the tree") {
		t.Errorf("got %v", err)
	}
}

func TestALostRenameRaceUsesTheWinnersDirectory(t *testing.T) {
	gitEnvForTest(t)
	cache := cacheEnv(t)
	repo, sha := tinyRepo(t)
	f := fetcher{rename: func(src, dst string) error { // the other process wins with the same content
		if err := os.MkdirAll(dst, 0o755); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(src, "a.md"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, "a.md"), data, 0o644); err != nil {
			t.Fatal(err)
		}
		return &os.LinkError{Op: "rename", Old: src, New: dst, Err: errNotEmpty}
	}}
	dest, err := f.fetch(context.Background(), repo, sha, []string{"core"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !fileio.IsDir(filepath.Join(dest, "core")) || !strings.HasPrefix(dest, cache) {
		t.Errorf("dest %s", dest)
	}
}

func TestConcurrentFetchesOfOneShaBothEndWithAValidCache(t *testing.T) {
	gitEnvForTest(t)
	cacheEnv(t)
	repo, sha := tinyRepo(t)
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = fetch(context.Background(), repo, sha, []string{"core"}, nil)
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("run %d: %v", i, err)
		}
	}
	if ok, err := cacheOK(context.Background(), filepath.Join(testCacheRoot(t), sha), "core"); !ok || err != nil {
		t.Errorf("cacheOK = %v, %v", ok, err)
	}
}

func TestConcurrentWritersLeaveOneCompleteFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rules", "x.md")
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := writeFile(path, strings.Repeat("a", 4096)+"\n"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	data, err := os.ReadFile(path)
	if err != nil || len(data) != 4097 {
		t.Errorf("read %d bytes, %v", len(data), err)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("temp files left behind: %v", entries)
	}
}

func TestACacheWithoutAValidStampIsNotComplete(t *testing.T) {
	gitEnvForTest(t)
	cacheEnv(t)
	repo, sha := tinyRepo(t)
	dest, err := fetch(context.Background(), repo, sha, []string{"core"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ok := func() bool {
		v, err := cacheOK(context.Background(), dest, "core")
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if !ok() {
		t.Fatal("a fresh cache must be complete")
	}
	if err := os.WriteFile(filepath.Join(dest, "core", "a.md"), []byte("planted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ok() {
		t.Error("an edited file must fail the stamp")
	}
	// a fetch replaces the edited folder
	if _, err := fetch(context.Background(), repo, sha, []string{"core"}, nil); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dest, "core", "a.md")); string(data) != "x\n" || !ok() {
		t.Errorf("edited cache not replaced: %q", data)
	}
	for _, stamp := range []string{"not-a-sha\n", "", strings.Repeat("g", 40) + "\n", strings.Repeat("0", 40) + "\n"} {
		t.Run(fmt.Sprintf("%q", stamp), func(t *testing.T) {
			if err := os.WriteFile(stampPath(dest, "core"), []byte(stamp), 0o644); err != nil {
				t.Fatal(err)
			}
			if ok() {
				t.Errorf("stamp %q accepted", stamp)
			}
		})
	}
	if err := os.Remove(stampPath(dest, "core")); err != nil {
		t.Fatal(err)
	}
	if ok() {
		t.Error("a folder without a stamp is not complete")
	}
}

func TestAnUnreachableRepoWithAnEditedCacheIsAnError(t *testing.T) {
	gitEnvForTest(t)
	cacheEnv(t)
	repo, sha := tinyRepo(t)
	dest, err := fetch(context.Background(), repo, sha, []string{"core"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "core", "a.md"), []byte("planted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := fetch(context.Background(), filepath.Join(t.TempDir(), "gone"), sha, []string{"core"}, nil); err == nil {
		t.Error("an edited cache must not be served when the repo is unreachable")
	}
}

func TestResolveRepo(t *testing.T) {
	root := filepath.Join(string(filepath.Separator), "proj", "x")
	for repo, want := range map[string]string{
		"file:///a/b":              "file:///a/b",
		"git@github.com:org/r.git": "git@github.com:org/r.git",
		"../pb":                    filepath.Join(string(filepath.Separator), "proj", "pb"),
		"sub/pb":                   filepath.Join(root, "sub", "pb"),
		"/abs/pb":                  "/abs/pb",
		"https://example.invalid":  "https://example.invalid",
	} {
		t.Run(repo, func(t *testing.T) {
			if got := resolveRepo(root, repo); got != want {
				t.Errorf("resolveRepo(%q) = %q, want %q", repo, got, want)
			}
		})
	}
}

func archive(t *testing.T, headers ...tar.Header) io.Reader {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, h := range headers {
		h := h
		h.Format = tar.FormatPAX
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			if _, err := tw.Write(bytes.Repeat([]byte("x"), int(h.Size))); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf
}

func TestTarFilterRefusals(t *testing.T) {
	for _, c := range []struct {
		name string
		h    []tar.Header
		want string
	}{
		{"parent traversal", []tar.Header{{Name: "../evil.md", Typeflag: tar.TypeReg, Mode: 0o644}}, "outside the destination"},
		{"nested traversal", []tar.Header{{Name: "a/../../evil.md", Typeflag: tar.TypeReg, Mode: 0o644}}, "outside the destination"},
		{"absolute symlink", []tar.Header{{Name: "l", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}}, "is a link to an absolute path"},
		{"symlink out", []tar.Header{{Name: "d/l", Typeflag: tar.TypeSymlink, Linkname: "../../x"}}, "would link to"},
		{"absolute hardlink", []tar.Header{{Name: "h", Typeflag: tar.TypeLink, Linkname: "/etc/passwd"}}, "is a link to an absolute path"},
		{"hardlink out", []tar.Header{{Name: "h", Typeflag: tar.TypeLink, Linkname: "../x"}}, "would link to"},
		{"fifo", []tar.Header{{Name: "f", Typeflag: tar.TypeFifo, Mode: 0o644}}, "is a special file"},
		{"char device", []tar.Header{{Name: "c", Typeflag: tar.TypeChar, Mode: 0o644}}, "is a special file"},
		{"write through a link", []tar.Header{
			{Name: "d", Typeflag: tar.TypeSymlink, Linkname: "."},
			{Name: "d/../../x", Typeflag: tar.TypeReg, Mode: 0o644},
		}, "outside the destination"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dest := filepath.Join(t.TempDir(), "out")
			err := extractTar(archive(t, c.h...), dest)
			if err == nil || !strings.Contains(err.Error(), c.want) || errkind.Of(err) != errkind.Refused {
				t.Errorf("%s: got %v, want %s", c.name, err, c.want)
			}
			if _, err := os.Lstat(filepath.Join(filepath.Dir(dest), "evil.md")); err == nil {
				t.Errorf("%s: wrote outside the destination", c.name)
			}
		})
	}
}

func TestTarFilterMessages(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "out")
	err := extractTar(archive(t, tar.Header{Name: "l", Typeflag: tar.TypeSymlink, Linkname: "/etc/x"}), dest)
	if err == nil || err.Error() != `archive member "l" is a link to an absolute path` {
		t.Errorf("got %v", err)
	}
	err = extractTar(archive(t, tar.Header{Name: "f", Typeflag: tar.TypeFifo, Mode: 0o644}), dest)
	if err == nil || err.Error() != `archive member "f" is a special file` {
		t.Errorf("got %v", err)
	}
}

func TestTarFilterModesAndLinks(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "out")
	err := extractTar(archive(t,
		tar.Header{Name: "pax", Typeflag: tar.TypeXGlobalHeader, PAXRecords: map[string]string{"comment": "0123"}},
		tar.Header{Name: "dir/", Typeflag: tar.TypeDir, Mode: 0o777},
		tar.Header{Name: "dir/plain", Typeflag: tar.TypeReg, Mode: 0o666 | 0o4000, Size: 3},
		tar.Header{Name: "dir/tool", Typeflag: tar.TypeReg, Mode: 0o775 | 0o2000, Size: 3},
		tar.Header{Name: "dir/ro", Typeflag: tar.TypeReg, Mode: 0o444, Size: 3},
		tar.Header{Name: "dir/grpx", Typeflag: tar.TypeReg, Mode: 0o010, Size: 3},
		tar.Header{Name: "dir/ok", Typeflag: tar.TypeSymlink, Linkname: "plain"},
		tar.Header{Name: "/rooted", Typeflag: tar.TypeReg, Mode: 0o644, Size: 1},
	), dest)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]os.FileMode{
		"dir/plain": 0o644, // set-id and group/other write bits cleared
		"dir/tool":  0o755,
		"dir/ro":    0o644, // the owner can always read and write
		"dir/grpx":  0o600, // not user-executable: no executable bit at all
		"rooted":    0o644, // a leading slash is stripped
	} {
		t.Run(name, func(t *testing.T) {
			fi, err := os.Lstat(filepath.Join(dest, name))
			if err != nil {
				t.Fatal(err)
			}
			// Windows has no POSIX file modes (a file reports 0666 whatever the archive says): only the modes are not checked there
			if runtime.GOOS != "windows" && (fi.Mode().Perm() != want || fi.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0) {
				t.Errorf("%s: mode %v, want %v", name, fi.Mode(), want)
			}
		})
	}
	if target, err := os.Readlink(filepath.Join(dest, "dir/ok")); err != nil || target != "plain" {
		t.Errorf("symlink: %q, %v", target, err)
	}
}

func TestTarFilterDoesNotFollowAnExistingLink(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "out")
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dest, "f")); err != nil {
		t.Fatal(err)
	}
	err := extractTar(archive(t, tar.Header{Name: "f", Typeflag: tar.TypeReg, Mode: 0o644, Size: 2}), dest)
	if err == nil {
		t.Error("a member whose target is a link out of the destination must stop the run")
	}
	if data, _ := os.ReadFile(outside); string(data) != "keep\n" {
		t.Errorf("written through a link: %q", data)
	}
}

// TestTarFilterLinkLoop: a symlink loop in the archive resolves through fileio.Lenient, the one
// resolver; a member below the loop
// stops the run and nothing is written outside the destination.
func TestTarFilterLinkLoop(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need a privilege on Windows")
	}
	dest := filepath.Join(fileio.Real(t.TempDir()), "out")
	err := extractTar(archive(t,
		tar.Header{Name: "a", Typeflag: tar.TypeSymlink, Linkname: "b"},
		tar.Header{Name: "b", Typeflag: tar.TypeSymlink, Linkname: "a"},
		tar.Header{Name: "a/x", Typeflag: tar.TypeReg, Mode: 0o644, Size: 2},
	), dest)
	if err == nil {
		t.Fatal("a member below a link loop must stop the run")
	}
	if got, want := fileio.Lenient(filepath.Join(dest, "a", "x")), filepath.Join(fileio.Lenient(dest), "a", "x"); got != want {
		t.Fatalf("the loop resolves to %q, want the cleaned path %q", got, want)
	}
	entries, _ := os.ReadDir(filepath.Dir(dest))
	if len(entries) != 1 {
		t.Fatalf("written outside the destination: %v", entries)
	}
}

// TestTarFilterSubfolderLinkedOutside: a destination whose subfolder is a symlink to a folder
// outside it. Every member that would land below the link, or link to a file there, stops the run
// with the filter's message, and nothing is written outside. The lexical checks give the message;
// the os.Root under them must not change it.
func TestTarFilterSubfolderLinkedOutside(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need a privilege on Windows")
	}
	for _, c := range []struct {
		name string
		h    tar.Header
		want func(outside string) string
	}{
		{"file below the link", tar.Header{Name: "rules/x.md", Typeflag: tar.TypeReg, Mode: 0o644, Size: 2},
			func(o string) string {
				return fmt.Sprintf("archive member %q would be extracted to %q, which is outside the destination", "rules/x.md", filepath.Join(o, "x.md"))
			}},
		{"folder below the link", tar.Header{Name: "rules/sub/", Typeflag: tar.TypeDir, Mode: 0o755},
			func(o string) string {
				return fmt.Sprintf("archive member %q would be extracted to %q, which is outside the destination", "rules/sub", filepath.Join(o, "sub"))
			}},
		{"symlink below the link", tar.Header{Name: "rules/l", Typeflag: tar.TypeSymlink, Linkname: "x.md"},
			func(o string) string {
				return fmt.Sprintf("archive member %q would be extracted to %q, which is outside the destination", "rules/l", filepath.Join(o, "l"))
			}},
		{"hardlink to a file below the link", tar.Header{Name: "h", Typeflag: tar.TypeLink, Linkname: "rules/keep.md"},
			func(o string) string {
				return fmt.Sprintf("archive member %q would link to %q, which is outside the destination", "h", filepath.Join(o, "keep.md"))
			}},
	} {
		t.Run(c.name, func(t *testing.T) {
			outside := fileio.Lenient(t.TempDir())
			if err := os.WriteFile(filepath.Join(outside, "keep.md"), []byte("keep\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			dest := filepath.Join(t.TempDir(), "out")
			if err := os.MkdirAll(dest, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(dest, "rules")); err != nil {
				t.Fatal(err)
			}
			err := extractTar(archive(t, c.h), dest)
			if want := c.want(outside); err == nil || err.Error() != want {
				t.Errorf("extractTar(%s) = %v, want %s", c.h.Name, err, want)
			}
			entries, err := os.ReadDir(outside)
			if err != nil || len(entries) != 1 || entries[0].Name() != "keep.md" {
				t.Errorf("extractTar(%s) wrote outside the destination: %v, %v", c.h.Name, entries, err)
			}
		})
	}
}

// TestExtractMemberRootHoldsWithoutTheChecks: extractMember called past the lexical checks (as a
// link swapped in after them would be) still writes nothing outside the destination: the os.Root
// under the checks refuses the write.
func TestExtractMemberRootHoldsWithoutTheChecks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need a privilege on Windows")
	}
	outside := fileio.Lenient(t.TempDir())
	dest := fileio.Lenient(t.TempDir())
	if err := os.Symlink(outside, filepath.Join(dest, "rules")); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	tr := tar.NewReader(archive(t, tar.Header{Name: "rules/x.md", Typeflag: tar.TypeReg, Mode: 0o644, Size: 2}))
	hdr, err := tr.Next()
	if err != nil {
		t.Fatal(err)
	}
	if err := extractMember(tr, hdr, root, filepath.Join("rules", "x.md"), dest); err == nil {
		t.Errorf("extractMember(rules/x.md) through a link out of the root = nil, want an error")
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Errorf("extractMember(rules/x.md) wrote outside the root: %v", entries)
	}
}

// TestRootErrorNamesTheTarget: an os.Root call names its root-relative path, so the classifiers
// (callNotDir, which on Windows stats the parent of the path it is given) would look at the wrong
// place; atTarget re-roots the error at the absolute target. Runs on every OS.
func TestRootErrorNamesTheTarget(t *testing.T) {
	dest := t.TempDir()
	if err := os.WriteFile(filepath.Join(dest, "a"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	rel := filepath.Join("a", "b")
	_, openErr := root.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if openErr == nil {
		t.Fatalf("root.OpenFile(%q) below a file = nil error", rel)
	}
	target := filepath.Join(dest, rel)
	got := atTarget(target, openErr)
	if diff := cmp.Diff([]string{target}, fileio.ErrPaths(got)); diff != "" {
		t.Errorf("fileio.ErrPaths(atTarget(%q, %v)) (-want +got):\n%s", target, openErr, diff)
	}
	if !errors.Is(got, errors.Unwrap(openErr)) {
		t.Errorf("atTarget(%q, %v) = %v, lost the errno", target, openErr, got)
	}
	if !fileio.IsNotDir(got, target) {
		t.Errorf("fileio.IsNotDir(atTarget(%q, %v)) = false, want true (a path below a file)", target, openErr)
	}
	if bare := syscall.ENOENT; atTarget(target, bare) != error(bare) {
		t.Errorf("atTarget(%q, ENOENT) changed an error without a path", target)
	}
}

func TestInside(t *testing.T) {
	base := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(base, "link")); err != nil {
		t.Fatal(err)
	}
	if err := inside(base, "ok/x.md"); err != nil {
		t.Errorf("inside: %v", err)
	}
	for _, rel := range []string{"link/x.md", "../x", "a/../../x"} {
		t.Run(rel, func(t *testing.T) {
			err := inside(base, rel)
			if err == nil || !strings.Contains(err.Error(), "resolves outside "+fileio.Lenient(base)) || !strings.HasPrefix(err.Error(), fmt.Sprintf("path %q", rel)) {
				t.Errorf("inside(%q): %v", rel, err)
			}
		})
	}
}

var errNotEmpty = syscall.ENOTEMPTY

func asError(err error, target **Error) bool { return errors.As(err, target) }

func TestCacheRootWithoutHOMEIsNotRelative(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("HOME", "")
	if got := testCacheRoot(t); strings.HasPrefix(got, "~") || !filepath.IsAbs(got) {
		t.Fatalf("cacheRoot = %q, want an absolute path from the account's home", got)
	}
}

func TestFetchLeavesOutAMissingOptionalPath(t *testing.T) {
	gitEnvForTest(t)
	cacheEnv(t)
	repo, sha := tinyRepo(t)
	dest, err := fetch(context.Background(), repo, sha, []string{"stacks/gone", "core"}, map[string]bool{"stacks/gone": true})
	if err != nil {
		t.Fatal(err)
	}
	if !fileio.IsDir(filepath.Join(dest, "core")) || fileio.IsDir(filepath.Join(dest, "stacks", "gone")) {
		t.Fatalf("dest %s", dest)
	}
	for path, want := range map[string]string{
		"stacks/gone": "stacks/gone/ does not exist at " + sha + " of " + repo + ": the pinned playbook has no such stack; raise `ref` in buenzli.toml to a release that has it",
		"gone":        "gone/ does not exist at " + sha + " of " + repo,
	} {
		if _, err := fetch(context.Background(), repo, sha, []string{path}, nil); err == nil || err.Error() != want {
			t.Errorf("fetch of the required path %q = %v, want %q", path, err, want)
		}
	}
}

// A git status that fails prints nothing; that is not a clean checkout, and no rule file is written
// under the commit sha.
func TestLocalCheckoutStatusFails(t *testing.T) {
	gitEnvForTest(t)
	pb, sha := playbook(t)
	putFile(t, filepath.Join(pb, "core", "rules", "core-input.md"), "# edited\n")
	putFile(t, filepath.Join(pb, ".git", "index"), "damaged")
	root := t.TempDir()
	putFile(t, filepath.Join(root, "buenzli.toml"), "stacks = [\"android\"]\nrepo = \""+filepath.ToSlash(pb)+"\"\nref = \""+sha+"\"\n")
	t.Setenv("BUENZLI_CHECKOUT", pb)
	var stdout, stderr bytes.Buffer
	code := Options{}.Main(t.Context(), []string{"--root", root}, &stdout, &stderr)
	want := "git status of BUENZLI_CHECKOUT=" + pb + " failed: "
	if code != 2 || !strings.Contains(stderr.String(), want) {
		t.Errorf("fetch-rules = %d, stderr %q, want 2 and %q", code, stderr.String(), want)
	}
	if _, err := os.Stat(filepath.Join(root, ".claude")); !os.IsNotExist(err) {
		t.Errorf("Stat(.claude) = %v, want nothing written", err)
	}
}

// Checking a local checkout does not write its index, which would take index.lock in a repository
// the user works in.
func TestLocalCheckoutLeavesIndexUntouched(t *testing.T) {
	gitEnvForTest(t)
	pb, sha := playbook(t)
	past := time.Now().Add(-time.Hour) // TIME-01: a file time, so that the index holds another one
	if err := os.Chtimes(filepath.Join(pb, "core", "rules", "core-input.md"), past, past); err != nil {
		t.Fatal(err)
	}
	index := func() string {
		data, err := os.ReadFile(filepath.Join(pb, ".git", "index"))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	before := index()
	got, err := localCheckout(t.Context(), pb, sha, []string{"core"}, "BUENZLI_CHECKOUT", "")
	if err != nil || got != sha {
		t.Fatalf("localCheckout() = %q, %v, want %q", got, err, sha)
	}
	if index() != before {
		t.Errorf("localCheckout() wrote the index of the checkout")
	}
}

// A stamp that cannot be renamed into place (a folder has its name) leaves no temp file behind.
func TestAFailedStampWriteLeavesNoTempFile(t *testing.T) {
	dest := t.TempDir()
	if err := os.MkdirAll(filepath.Join(stampPath(dest, "core"), "taken"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeStamp(dest, "core", strings.Repeat("0", 40)); err == nil {
		t.Fatal("writeStamp over a folder: no error")
	}
	entries, err := os.ReadDir(filepath.Dir(stampPath(dest, "core")))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("stamp folder holds %v, want only the folder in the way", entries)
	}
}

func testCacheRoot(t *testing.T) string {
	t.Helper()
	dir, err := cacheRoot()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// A relative HOME stands for "no home known": the cache never lands below the working folder.
func TestNoHome(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("HOME", "rel")
	_, err := fetch(t.Context(), "unused", strings.Repeat("0", 40), []string{"core"}, nil)
	if err == nil || !strings.Contains(err.Error(), "XDG_CACHE_HOME") {
		t.Errorf("fetch = %v, want an error naming XDG_CACHE_HOME", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Errorf("working folder = %v, %v, want empty", entries, err)
	}
}

// TestFetchKeepsLineEndings: `git archive` writes the files as a checkout would, so the user's
// settings, and on Windows the system's autocrlf, turn LF into CRLF, and the tree check then refuses them.
func TestFetchKeepsLineEndings(t *testing.T) {
	for _, tc := range []struct{ name, attributes, config string }{
		{"core.autocrlf", "", "[core]\n\tautocrlf = true\n"},
		{"core.eol with text=auto", "* text=auto\n", "[core]\n\teol = crlf\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gitEnvForTest(t)
			cacheEnv(t)
			files := map[string]string{"core/a.md": "x\ny\n"}
			if tc.attributes != "" {
				files[".gitattributes"] = tc.attributes
			}
			repo, sha := committed(t, files, "")
			settings := filepath.Join(t.TempDir(), "gitconfig")
			if err := os.WriteFile(settings, []byte(tc.config), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("GIT_CONFIG_SYSTEM", settings)
			dest, err := fetcher{}.fetch(t.Context(), repo, sha, []string{"core"}, nil)
			if err != nil {
				t.Fatalf("fetch = %v, want the folder", err)
			}
			if got, err := os.ReadFile(filepath.Join(dest, "core", "a.md")); err != nil || string(got) != "x\ny\n" {
				t.Errorf("core/a.md = %q, %v, want %q", got, err, "x\ny\n")
			}
		})
	}
}

// A hook of the user is for the user's repositories: the calls in the cache clone run none, however
// the hook is set, up to the hash of the files.
func TestFetchRunsNoHookOfTheUser(t *testing.T) {
	const script = "#!/bin/sh\necho \"$0 $1\" >> '%s'\n"
	events := []string{"reference-transaction", "post-index-change"}
	hooksIn := func(t *testing.T, dir, marker string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		for _, event := range events {
			if err := os.WriteFile(filepath.Join(dir, event), fmt.Appendf(nil, script, marker), 0o700); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, set := range map[string]func(t *testing.T, dir, marker string){
		"a hooks folder": func(t *testing.T, dir, marker string) {
			hooksIn(t, filepath.Join(dir, "hooks"), marker)
			mustGit(t, dir, "config", "--global", "core.hooksPath", filepath.ToSlash(filepath.Join(dir, "hooks")))
		},
		"the template of new repositories": func(t *testing.T, dir, marker string) {
			hooksIn(t, filepath.Join(dir, "template", "hooks"), marker)
			mustGit(t, dir, "config", "--global", "init.templateDir", filepath.ToSlash(filepath.Join(dir, "template")))
		},
		"the configuration": func(t *testing.T, dir, marker string) {
			mustGit(t, dir, "config", "--global", "hook.g.command", "echo g >> '"+marker+"'; true")
			for _, event := range events {
				mustGit(t, dir, "config", "--global", "--add", "hook.g.event", event)
			}
		},
		"the environment, with a = in the name": func(t *testing.T, _, marker string) {
			t.Setenv("GIT_CONFIG_COUNT", "3")
			for i, kv := range [][2]string{{"hook.a=b.command", "echo e >> '" + marker + "'; true"}, {"hook.a=b.event", events[0]}, {"hook.a=b.event", events[1]}} {
				t.Setenv(fmt.Sprintf("GIT_CONFIG_KEY_%d", i), kv[0])
				t.Setenv(fmt.Sprintf("GIT_CONFIG_VALUE_%d", i), kv[1])
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			gitEnvForTest(t)
			repo, sha := tinyRepo(t)
			cacheEnv(t)
			dir := t.TempDir()
			t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(dir, "gitconfig"))
			marker := filepath.ToSlash(filepath.Join(dir, "ran"))
			set(t, dir, marker)
			control := filepath.Join(dir, "control")
			mustGit(t, dir, "init", "-q", control)
			mustGit(t, control, "add", "-A")
			mustGit(t, control, "commit", "-q", "--allow-empty", "-m", "c")
			if _, err := os.Stat(marker); err != nil {
				t.Fatalf("the control: no hook ran for a plain git: %v", err)
			}
			if err := os.Remove(marker); err != nil {
				t.Fatal(err)
			}
			if _, err := fetch(t.Context(), repo, sha, []string{"core"}, nil); err != nil {
				t.Fatal(err)
			}
			if ran, err := os.ReadFile(marker); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("hooks ran in the cache clone: %q (%v)", ran, err)
			}
		})
	}
}

// A project whose repository git cannot read (a linked worktree mounted into a container) has its
// rules fetched all the same.
func TestFetchInAProjectWithABrokenRepository(t *testing.T) {
	gitEnvForTest(t)
	repo, sha := tinyRepo(t)
	cacheEnv(t)
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, ".git"), []byte("gitdir: /no/such/folder\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(project)
	if _, err := fetch(t.Context(), repo, sha, []string{"core"}, nil); err != nil {
		t.Errorf("fetch = %v, want the folder", err)
	}
	for sub, want := range map[string]string{
		"ls-remote": "git ls-remote -- failed: fatal: ",
		"fetch":     "git fetch -- failed: git cannot read its configuration: ", // asks for hooks first
	} {
		var refused *Error
		if _, err := git(t.Context(), "", sub, "--", repo); !errors.As(err, &refused) || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("git %s = %v, want an *Error that starts with %q", sub, err, want)
		}
	}
}

// The readers start no hook in a repository that holds its objects; the commit beside them shows
// that the hooks of this test do start.
func TestReadersStartNoHook(t *testing.T) {
	gitEnvForTest(t)
	repo, sha := tinyRepo(t)
	gitruntest.NeedConfigHooks(t, repo)
	dir := t.TempDir()
	marker := filepath.Join(dir, "ran")
	mustGit(t, repo, "config", "hook.mark.command", "echo ran >> '"+filepath.ToSlash(marker)+"'; true")
	for _, event := range []string{ // githooks(5) of Git 2.98.0, without those of a server, git am and git p4
		"pre-commit", "pre-merge-commit", "prepare-commit-msg", "commit-msg", "post-commit", "pre-rebase", "post-checkout", "post-merge",
		"pre-push", "reference-transaction", "pre-auto-gc", "post-rewrite", "post-index-change",
	} {
		mustGit(t, repo, "config", "--add", "hook.mark.event", event)
	}
	ran := func(args ...string) bool {
		t.Helper()
		mustGit(t, repo, args...)
		return os.Remove(marker) == nil
	}
	if !ran("commit", "-q", "--allow-empty", "-m", "c") {
		t.Fatal("the control: no hook ran for a commit")
	}
	calls := map[string][]string{
		"archive":   {"archive", "--format=tar", "-o", filepath.Join(dir, "a.tar"), sha, "core"},
		"cat-file":  {"cat-file", "-e", sha + "^{commit}"},
		"ls-remote": {"ls-remote", "--", repo},
		"ls-tree":   {"ls-tree", "-d", "--name-only", sha, "core"},
		"rev-parse": {"rev-parse", sha + ":core"},
	}
	for name := range readers {
		if args, known := calls[name]; !known {
			t.Errorf("readers names %s, which this test does not call", name)
		} else if ran(args...) {
			t.Errorf("git %q started a hook", args)
		}
	}
}

// Git's own reason is told when it refuses a checkout that is one: another user owns it.
func TestLocalCheckoutNamesGitsReason(t *testing.T) {
	gitEnvForTest(t)
	pb, sha := playbook(t)
	t.Setenv("GIT_TEST_ASSUME_DIFFERENT_OWNER", "1")
	if _, err := localCheckout(t.Context(), pb, sha, []string{"core"}, "BUENZLI_CHECKOUT", ""); err == nil ||
		!strings.Contains(err.Error(), "safe.directory") || strings.Contains(err.Error(), "is not a git checkout") {
		t.Errorf("localCheckout of another user's folder = %v, want Git's message", err)
	}
	t.Setenv("GIT_TEST_ASSUME_DIFFERENT_OWNER", "")
	dir := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	if _, err := localCheckout(t.Context(), dir, sha, nil, "BUENZLI_CHECKOUT", ""); err == nil || !strings.Contains(err.Error(), "is not a git checkout") {
		t.Errorf("localCheckout of a plain folder = %v, want that it is no checkout", err)
	}
}

// A new file under a read folder is uncommitted text, also for a user who hides such files.
func TestLocalCheckoutSeesUntrackedFiles(t *testing.T) {
	gitEnvForTest(t)
	pb, sha := playbook(t)
	putFile(t, filepath.Join(pb, "core", "rules", "core-draft.md"), "# draft\n")
	mustGit(t, pb, "config", "status.showUntrackedFiles", "no")
	if _, err := localCheckout(t.Context(), pb, sha, []string{"core"}, "BUENZLI_CHECKOUT", ""); err == nil || !strings.Contains(err.Error(), "uncommitted changes") {
		t.Errorf("localCheckout with an untracked rule file = %v, want it refused", err)
	}
}

// What a user sets for repositories of their own does not stop the work in ours.
func TestFetchWithSettingsForOwnRepositories(t *testing.T) {
	for _, tc := range []struct{ name, config string }{
		{"no bare repository by its folder", "[safe]\n\tbareRepository = explicit\n"},
		{"SHA-256 for new repositories", "[init]\n\tdefaultObjectFormat = sha256\n"},
		{"line endings by attributes", "[core]\n\tattributesFile = %s\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, req := changelogRepo(t, "# Changelog\n")
			cacheEnv(t)
			t.Setenv("BUENZLI_CHECKOUT", "")
			dir := t.TempDir()
			attributes := filepath.Join(dir, "attributes")
			putFile(t, attributes, "* text eol=crlf\n")
			putFile(t, filepath.Join(dir, "gitconfig"), strings.Replace(tc.config, "%s", filepath.ToSlash(attributes), 1))
			t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(dir, "gitconfig"))
			if got, err := Changelog(t.Context(), req, io.Discard); err != nil || string(got) != "# Changelog\n" {
				t.Errorf("Changelog = %q, %v, want it", got, err)
			}
			repo, sha := playbook(t)
			t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(dir, "gitconfig"))
			if _, err := fetch(t.Context(), repo, sha, []string{"core"}, nil); err != nil {
				t.Errorf("fetch = %v, want the folder", err)
			}
		})
	}
}

// The message on a ref that is not there is the one a wrong `ref` in CI gives.
func TestMissingRefHidesTheLogin(t *testing.T) {
	repo, _ := playbook(t)
	config := filepath.Join(t.TempDir(), "gitconfig")
	putFile(t, config, "[url \""+filepath.ToSlash(repo)+"\"]\n\tinsteadOf = https://me:secret@example.invalid/r.git\n")
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	_, err := resolveRef(t.Context(), "https://me:secret@example.invalid/r.git", "v9.9.9", io.Discard)
	if err == nil || strings.Contains(err.Error(), "secret") || !strings.Contains(err.Error(), "example.invalid/r.git") {
		t.Errorf("error = %v, want the repository without its login", err)
	}
}

// The user and the password of a URL are in no message: it goes into the log of a CI run.
func TestShownRepo(t *testing.T) {
	// put together here: the export takes an address with a login for a real one
	const (
		ssh  = "ssh:" + "//"
		host = "example.invalid"
		at   = "@" + host
		aty  = "@" + "y.git"
	)
	for repo, want := range map[string]string{
		"https://bob:secret" + at + "/x.git":   "https://" + host + "/x.git",
		"https://token" + at + ":8443/x" + aty: "https://" + host + ":8443/x" + aty,
		"https://" + host + "/x" + aty:         "https://" + host + "/x" + aty,
		ssh + "git" + at + "/x.git":            ssh + host + "/x.git",
		"git@example.invalid:x.git":            "git@example.invalid:x.git",
		"/srv/play@book":                       "/srv/play@book",
	} {
		if got := ShownRepo(repo); got != want {
			t.Errorf("ShownRepo(%q) = %q, want %q", repo, got, want)
		}
	}
}
