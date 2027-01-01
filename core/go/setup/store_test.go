package setup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/hooklog"
)

func logTo(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", path)
	return path
}

func readLog(t *testing.T, path string) string {
	t.Helper()
	b, _ := os.ReadFile(path)
	return string(b)
}

func TestStoreDeclineDedupes(t *testing.T) {
	dir := t.TempDir()
	root := t.TempDir()
	if added, err := Decline(dir, "core.rtk", root, ""); !added || err != nil {
		t.Fatalf("first decline: %v %v", added, err)
	}
	before, _ := os.ReadFile(filepath.Join(dir, StoreFile))
	if added, err := Decline(dir, "core.rtk", root, ""); added || err != nil {
		t.Fatalf("repeat: %v %v", added, err)
	}
	after, _ := os.ReadFile(filepath.Join(dir, StoreFile))
	if string(before) != string(after) {
		t.Errorf("the file changed on a repeat")
	}
	if added, _ := Decline(dir, "core.rtk", "", ""); !added {
		t.Errorf("a machine decline is another key")
	}
	if got := loadDeclines(hooklog.Logger{}, dir); got.Len() != 2 || !got.Has("core.rtk", root) || got.Has("core.other", root) {
		t.Errorf("declines %+v", got)
	}
}

func TestStoreMachineDeclineCoversEveryRoot(t *testing.T) {
	dir := t.TempDir()
	if _, err := Decline(dir, "core.rtk", "", ""); err != nil {
		t.Fatal(err)
	}
	if !loadDeclines(hooklog.Logger{}, dir).Has("core.rtk", "/any/where") {
		t.Errorf("a decline without a root covers every root")
	}
}

func TestStoreRootSymlinkMatches(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "real")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("no symlinks:", err)
	}
	dir := t.TempDir()
	if _, err := Decline(dir, "core.a", link+string(filepath.Separator)+".", ""); err != nil {
		t.Fatal(err)
	}
	d := loadDeclines(hooklog.Logger{}, dir)
	for _, spelling := range []string{real, link, real + "/", filepath.Join(real, "..", "real")} {
		t.Run(fmt.Sprintf("%q", spelling), func(t *testing.T) {
			if !d.Has("core.a", spelling) {
				t.Errorf("spelling %q does not match", spelling)
			}
		})
	}
}

func TestStoreWindowsRootsFoldCase(t *testing.T) {
	if got, want := normRootFor("windows", `C:\Work\App`), strings.ToLower(filepath.Clean(`C:\Work\App`)); got != want {
		t.Errorf("got normRootFor(windows) %q, want %q", got, want)
	}
}

func TestStoreCorruptIsEmptyAndLogged(t *testing.T) {
	log := logTo(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, StoreFile), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if loadDeclines(hooklog.Logger{}, dir).Len() != 0 {
		t.Errorf("a corrupt file must read as empty")
	}
	if l := readLog(t, log); !strings.Contains(l, `"event":"setup_check"`) || !strings.Contains(l, StoreFile) {
		t.Errorf("not logged: %q", l)
	}
	if _, err := Decline(dir, "core.a", "", ""); err == nil {
		t.Errorf("decline must not overwrite a file it cannot read")
	}
	if n, err := Reset(dir); err != nil || n != 0 {
		t.Errorf("reset: %d %v", n, err)
	}
	if added, err := Decline(dir, "core.a", "", ""); !added || err != nil {
		t.Errorf("decline after reset: %v %v", added, err)
	}
}

func TestStoreFutureVersionIsEmpty(t *testing.T) {
	log := logTo(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, StoreFile), []byte(`{"version":2,"declined":[{"item":"core.a"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if loadDeclines(hooklog.Logger{}, dir).Has("core.a", "") {
		t.Errorf("a newer file must not be read")
	}
	if !strings.Contains(readLog(t, log), "setup_check") {
		t.Errorf("not logged")
	}
}

func TestStoreOversizeIsEmpty(t *testing.T) {
	logTo(t)
	dir := t.TempDir()
	pad := strings.Repeat(" ", MaxStoreBytes)
	if err := os.WriteFile(filepath.Join(dir, StoreFile), []byte(`{"version":1,"declined":[{"item":"core.a"}]}`+pad), 0o600); err != nil {
		t.Fatal(err)
	}
	if loadDeclines(hooklog.Logger{}, dir).Has("core.a", "") {
		t.Errorf("a file over the cap must read as empty")
	}
	exact := `{"version":1,"declined":[{"item":"core.a"}]}`
	exact += strings.Repeat(" ", MaxStoreBytes-len(exact))
	if err := os.WriteFile(filepath.Join(dir, StoreFile), []byte(exact), 0o600); err != nil {
		t.Fatal(err)
	}
	if !loadDeclines(hooklog.Logger{}, dir).Has("core.a", "") {
		t.Errorf("a file of exactly the cap must be read")
	}
}

func TestStoreMissingDirIsEmpty(t *testing.T) {
	if loadDeclines(hooklog.Logger{}, filepath.Join(t.TempDir(), "nope")).Len() != 0 || loadDeclines(hooklog.Logger{}, "").Len() != 0 {
		t.Errorf("missing data folder must read as empty")
	}
}

func TestStoreCreatesDataDir0700(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes")
	}
	dir := filepath.Join(t.TempDir(), "a", "data")
	if _, err := Decline(dir, "core.a", "", ""); err != nil {
		t.Fatal(err)
	}
	di, _ := os.Stat(dir)
	fi, _ := os.Stat(filepath.Join(dir, StoreFile))
	if di.Mode().Perm() != 0o700 || fi.Mode().Perm() != 0o600 {
		t.Errorf("modes %v %v", di.Mode().Perm(), fi.Mode().Perm())
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("a temp file was left: %v", entries)
	}
}

func TestStoreReset(t *testing.T) {
	dir := t.TempDir()
	if n, err := Reset(dir); n != 0 || err != nil {
		t.Errorf("reset of nothing: %d %v", n, err)
	}
	_, _ = Decline(dir, "core.a", "", "")
	_, _ = Decline(dir, "core.b", "", "")
	if n, err := Reset(dir); n != 2 || err != nil {
		t.Errorf("reset: %d %v", n, err)
	}
	if loadDeclines(hooklog.Logger{}, dir).Len() != 0 {
		t.Errorf("still declined")
	}
}

// Windows only (the go-windows CI job runs it): the spellings of one root match.
func TestStoreWindowsRootSpellingsMatch(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows paths")
	}
	dir := t.TempDir()
	if _, err := Decline(dir, "core.a", `C:\Work\App`, ""); err != nil {
		t.Fatal(err)
	}
	d := loadDeclines(hooklog.Logger{}, dir)
	for _, spelling := range []string{`C:\Work\App`, `c:\work\app`, `C:/Work/App`} {
		t.Run(fmt.Sprintf("%q", spelling), func(t *testing.T) {
			if !d.Has("core.a", spelling) {
				t.Errorf("spelling %q does not match", spelling)
			}
		})
	}
}

func TestFallbackStoreKeyAgreesWithDataStore(t *testing.T) {
	proj := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(proj, link); err != nil {
		t.Skip("no symlinks")
	}
	if added, err := DeclineFallback(proj, "core.a", proj, ""); !added || err != nil {
		t.Fatalf("DeclineFallback(%s, core.a, %s) = %v, %v; want true, nil", proj, proj, added, err)
	}
	if added, err := DeclineFallback(proj, "core.a", link+string(filepath.Separator)+".", ""); added || err != nil {
		t.Errorf("same key through a link must dedupe: %v %v", added, err)
	}
	if _, err := DeclineFallback(proj, "core.m", "", ""); err != nil {
		t.Fatal(err)
	}
	d := loadAllDeclines(hooklog.Logger{}, "", proj)
	if d.Len() != 2 || !d.Has("core.a", proj) || d.Has("core.a", t.TempDir()) || !d.Has("core.m", "") {
		t.Errorf("loadAllDeclines(fallback only) = %+v; want core.a at %s and the machine item core.m", d, proj)
	}
	data := t.TempDir()
	if _, err := Decline(data, "core.b", "", ""); err != nil {
		t.Fatal(err)
	}
	both := loadAllDeclines(hooklog.Logger{}, data, proj)
	if both.Len() != 3 || !both.Has("core.b", proj) || !both.Has("core.a", proj) {
		t.Errorf("both stores: %+v", both)
	}
}

func TestFallbackStoreFileSafety(t *testing.T) {
	proj := t.TempDir()
	if _, err := DeclineFallback(proj, "core.a", proj, ""); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(proj, ".claude", "buenzli-setup-declines")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(b), `{"id":"core.a","root":`) || !strings.Contains(string(b), `"at":"`) || !strings.HasSuffix(string(b), "\n") {
		t.Errorf("line shape: %q", b)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if perm := fi.Mode().Perm(); perm != 0o600 {
			t.Errorf("DeclineFallback file perm = %v, want 0600", perm)
		}
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Errorf("a temp file was left: %v", entries)
	}
	// A damaged line loses only itself; garbage reads as empty, not an error.
	if err := os.WriteFile(path, []byte("not json\n{\"id\":\"core.k\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if d := loadAllDeclines(hooklog.Logger{}, "", proj); d.Len() != 1 || !d.Has("core.k", "") {
		t.Errorf("damaged file: %+v", d)
	}
	// Over the cap: empty, logged, and a decline refuses to overwrite it.
	log := logTo(t)
	if err := os.WriteFile(path, []byte(strings.Repeat("x", MaxStoreBytes+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if n, logged := loadAllDeclines(hooklog.Logger{}, "", proj).Len(), readLog(t, log); n != 0 || !strings.Contains(logged, "decline file not readable") {
		t.Errorf("loadAllDeclines(oversize file) = %d declines, log %q; want 0 and \"decline file not readable\"", n, logged)
	}
	if _, err := DeclineFallback(proj, "core.a", "", ""); err == nil {
		t.Errorf("oversize file must not be overwritten by a decline")
	}
	if n, err := ResetFallback(proj, "", ""); err != nil || n != 0 {
		t.Errorf("reset of an unreadable file: %d %v", n, err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Errorf("reset left the unreadable file")
	}
}

func TestFallbackResetItem(t *testing.T) {
	proj := t.TempDir()
	other := t.TempDir()
	for _, d := range []struct{ id, root string }{{"core.a", proj}, {"core.a", other}, {"core.b", ""}} {
		if _, err := DeclineFallback(proj, d.id, d.root, ""); err != nil {
			t.Fatalf("DeclineFallback(%s, %s, %q) = %v", proj, d.id, d.root, err)
		}
	}
	if n, err := ResetFallback(proj, "core.a", proj); n != 1 || err != nil {
		t.Errorf("one root: %d %v", n, err)
	}
	if n, err := ResetFallback(proj, "core.a", ""); n != 1 || err != nil {
		t.Errorf("every root: %d %v", n, err)
	}
	if d := loadAllDeclines(hooklog.Logger{}, "", proj); d.Len() != 1 || !d.Has("core.b", "") {
		t.Errorf("left %+v", d)
	}
}

func TestStoreErrorKinds(t *testing.T) {
	big := strings.Repeat("x", MaxStoreBytes+1)
	for _, c := range []struct {
		name, file, text string
		want             errkind.Kind
	}{
		{"data store over the cap", StoreFile, big, errkind.TooLarge},
		{"data store of a newer version", StoreFile, `{"version": 2}`, errkind.Refused},
		{"data store not JSON", StoreFile, "{", errkind.Decode},
		{"project file over the cap", filepath.FromSlash(FallbackFile), big, errkind.TooLarge},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, c.file)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(c.text), 0o600); err != nil {
				t.Fatal(err)
			}
			log := logTo(t)
			var err, resetErr error
			logName := StoreFile
			if c.file == StoreFile {
				loadAllDeclines(hooklog.Logger{}, dir, "")
				_, err = Decline(dir, "core.a", "", "")
				_, resetErr = ResetItem(dir, "core.a", "")
			} else {
				logName = FallbackFile
				loadAllDeclines(hooklog.Logger{}, "", dir)
				_, err = DeclineFallback(dir, "core.a", "", "")
				_, resetErr = ResetFallback(dir, "core.a", "")
			}
			var unreadable *UnreadableError
			if !errors.As(resetErr, &unreadable) || unreadable.File != logName || errkind.Of(resetErr) != c.want {
				t.Errorf("reset of one item = %v, want an UnreadableError of %s with kind %q", resetErr, logName, c.want)
			}
			logged := readLog(t, log)
			if want := `"file":"` + logName + `"`; !strings.Contains(logged, want) {
				t.Errorf("log = %q, want %s", logged, want)
			}
			if got := errkind.Of(err); got != c.want {
				t.Errorf("errkind.Of(%v) = %q, want %q", err, got, c.want)
			}
			if want := `"error":"` + string(c.want) + `"`; !strings.Contains(logged, want) {
				t.Errorf("log = %q, want %s", logged, want)
			}
		})
	}
}

// A record with a minor version counts only while the plugin has that minor; one without counts
// always. Each is a key of its own, and a reset of the item forgets them all.
func TestDeclineForAMinor(t *testing.T) {
	root := t.TempDir()
	for _, store := range []struct {
		name    string
		decline func(dir, id, root, minor string) (bool, error)
		load    func(dir string) Declines
		reset   func(dir, id, root string) (int, error)
	}{
		{"data folder", Decline, func(dir string) Declines { return loadAllDeclines(hooklog.Logger{}, dir, "") }, ResetItem},
		{"project file", DeclineFallback, func(dir string) Declines { return loadAllDeclines(hooklog.Logger{}, "", dir) }, ResetFallback},
	} {
		t.Run(store.name, func(t *testing.T) {
			dir := t.TempDir()
			has := func(minor string) bool {
				d := store.load(dir)
				d.minor = minor
				return d.Has("core.a", root)
			}
			for _, want := range []bool{true, false} { // the repeat adds nothing
				if added, err := store.decline(dir, "core.a", root, "v0.8"); added != want || err != nil {
					t.Errorf("decline for v0.8 = %v, %v, want %v, nil", added, err, want)
				}
			}
			for minor, want := range map[string]bool{"v0.8": true, "v0.9": false, "": false} {
				if got := has(minor); got != want {
					t.Errorf("Has with a plugin of %q = %v, want %v", minor, got, want)
				}
			}
			if added, err := store.decline(dir, "core.a", root, ""); !added || err != nil {
				t.Errorf("decline without a minor = %v, %v, want true, nil", added, err)
			}
			if !has("v0.9") {
				t.Error("a record without a minor must count for every plugin")
			}
			if n, err := store.reset(dir, "core.a", root); n != 2 || err != nil {
				t.Errorf("reset = %d, %v, want 2, nil", n, err)
			}
		})
	}
}

// linked makes a repository with a linked worktree, as `git worktree add` leaves them.
func linked(t *testing.T) (main, worktree string) {
	t.Helper()
	main, worktree = t.TempDir(), t.TempDir()
	admin := filepath.Join(main, ".git", "worktrees", "w")
	if err := os.MkdirAll(admin, 0o755); err != nil {
		t.Fatal(err)
	}
	for path, text := range map[string]string{
		filepath.Join(admin, "commondir"): "../..\n",
		filepath.Join(worktree, ".git"):   "gitdir: " + admin + "\n",
	} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return main, worktree
}

// TestStoreDeclineHoldsForTheRepository: a no in one worktree counts in all of them, for the same
// folder, and is one record; a record that names the worktree, of an earlier version, too.
func TestStoreDeclineHoldsForTheRepository(t *testing.T) {
	main, worktree := linked(t)
	for _, tc := range []struct{ name, in, asked string }{
		{"no in the worktree", worktree, main},
		{"no in the main one", main, worktree},
		{"a folder below", filepath.Join(worktree, "backend"), filepath.Join(main, "backend")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := t.TempDir()
			if added, err := Decline(data, "core.a", tc.in, ""); !added || err != nil {
				t.Fatalf("Decline(%s) = %v, %v", tc.in, added, err)
			}
			d := loadDeclines(hooklog.Logger{}, data)
			if !d.Has("core.a", tc.asked) || !d.Has("core.a", tc.in) || d.Has("core.a", t.TempDir()) {
				t.Errorf("a no in %s: %+v, want it to hold in %s and in no other repository", tc.in, d, tc.asked)
			}
			if added, err := Decline(data, "core.a", tc.asked, ""); added || err != nil {
				t.Errorf("the same no in %s = %v, %v, want no second record", tc.asked, added, err)
			}
			if n, err := ResetItem(data, "core.a", tc.asked); n != 1 || err != nil {
				t.Errorf("ResetItem(%s) = %d, %v, want 1", tc.asked, n, err)
			}
		})
	}
	t.Run("a record of the worktree's path", func(t *testing.T) {
		data := t.TempDir()
		if err := write(data, document{Version: storeVersion, Declined: []record{{Item: "core.a", Root: worktree}}}); err != nil {
			t.Fatal(err)
		}
		if d := loadDeclines(hooklog.Logger{}, data); !d.Has("core.a", main) {
			t.Errorf("declines = %+v, want core.a declined in %s", d, main)
		}
	})
}

// TestFallbackOfTheMainWorktreeCounts: the project file of the main worktree is read in a linked one.
func TestFallbackOfTheMainWorktreeCounts(t *testing.T) {
	main, worktree := linked(t)
	if _, err := DeclineFallback(main, "core.a", main, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := DeclineFallback(worktree, "core.b", worktree, ""); err != nil {
		t.Fatal(err)
	}
	if d := loadAllDeclines(hooklog.Logger{}, "", worktree); d.Len() != 2 || !d.Has("core.a", worktree) || !d.Has("core.b", worktree) {
		t.Errorf("in the linked worktree: %+v, want core.a and core.b", d)
	}
	if d := loadAllDeclines(hooklog.Logger{}, "", main); d.Len() != 1 || !d.Has("core.a", main) {
		t.Errorf("in the main worktree: %+v, want its own core.a", d)
	}
}

// A no to a machine item given for one project folder holds in that project.
func TestMachineItemDeclinedForARoot(t *testing.T) {
	data, root, other := t.TempDir(), t.TempDir(), t.TempDir()
	if _, err := Decline(data, "core.m", root, ""); err != nil {
		t.Fatal(err)
	}
	o := Options{Detectors: map[string]Detector{"t.missing": missing}}
	e := env(items(it("core.m", "t.missing", map[string]any{"scope": "machine"})), data)
	if d := handled(t)(o.handle(t.Context(), event(root), e)); len(d.Context) != 0 {
		t.Errorf("the machine item shows in the project it is declined for: %q", d.Context)
	}
	if got := text(t, handled(t)(o.handle(t.Context(), event(other), e))); !strings.Contains(got, "core.m") {
		t.Errorf("the machine item is not shown in another project: %s", got)
	}
}

// What core.stacks finds can be declined under another name, so a reset of the item forgets that too.
func TestResetItemForgetsItsOtherName(t *testing.T) {
	data := t.TempDir()
	if _, err := Decline(data, stacksOff, "", ""); err != nil {
		t.Fatal(err)
	}
	if n, err := ResetItem(data, "core.stacks", ""); n != 1 || err != nil {
		t.Errorf("ResetItem(core.stacks) = %d, %v; want 1", n, err)
	}
	proj := t.TempDir()
	if _, err := DeclineFallback(proj, stacksOff, "", ""); err != nil {
		t.Fatal(err)
	}
	if n, err := ResetFallback(proj, "core.stacks", ""); n != 1 || err != nil {
		t.Errorf("ResetFallback(core.stacks) = %d, %v; want 1", n, err)
	}
}
