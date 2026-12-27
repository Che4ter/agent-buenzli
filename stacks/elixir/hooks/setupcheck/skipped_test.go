package setupcheck

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/pycompat"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
)

// loggedIn is the hook log of the run of f.
func loggedIn(t *testing.T, f func()) string {
	t.Helper()
	log := filepath.Join(t.TempDir(), "hook.log")
	t.Setenv("BUENZLI_CREDO_LOG", log)
	f()
	data, err := os.ReadFile(log)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(data)
}

// lock makes path unreadable until the test ends.
func lock(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, info.Mode().Perm()) }) // for TempDir's removal
}

// A plain file beside the umbrella's apps is no app: nothing is skipped, so the log stays empty.
func TestAFileInTheAppsFolderIsNoApp(t *testing.T) {
	_, p := home(t)
	write(t, filepath.Join(p, "mix.exs"), "defmodule U do\n  def project, do: [apps_path: \"apps\"]\nend\n")
	write(t, filepath.Join(p, "apps", "README.md"), "# Apps\n")
	write(t, filepath.Join(p, "apps", "web", "mix.exs"), dep)
	var files []string
	log := loggedIn(t, func() {
		files = mixFiles(context.Background(), p)
		detect(t, detectPackage, probeAt(p, nil))
	})
	if want := []string{filepath.Join(p, "mix.exs"), p + "/apps/web/mix.exs"}; !slices.Equal(files, want) || log != "" {
		t.Errorf("mixFiles = %q, log %q; want %q and no log line", files, log, want)
	}
}

// oneLine checks that log is one skipped line naming path.
func oneLine(t *testing.T, log, path string) {
	t.Helper()
	if strings.Count(log, "\n") != 1 || !strings.Contains(log, `"outcome":"skipped"`) || !strings.Contains(log, pycompat.JSONString(path)) {
		t.Errorf("hook log = %q; want one skipped line naming %s", log, path)
	}
}

// Every file or folder a detector cannot read is one hook log line.
func TestUnreadableIsOneLogLine(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a file mode that denies the read")
	}
	for _, c := range []struct {
		name, locked string
		read         func(t *testing.T, p string)
	}{
		{"rule file header", filepath.Join(".claude", "rules", "liveview.md"), func(t *testing.T, p string) {
			generatedElixir(context.Background(), p)
		}},
		{"rules folder", filepath.Join(".claude", "rules"), func(t *testing.T, p string) {
			generatedElixir(context.Background(), p)
		}},
		{"apps folder", "apps", func(t *testing.T, p string) {
			hasDependency(context.Background(), p)
		}},
		{"root mix.exs", "mix.exs", func(t *testing.T, p string) {
			if got := detect(t, detectPackage, probeAt(p, nil)); got.Missing {
				t.Errorf("detectPackage = %+v; want silent", got)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, p := home(t)
			write(t, filepath.Join(p, "mix.exs"), plain)
			write(t, filepath.Join(p, ".claude", "rules", "liveview.md"), generatedHeader+" -->\n")
			write(t, filepath.Join(p, "apps", "one", "mix.exs"), plain)
			locked := filepath.Join(p, c.locked)
			lock(t, locked)
			oneLine(t, loggedIn(t, func() { c.read(t, p) }), locked)
		})
	}
}

// A rule file that cannot even be looked at (a link to itself) is one line; a dangling link is
// a missing file and a folder is no rule file.
func TestRuleFileLinks(t *testing.T) {
	_, p := home(t)
	rules := filepath.Join(p, ".claude", "rules")
	if err := os.MkdirAll(filepath.Join(rules, "folder.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("nowhere", filepath.Join(rules, "gone.md")); err != nil {
		t.Skipf("no symlink: %v", err)
	}
	if log := loggedIn(t, func() { generatedElixir(context.Background(), p) }); log != "" {
		t.Errorf("a dangling link and a folder: hook log = %q; want none", log)
	}
	loop := filepath.Join(rules, "loop.md")
	if err := os.Symlink("loop.md", loop); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		oneLine(t, loggedIn(t, func() { generatedElixir(context.Background(), p) }), loop)
	}
}

// What is not there is no read error: a project without rules or apps, a rule file gone since
// its folder was listed.
func TestMissingLogsNothing(t *testing.T) {
	_, p := home(t)
	write(t, filepath.Join(p, "mix.exs"), plain)
	log := loggedIn(t, func() {
		generatedElixir(context.Background(), p)
		hasDependency(context.Background(), p)
		ruleHeader(context.Background(), filepath.Join(p, "gone.md"))
		if _, err := applies(context.Background(), setup.Probe{Start: p}); err != nil {
			t.Error(err)
		}
	})
	if log != "" {
		t.Errorf("hook log = %q; want none", log)
	}
}
