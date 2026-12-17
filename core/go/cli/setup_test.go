package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	if code != 0 || out != "forgot 2 declined items\n" {
		t.Errorf("%d %q", code, out)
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
	if code != 0 || out != "forgot 1 declined record of core.a\n" {
		t.Errorf("%d %q", code, out)
	}
	if code, _, _ := runSetup(t, "decline", "core.b", "--data-dir", data); code != 0 {
		t.Fatal(code)
	}
	code, out, _ = runSetup(t, "reset", "--data-dir", data)
	if code != 0 || out != "forgot 1 declined item\n" {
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
	if code != 0 || errb != "" || !strings.Contains(out, "declined core.a on this machine (kept in ") {
		t.Fatalf("Main(setup decline core.a --project-dir %s) = %d, %q, %q; want 0, \"declined core.a on this machine (kept in …\", no stderr", proj, code, out, errb)
	}
	if _, err := os.Stat(filepath.Join(proj, ".claude", "buenzli-setup-declines")); err != nil {
		t.Errorf("no fallback file: %v", err)
	}
	code, out, _ = runSetup(t, "reset", "--project-dir", proj)
	if code != 0 || out != "forgot 1 declined item\n" {
		t.Errorf("Main(setup reset --project-dir %s) = %d, %q; want 0, \"forgot 1 declined item\\n\"", proj, code, out)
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
	if added, err := setup.Decline(data, "core.a", r2); err != nil || added {
		t.Errorf("r2 must still be declined: added=%v err=%v: %s", added, err, storeText(t, data))
	}
	if added, err := setup.Decline(data, "core.a", r1); err != nil || !added {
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
	proj := t.TempDir()
	t.Chdir(t.TempDir()) // outside any Git worktree, where BUENZLI_PROJECT_ROOT applies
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
	if code != 0 || errb != "" || out != "forgot 1 declined item\n" {
		t.Errorf("reset: %d %q %q", code, out, errb)
	}
	if _, err := os.Stat(fallback); err == nil {
		t.Errorf("reset in a plugin session left the fallback file")
	}
}
