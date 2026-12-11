package setup

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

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
	if added, err := Decline(dir, "core.rtk", root); !added || err != nil {
		t.Fatalf("first decline: %v %v", added, err)
	}
	before, _ := os.ReadFile(filepath.Join(dir, StoreFile))
	if added, err := Decline(dir, "core.rtk", root); added || err != nil {
		t.Fatalf("repeat: %v %v", added, err)
	}
	after, _ := os.ReadFile(filepath.Join(dir, StoreFile))
	if string(before) != string(after) {
		t.Errorf("the file changed on a repeat")
	}
	if added, _ := Decline(dir, "core.rtk", ""); !added {
		t.Errorf("a machine decline is another key")
	}
	if got := loadDeclines(hooklog.Logger{}, dir); got.Len() != 2 || !got.Has("core.rtk", root) || got.Has("core.other", root) {
		t.Errorf("declines %+v", got)
	}
}

func TestStoreMachineDeclineCoversEveryRoot(t *testing.T) {
	dir := t.TempDir()
	if _, err := Decline(dir, "core.rtk", ""); err != nil {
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
	if _, err := Decline(dir, "core.a", link+string(filepath.Separator)+"."); err != nil {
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
	if _, err := Decline(dir, "core.a", ""); err == nil {
		t.Errorf("decline must not overwrite a file it cannot read")
	}
	if n, err := Reset(dir); err != nil || n != 0 {
		t.Errorf("reset: %d %v", n, err)
	}
	if added, err := Decline(dir, "core.a", ""); !added || err != nil {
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
	if _, err := Decline(dir, "core.a", ""); err != nil {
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
	_, _ = Decline(dir, "core.a", "")
	_, _ = Decline(dir, "core.b", "")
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
	if _, err := Decline(dir, "core.a", `C:\Work\App`); err != nil {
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
