package cli

import (
	"bytes"
	"cmp"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/refresh/refreshtest"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
)

func runSetup(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := Wiring{}.Main(t.Context(), append([]string{"setup"}, args...), strings.NewReader(""), &out, &errb)
	return code, out.String(), errb.String()
}

func TestCLIDeclineAndReset(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	root := t.TempDir()
	code, out, _ := runSetup(t, "decline", "core.a", "--root", root, "--data-dir", data)
	if code != 0 || out != "declined core.a for "+root+"\n" {
		t.Errorf("%d %q", code, out)
	}
	code, out, _ = runSetup(t, "decline", "core.b", "--data-dir", data)
	if code != 0 || out != "declined core.b on this machine\n" {
		t.Errorf("%d %q", code, out)
	}
	if _, err := os.Stat(filepath.Join(data, "setup-declines.json")); err != nil {
		t.Errorf("no store: %v", err)
	}
	code, out, _ = runSetup(t, "reset", "--data-dir", data)
	if code != 0 || out != "forgot 2 declined items\nremoved "+filepath.Join(data, "setup-declines.json")+"\n" {
		t.Errorf("%d %q", code, out)
	}
}

// The reset names each file it changed, and only those.
func TestCLIResetNamesTheFiles(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	proj := t.TempDir()
	store := filepath.Join(data, "setup-declines.json")
	fallback := filepath.Join(proj, ".claude", "buenzli-setup-declines")
	decline := func(args ...string) {
		t.Helper()
		if code, _, errb := runSetup(t, append([]string{"decline"}, args...)...); code != 0 {
			t.Fatalf("decline %q: %d %q", args, code, errb)
		}
	}
	both := []string{"--data-dir", data, "--project-dir", proj}
	decline("core.a", "--data-dir", data)
	decline("core.b", "--data-dir", data)
	if _, out, _ := runSetup(t, append([]string{"reset", "core.a"}, both...)...); out != "forgot 1 declined record of core.a\nchanged "+store+"\n" {
		t.Errorf("reset core.a = %q, want the store named", out)
	}
	if _, out, _ := runSetup(t, append([]string{"reset", "core.a"}, both...)...); out != "forgot 0 declined records of core.a\n" {
		t.Errorf("second reset core.a = %q, want no file named", out)
	}
	if err := os.MkdirAll(filepath.Dir(fallback), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fallback, bytes.Repeat([]byte("x"), setup.MaxStoreBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, out, _ := runSetup(t, append([]string{"reset"}, both...)...); out != "forgot 1 declined item\nremoved "+store+"\nremoved "+fallback+"\n" {
		t.Errorf("reset = %q, want both files named", out)
	}
}

// One record or item reads in the singular.
func TestCLIResetSingular(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	root := t.TempDir()
	if code, _, _ := runSetup(t, "decline", "core.a", "--root", root, "--data-dir", data); code != 0 {
		t.Fatal(code)
	}
	code, out, _ := runSetup(t, "reset", "core.a", "--data-dir", data)
	store := filepath.Join(data, "setup-declines.json")
	if code != 0 || out != "forgot 1 declined record of core.a\nchanged "+store+"\n" {
		t.Errorf("%d %q", code, out)
	}
	if code, _, _ := runSetup(t, "decline", "core.b", "--data-dir", data); code != 0 {
		t.Fatal(code)
	}
	code, out, _ = runSetup(t, "reset", "--data-dir", data)
	if code != 0 || out != "forgot 1 declined item\nremoved "+store+"\n" {
		t.Errorf("%d %q", code, out)
	}
}

func TestCLIDeclineRelativeRootRefused(t *testing.T) {
	data := t.TempDir()
	code, out, errb := runSetup(t, "decline", "core.a", "--root", "rel/dir", "--data-dir", data)
	if code != 2 || out != "" || !strings.Contains(errb, "absolute") {
		t.Errorf("%d %q %q", code, out, errb)
	}
	if _, err := os.Stat(filepath.Join(data, "setup-declines.json")); err == nil {
		t.Errorf("a refused decline wrote the store")
	}
}

func TestCLINoDataDirKeepsTheDeclineInTheProject(t *testing.T) {
	t.Setenv("CLAUDE_PLUGIN_DATA", "")
	t.Setenv("PLUGIN_DATA", "")
	proj := t.TempDir()
	code, out, errb := runSetup(t, "decline", "core.a", "--project-dir", proj)
	if code != 0 || errb != "" || !strings.Contains(out, "declined core.a in this project (kept in ") {
		t.Fatalf("Main(setup decline core.a --project-dir %s) = %d, %q, %q; want 0, \"declined core.a in this project (kept in …\", no stderr", proj, code, out, errb)
	}
	if _, err := os.Stat(filepath.Join(proj, ".claude", "buenzli-setup-declines")); err != nil {
		t.Errorf("no fallback file: %v", err)
	}
	code, out, _ = runSetup(t, "reset", "--project-dir", proj)
	want := "forgot 1 declined item\nremoved " + filepath.Join(proj, ".claude", "buenzli-setup-declines") + "\n"
	if code != 0 || out != want {
		t.Errorf("Main(setup reset --project-dir %s) = %d, %q; want 0, %q", proj, code, out, want)
	}
	if _, err := os.Stat(filepath.Join(proj, ".claude", "buenzli-setup-declines")); err == nil {
		t.Errorf("reset left the fallback file")
	}
}

func TestCLIDataDirFromHarnessEnv(t *testing.T) {
	data := t.TempDir()
	t.Setenv("CLAUDE_PLUGIN_DATA", "")
	t.Setenv("PLUGIN_DATA", data)
	if code, _, errb := runSetup(t, "decline", "core.a"); code != 0 {
		t.Errorf("%d %q", code, errb)
	}
	if _, err := os.Stat(filepath.Join(data, "setup-declines.json")); err != nil {
		t.Errorf("no store: %v", err)
	}
}

func TestCLIUsageErrors(t *testing.T) {
	data := t.TempDir()
	for _, args := range [][]string{{}, {"bogus"}, {"decline", "--data-dir", data}, {"decline", "Bad Id", "--data-dir", data},
		{"decline", "a.b", "c.d", "--data-dir", data}, {"decline", "core.a", "--root"}, {"reset", "--root", "/abs", "--data-dir", data}, {"reset", "a.b", "c.d", "--data-dir", data}, {"reset", "core.a", "--root", "rel", "--data-dir", data}} {
		t.Run(fmt.Sprint(args), func(t *testing.T) {
			if code, _, _ := runSetup(t, args...); code != 2 {
				t.Errorf("%v: exit %d", args, code)
			}
		})
	}
}

func storeText(t *testing.T, data string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(data, "setup-declines.json"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCLIResetOneItemKeepsOthers(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	root := t.TempDir()
	runSetup(t, "decline", "core.a", "--root", root, "--data-dir", data)
	runSetup(t, "decline", "core.b", "--root", root, "--data-dir", data)
	if code, _, errb := runSetup(t, "reset", "core.a", "--data-dir", data); code != 0 {
		t.Fatalf("%d %q", code, errb)
	}
	got := storeText(t, data)
	if strings.Contains(got, "core.a") || !strings.Contains(got, "core.b") {
		t.Errorf("store: %s", got)
	}
}

func TestCLIResetItemAndRootKeepsOtherRoot(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	r1, r2 := t.TempDir(), t.TempDir()
	runSetup(t, "decline", "core.a", "--root", r1, "--data-dir", data)
	runSetup(t, "decline", "core.a", "--root", r2, "--data-dir", data)
	if code, _, errb := runSetup(t, "reset", "core.a", "--root", r1, "--data-dir", data); code != 0 {
		t.Fatalf("%d %q", code, errb)
	}
	// Probe through the store's own writer: it normalises roots (links, Windows case folding), and
	// the file holds them JSON-escaped, so a raw path is not searched for. Declining a pair that is
	// there adds nothing; one that is gone is added.
	if added, err := setup.Decline(data, "core.a", r2, ""); err != nil || added {
		t.Errorf("r2 must still be declined: added=%v err=%v: %s", added, err, storeText(t, data))
	}
	if added, err := setup.Decline(data, "core.a", r1, ""); err != nil || !added {
		t.Errorf("r1 must be gone: added=%v err=%v: %s", added, err, storeText(t, data))
	}
}

func TestCLIResetRootAloneIsUsageError(t *testing.T) {
	data := t.TempDir()
	if code, _, _ := runSetup(t, "reset", "--root", t.TempDir(), "--data-dir", data); code != 2 {
		t.Errorf("exit %d", code)
	}
}

func TestCLIResetMissingRecordIsNoop(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	if code, _, errb := runSetup(t, "reset", "core.a", "--data-dir", data); code != 0 {
		t.Errorf("empty store: %d %q", code, errb)
	}
	runSetup(t, "decline", "core.b", "--data-dir", data)
	if code, _, errb := runSetup(t, "reset", "core.a", "--root", t.TempDir(), "--data-dir", data); code != 0 {
		t.Errorf("no record: %d %q", code, errb)
	}
	if !strings.Contains(storeText(t, data), "core.b") {
		t.Error("core.b lost")
	}
}

func TestCLIResetInPluginSessionClearsTheProjectFallback(t *testing.T) {
	proj := fileio.Real(t.TempDir()) // the message names the resolved folder
	t.Chdir(t.TempDir())             // outside any Git worktree, where BUENZLI_PROJECT_ROOT applies
	t.Setenv("BUENZLI_PROJECT_ROOT", proj)
	t.Setenv("CLAUDE_PLUGIN_DATA", "")
	t.Setenv("PLUGIN_DATA", "")
	if code, _, errb := runSetup(t, "decline", "core.a", "--project-dir", proj); code != 0 {
		t.Fatalf("decline: %d %q", code, errb)
	}
	fallback := filepath.Join(proj, ".claude", "buenzli-setup-declines")
	if _, err := os.Stat(fallback); err != nil {
		t.Fatalf("no fallback file: %v", err)
	}
	t.Setenv("CLAUDE_PLUGIN_DATA", t.TempDir())
	code, out, errb := runSetup(t, "reset")
	if code != 0 || errb != "" || out != "forgot 1 declined item\nremoved "+fallback+"\n" {
		t.Errorf("reset: %d %q %q", code, out, errb)
	}
	if _, err := os.Stat(fallback); err == nil {
		t.Errorf("reset in a plugin session left the fallback file")
	}
}

// TestCLIResetInALinkedWorktree: the project file of the main worktree counts there, so a reset clears
// it too, and names the folder of a file it cannot read.
func TestCLIResetInALinkedWorktree(t *testing.T) {
	main, worktree := t.TempDir(), t.TempDir()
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
	t.Chdir(worktree)
	t.Setenv("BUENZLI_PROJECT_ROOT", worktree)
	t.Setenv("CLAUDE_PLUGIN_DATA", "")
	t.Setenv("PLUGIN_DATA", "")
	for _, dir := range []string{main, worktree} {
		if _, err := setup.DeclineFallback(dir, "core.a", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	if code, out, errb := runSetup(t, "reset"); code != 0 || !strings.HasPrefix(out, "forgot 2 declined items\n") {
		t.Errorf("reset: %d %q %q, want both forgotten", code, out, errb)
	}
	damaged := filepath.Join(main, ".claude", "buenzli-setup-declines")
	if err := os.WriteFile(damaged, []byte(strings.Repeat("x", setup.MaxStoreBytes+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errb := runSetup(t, "reset", "core.a"); code != 2 || !strings.Contains(errb, filepath.Base(main)) {
		t.Errorf("reset core.a: %d %q, want 2 and the command for %s", code, errb, main)
	}
}

func TestResetWithoutDataDirSaysSo(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	t.Chdir(t.TempDir()) // outside any Git worktree, where BUENZLI_PROJECT_ROOT applies
	t.Setenv("BUENZLI_PROJECT_ROOT", t.TempDir())
	t.Setenv("CLAUDE_PLUGIN_DATA", "")
	t.Setenv("PLUGIN_DATA", "")
	if code, _, errb := runSetup(t, "decline", "core.a", "--data-dir", data); code != 0 {
		t.Fatalf("decline: %d %q", code, errb)
	}
	code, out, errb := runSetup(t, "reset")
	if code != 0 || out != "forgot 0 declined items\n" {
		t.Errorf("Main(setup reset) = %d, %q; want 0, \"forgot 0 declined items\\n\"", code, out)
	}
	if !strings.Contains(errb, "not touched") || !strings.Contains(errb, "--data-dir") {
		t.Errorf("Main(setup reset) stderr = %q, want it to say the plugin store was not touched and name --data-dir", errb)
	}
	code, _, errb = runSetup(t, "reset", "core.a")
	if code != 0 || !strings.Contains(errb, "not touched") || !strings.Contains(errb, "--data-dir") {
		t.Errorf("Main(setup reset core.a) = %d, %q; want 0 and the note on the plugin store", code, errb)
	}
	if _, _, errb := runSetup(t, "reset", "--data-dir", data); errb != "" {
		t.Errorf("Main(setup reset --data-dir %s) stderr = %q, want none", data, errb)
	}
}

// A reset with --project-dir alone is the command printed for a damaged project file: it says
// nothing about the plugin's store and, also where a data folder is known, leaves it as it is.
func TestResetOfTheProjectFileAloneHasNoDataStoreNote(t *testing.T) {
	for _, env := range []string{"", "CLAUDE_PLUGIN_DATA", "PLUGIN_DATA"} {
		t.Run("data folder from "+cmp.Or(env, "nowhere"), func(t *testing.T) {
			data := filepath.Join(t.TempDir(), "data")
			proj := t.TempDir()
			t.Setenv("CLAUDE_PLUGIN_DATA", "")
			t.Setenv("PLUGIN_DATA", "")
			if code, _, errb := runSetup(t, "decline", "core.a", "--data-dir", data); code != 0 {
				t.Fatalf("decline: %d %q", code, errb)
			}
			if code, _, errb := runSetup(t, "decline", "core.b", "--project-dir", proj); code != 0 {
				t.Fatalf("decline: %d %q", code, errb)
			}
			if env != "" {
				t.Setenv(env, data)
			}
			for _, args := range [][]string{{"reset", "core.b", "--project-dir", proj}, {"reset", "--project-dir", proj}} {
				if code, _, errb := runSetup(t, args...); code != 0 || errb != "" {
					t.Errorf("Main(setup %q) = %d, stderr %q; want 0 and none", args, code, errb)
				}
			}
			if code, out, _ := runSetup(t, "reset", "core.a", "--data-dir", data); code != 0 || !strings.HasPrefix(out, "forgot 1 declined record of core.a\n") {
				t.Errorf("the plugin store after the project resets: %d, %q; want its record of core.a still there", code, out)
			}
		})
	}
}

// --project-dir names the project file for a reset only: a decline goes to a known data folder.
func TestDeclineWithProjectDirUsesTheKnownDataFolder(t *testing.T) {
	data := t.TempDir()
	proj := t.TempDir()
	t.Setenv("CLAUDE_PLUGIN_DATA", data)
	t.Setenv("PLUGIN_DATA", "")
	if code, _, errb := runSetup(t, "decline", "core.a", "--project-dir", proj); code != 0 {
		t.Fatalf("decline: %d %q", code, errb)
	}
	if _, err := os.Stat(filepath.Join(data, setup.StoreFile)); err != nil {
		t.Errorf("no record in the data folder: %v", err)
	}
}

// shellWords is line split the way a POSIX shell splits it.
func shellWords(t *testing.T, line string) []string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "sh", "-c", "set -- "+line+"; printf '%s\\n' \"$@\"").Output()
	if err != nil {
		t.Fatalf("sh on %q: %v", line, err)
	}
	return strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
}

func TestDamagedStoreNamesWorkingCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the printed command is split with sh")
	}
	for _, c := range []struct {
		name, flag, otherFlag, file, verb string
		both                              bool // pass the healthy store's folder too
	}{
		{"data store, decline", "--data-dir", "--project-dir", "setup-declines.json", "decline", true},
		{"data store, reset of one item", "--data-dir", "--project-dir", "setup-declines.json", "reset", true},
		// a decline with --data-dir would not read the project file
		{"project file, decline", "--project-dir", "--data-dir", filepath.Join(".claude", "buenzli-setup-declines"), "decline", false},
		{"project file, reset of one item", "--project-dir", "--data-dir", filepath.Join(".claude", "buenzli-setup-declines"), "reset", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("CLAUDE_PLUGIN_DATA", "")
			t.Setenv("PLUGIN_DATA", "")
			t.Setenv("BUENZLI_PROJECT_ROOT", "")
			t.Chdir(t.TempDir()) // a reset without --project-dir takes the folder of the working directory
			dir := filepath.Join(t.TempDir(), "a folder's name")
			path := filepath.Join(dir, c.file)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			// over the cap: both stores refuse it (a damaged line of the project file is only skipped)
			if err := os.WriteFile(path, bytes.Repeat([]byte("x"), setup.MaxStoreBytes+1), 0o600); err != nil {
				t.Fatal(err)
			}
			args := []string{c.verb, "core.a", c.flag, dir}
			if c.both {
				args = append(args, c.otherFlag, t.TempDir())
			}
			code, _, errb := runSetup(t, args...)
			_, command, found := strings.Cut(strings.TrimSuffix(errb, "\n"), "run: ")
			if code != 2 || !found {
				t.Fatalf("Main(setup %q) = %d, %q; want 2 and a command after \"run: \"", args, code, errb)
			}
			words := shellWords(t, command)
			if len(words) != 5 || words[1] != "setup" || words[2] != "reset" || words[3] != c.flag {
				t.Fatalf("command %q split to %q, want <binary> setup reset %s <folder>", command, words, c.flag)
			}
			if code, _, errb := runSetup(t, words[2:]...); code != 0 {
				t.Fatalf("Main(setup %q) = %d, %q", words[2:], code, errb)
			}
			if code, _, errb := runSetup(t, "decline", "core.a", c.flag, dir); code != 0 {
				t.Errorf("decline after the printed command = %d, %q; want 0", code, errb)
			}
		})
	}
}

func TestResetSecondStoreFails(t *testing.T) {
	data := filepath.Join(t.TempDir(), "data")
	proj := t.TempDir()
	if code, _, errb := runSetup(t, "decline", "core.a", "--data-dir", data); code != 0 {
		t.Fatalf("decline: %d %q", code, errb)
	}
	path := filepath.Join(proj, ".claude", "buenzli-setup-declines")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Repeat([]byte("x"), setup.MaxStoreBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errb := runSetup(t, "reset", "core.a", "--data-dir", data, "--project-dir", proj)
	if want := "1 record already forgotten in the plugin data folder"; code != 2 || !strings.Contains(errb, want) {
		t.Errorf("Main(setup reset core.a, unreadable project file) = %d, %q; want 2 and %q", code, errb, want)
	}
}

func TestDeclineFor(t *testing.T) {
	data, root := t.TempDir(), t.TempDir()
	code, out, _ := runSetup(t, "decline", "core.a", "--root", root, "--for", "v0.8", "--data-dir", data)
	if want := "declined core.a for " + root + ", while the plugin is v0.8\n"; code != 0 || out != want {
		t.Errorf("decline --for v0.8 = %d, %q, want 0, %q", code, out, want)
	}
	store, err := os.ReadFile(filepath.Join(data, setup.StoreFile))
	if err != nil || !strings.Contains(string(store), `"for": "v0.8"`) {
		t.Errorf("store = %s, %v, want the minor version", store, err)
	}
	for name, args := range map[string][]string{
		"a full version": {"decline", "core.a", "--for", "v0.8.0"},
		"no v":           {"decline", "core.a", "--for", "0.8"},
		"a leading zero": {"decline", "core.a", "--for", "v0.08"},
		"a pre-release":  {"decline", "core.a", "--for", "v0.8-rc"},
		"with reset":     {"reset", "core.a", "--for", "v0.8"},
	} {
		t.Run(name, func(t *testing.T) {
			if code, _, errOut := runSetup(t, append(args, "--data-dir", data)...); code != 2 || !strings.Contains(errOut, "--for") {
				t.Errorf("setup %q = %d, %q, want 2 and a line on --for", args, code, errOut)
			}
		})
	}
}

func TestDeclineRefusesAnUnknownItem(t *testing.T) {
	w := Wiring{SetupDetectors: map[string]setup.Detector{"go.code_globs": nil}}
	for item, want := range map[string]int{"core.docs": 0, "core.stacks_off": 0, "go.code_globs": 0, "core.dosc": 2, "go.docs": 2} {
		t.Run(item, func(t *testing.T) {
			var out, errb bytes.Buffer
			args := []string{"setup", "decline", item, "--data-dir", t.TempDir()}
			if code := w.Main(t.Context(), args, strings.NewReader(""), &out, &errb); code != want {
				t.Errorf("Main(%q) = %d, stderr %q; want %d", args, code, errb.String(), want)
			}
		})
	}
}

// Without a data folder a no is kept in the project that --root names, in its main worktree, so that
// it holds in every worktree and nowhere else.
func TestDeclineWithoutDataFolderGoesToTheProjectOfTheRoot(t *testing.T) {
	t.Setenv("CLAUDE_PLUGIN_DATA", "")
	t.Setenv("PLUGIN_DATA", "")
	kept := filepath.FromSlash(setup.FallbackFile)
	main := refreshtest.Fixture(t)
	linked := filepath.Join(t.TempDir(), "second")
	refreshtest.Git(t, main, "worktree", "add", "-q", linked)
	for name, args := range map[string][]string{
		"root":        {"--root", main},
		"linked root": {"--root", linked},
		"project dir": {"--project-dir", linked},
	} {
		t.Run(name, func(t *testing.T) {
			here := t.TempDir()
			t.Chdir(here)
			code, out, errb := runSetup(t, append([]string{"decline", "core.a"}, args...)...)
			if code != 0 {
				t.Fatalf("Main(setup decline core.a %q) = %d, %q", args, code, errb)
			}
			if _, err := os.Stat(filepath.Join(main, kept)); err != nil {
				t.Errorf("the no is not in the main worktree: %v (stdout %q)", err, out)
			}
			for _, folder := range []string{here, linked} {
				if _, err := os.Stat(filepath.Join(folder, kept)); err == nil {
					t.Errorf("the no is kept in %s", folder)
				}
			}
			if err := os.Remove(filepath.Join(main, kept)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// A folder that is not there is a mistake in the command, not a project to make.
func TestDeclineForAMissingFolder(t *testing.T) {
	t.Setenv("CLAUDE_PLUGIN_DATA", "")
	t.Setenv("PLUGIN_DATA", "")
	missing := filepath.Join(t.TempDir(), "nowhere")
	if code, out, errb := runSetup(t, "decline", "core.a", "--root", missing); code != 2 || !strings.Contains(errb, "nowhere") {
		t.Errorf("Main(setup decline core.a --root %s) = %d, %q, %q; want 2 and the folder named", missing, code, out, errb)
	}
	if _, err := os.Stat(missing); err == nil {
		t.Error("the folder was made")
	}
}
