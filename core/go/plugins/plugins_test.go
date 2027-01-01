package plugins

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/model"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func jsonStr(s string) string { return `"` + strings.ReplaceAll(s, `\`, `\\`) + `"` }

// env sets a temp CLAUDE_CONFIG_DIR and log file and returns them.
func env(t *testing.T) (cfg, logPath string) {
	t.Helper()
	cfg = t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	logPath = filepath.Join(t.TempDir(), "hooks.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	return cfg, logPath
}

func logLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

var names = []string{"superpowers"}

// selfEntry is an install entry pointing at the running plugin root.
func selfEntry(root string) string {
	return `"agent-buenzli@local":[{"scope":"user","installPath":` + jsonStr(root) + `}]`
}

func TestReadClaudeUserScope(t *testing.T) {
	cfg, _ := env(t)
	root := t.TempDir()
	write(t, filepath.Join(cfg, "plugins", "installed_plugins.json"),
		`{"version":2,"plugins":{"superpowers@claude-plugins-official":[{"scope":"user"}],`+selfEntry(root)+`}}`)
	s := Read(context.Background(), "claude", "/tmp/anywhere", root, names)
	if !s.Known || len(s.Found) != 1 || s.Found[0] != (Found{ID: "superpowers@claude-plugins-official", Name: "superpowers", Scope: "user"}) {
		t.Fatalf("got %+v", s)
	}
}

func TestReadClaudeProjectScopeOtherProject(t *testing.T) {
	cfg, _ := env(t)
	root := t.TempDir()
	write(t, filepath.Join(cfg, "plugins", "installed_plugins.json"),
		`{"plugins":{"superpowers@m":[{"scope":"project","projectPath":"/tmp/a"}],`+selfEntry(root)+`}}`)
	if s := Read(context.Background(), "claude", "/tmp/b", root, names); !s.Known || len(s.Found) != 0 {
		t.Fatalf("other project: %+v", s)
	}
	if s := Read(context.Background(), "claude", "/tmp/a", root, names); len(s.Found) != 1 {
		t.Fatalf("own project: %+v", s)
	}
}

func TestReadClaudeDisabledInLocalSettings(t *testing.T) {
	cfg, _ := env(t)
	root, proj := t.TempDir(), t.TempDir()
	write(t, filepath.Join(cfg, "plugins", "installed_plugins.json"),
		`{"plugins":{"superpowers@m":[{"scope":"user"}],`+selfEntry(root)+`}}`)
	write(t, filepath.Join(proj, ".claude", "settings.local.json"), `{"enabledPlugins":{"superpowers@m":false}}`)
	if s := Read(context.Background(), "claude", proj, root, names); !s.Known || len(s.Found) != 0 {
		t.Fatalf("got %+v", s)
	}
}

func TestReadUnknownWithoutSelf(t *testing.T) {
	cfg, _ := env(t)
	write(t, filepath.Join(cfg, "plugins", "installed_plugins.json"),
		`{"plugins":{"superpowers@x":[{"scope":"user"}],"agent-buenzli@x":[{"scope":"user","installPath":"/elsewhere/other"}]}}`)
	s := Read(context.Background(), "claude", "/tmp/p", t.TempDir(), names)
	if s.Known || len(s.Found) != 1 {
		t.Fatalf("got %+v", s)
	}
}

func TestReadSelfInOtherMarketplaceThroughLink(t *testing.T) {
	cfg, _ := env(t)
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("no symlinks")
	}
	write(t, filepath.Join(cfg, "plugins", "installed_plugins.json"), `{"plugins":{`+selfEntry(link)+`}}`)
	if s := Read(context.Background(), "claude", "/tmp/p", real, names); !s.Known {
		t.Fatalf("got %+v", s)
	}
}

func TestReadMissingFile(t *testing.T) {
	_, logPath := env(t)
	if s := Read(context.Background(), "claude", "/tmp/p", t.TempDir(), names); s.Known || len(s.Found) != 0 {
		t.Fatalf("got %+v", s)
	}
	if l := logLines(t, logPath); len(l) != 0 {
		t.Fatalf("no log for a missing file: %v", l)
	}
}

func TestReadOversizeFile(t *testing.T) {
	cfg, logPath := env(t)
	pad := strings.Repeat(" ", MaxStateBytes)
	write(t, filepath.Join(cfg, "plugins", "installed_plugins.json"), `{"plugins":{}}`+pad)
	if s := Read(context.Background(), "claude", "/tmp/p", t.TempDir(), names); s.Known || len(s.Found) != 0 {
		t.Fatalf("got %+v", s)
	}
	l := logLines(t, logPath)
	if len(l) != 1 || !strings.Contains(l[0], "installed_plugins.json") {
		t.Fatalf("one log line: %v", l)
	}
	// exactly at the cap is read
	write(t, filepath.Join(cfg, "plugins", "installed_plugins.json"), `{"plugins":{}}`+pad[:MaxStateBytes-len(`{"plugins":{}}`)])
	if _, err := readCapped(filepath.Join(cfg, "plugins", "installed_plugins.json")); err != nil {
		t.Fatal("a file at the cap is read")
	}
}

func TestReadBrokenSettingsIsUnknown(t *testing.T) {
	cfg, logPath := env(t)
	root := t.TempDir()
	write(t, filepath.Join(cfg, "plugins", "installed_plugins.json"),
		`{"plugins":{"superpowers@m":[{"scope":"user"}],`+selfEntry(root)+`}}`)
	write(t, filepath.Join(cfg, "settings.json"), "{nope")
	if s := Read(context.Background(), "claude", "/tmp/p", root, names); s.Known || len(s.Found) != 0 {
		t.Fatalf("got %+v", s)
	}
	if l := logLines(t, logPath); len(l) != 1 {
		t.Fatalf("log: %v", l)
	}
}

func TestReadCodexCacheAndDisabled(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	logPath := filepath.Join(t.TempDir(), "hooks.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	self := filepath.Join(home, "plugins", "cache", "local", "agent-buenzli", "0.5.0")
	for _, d := range []string{self, filepath.Join(home, "plugins", "cache", "official", "superpowers", "7.0.2"),
		filepath.Join(home, "plugins", "cache", "official", "other", "1")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	s := Read(context.Background(), "codex", "/tmp/p", self, names)
	if !s.Known || len(s.Found) != 1 || s.Found[0].ID != "superpowers@official" || s.Found[0].Scope != "" {
		t.Fatalf("got %+v", s)
	}
	write(t, filepath.Join(home, "config.toml"), "[plugins.\"superpowers@official\"]\nenabled = false\n")
	if s := Read(context.Background(), "codex", "/tmp/p", self, names); !s.Known || len(s.Found) != 0 {
		t.Fatalf("disabled: %+v", s)
	}
	if s := Read(context.Background(), "codex", "/tmp/p", t.TempDir(), names); s.Known {
		t.Fatalf("not this home's plugin: %+v", s)
	}
	write(t, filepath.Join(home, "config.toml"), "[[[broken")
	if s := Read(context.Background(), "codex", "/tmp/p", self, names); s.Known || len(s.Found) != 0 {
		t.Fatalf("broken config: %+v", s)
	}
	if l := logLines(t, logPath); len(l) != 1 || !strings.Contains(l[0], "config.toml") {
		t.Fatalf("log: %v", l)
	}
}

func TestCodexUnreadablePluginDirLogged(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("directory permissions are not enforced here")
	}
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	logPath := filepath.Join(t.TempDir(), "hooks.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	market := filepath.Join(home, "plugins", "cache", "official")
	if err := os.MkdirAll(filepath.Join(market, "superpowers", "7.0.2"), 0o755); err != nil {
		t.Fatal(err)
	}
	locked := filepath.Join(market, "superpowers")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(locked, 0o755)
	s := Read(context.Background(), "codex", "/tmp/p", t.TempDir(), names)
	if len(s.Found) != 1 {
		t.Fatalf("got %+v", s)
	}
	if err := os.Chmod(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	// an unreadable folder of the running plugin is logged once
	if err := os.MkdirAll(filepath.Join(market, "agent-buenzli", "0.5.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	self := filepath.Join(market, "agent-buenzli")
	if err := os.Chmod(self, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(self, 0o755)
	Read(context.Background(), "codex", "/tmp/p", t.TempDir(), names)
	if l := logLines(t, logPath); len(l) != 1 || !strings.Contains(l[0], "agent-buenzli") {
		t.Fatalf("log: %v", l)
	}
	if err := os.Chmod(self, 0o755); err != nil {
		t.Fatal(err)
	}
	// an unreadable market folder is logged once too
	if err := os.Remove(logPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(market, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(market, 0o755)
	Read(context.Background(), "codex", "/tmp/p", t.TempDir(), names)
	if l := logLines(t, logPath); len(l) != 1 || !strings.Contains(l[0], `"file":"official"`) {
		t.Fatalf("market log: %v", l)
	}
}

func TestKnownOnlyForThisSessionsEntry(t *testing.T) {
	cfg, _ := env(t)
	root, proj := t.TempDir(), t.TempDir()
	inst := filepath.Join(cfg, "plugins", "installed_plugins.json")
	other := `"agent-buenzli@local":[{"scope":"project","projectPath":"/tmp/elsewhere","installPath":` + jsonStr(root) + `}]`
	write(t, inst, `{"plugins":{"superpowers@m":[{"scope":"user"}],`+other+`}}`)
	if s := Read(context.Background(), "claude", proj, root, names); s.Known {
		t.Errorf("another project's self entry: %+v", s)
	}
	write(t, inst, `{"plugins":{"superpowers@m":[{"scope":"user"}],`+selfEntry(root)+`}}`)
	write(t, filepath.Join(proj, ".claude", "settings.local.json"), `{"enabledPlugins":{"agent-buenzli@local":false}}`)
	if s := Read(context.Background(), "claude", proj, root, names); s.Known {
		t.Errorf("disabled self entry: %+v", s)
	}
	if err := os.Remove(filepath.Join(proj, ".claude", "settings.local.json")); err != nil {
		t.Fatal(err)
	}
	if s := Read(context.Background(), "claude", proj, root, names); !s.Known || len(s.Found) != 1 {
		t.Errorf("enabled user-scope self entry: %+v", s)
	}
}

func TestCodexByConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	write(t, filepath.Join(home, "config.toml"),
		"[plugins.\"superpowers@a\"]\nenabled = true\n\n[plugins.\"superpowers@b\"]\nenabled = false\n\n[plugins.\"superpowers@c\"]\n")
	s := ReadWith(context.Background(), Options{CodexByConfig: true}, "codex", "/tmp/p", "", names)
	ids := map[string]bool{}
	for _, f := range s.Found {
		ids[f.ID] = true
	}
	if len(s.Found) != 2 || !ids["superpowers@a"] || !ids["superpowers@c"] || ids["superpowers@b"] {
		t.Fatalf("got %+v", s)
	}
}

// TestCodexCacheThatIsAFileLogged runs on every OS: a file where the Codex plugin cache folder
// goes is logged once as unreadable, as on Linux (ENOTDIR), never taken for a missing cache
// (Windows says ERROR_PATH_NOT_FOUND, which Go counts as not-exist).
func TestCodexCacheThatIsAFileLogged(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	logPath := filepath.Join(t.TempDir(), "hooks.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	write(t, filepath.Join(home, "plugins", "cache"), "not a folder")
	if s := Read(t.Context(), "codex", "/tmp/p", t.TempDir(), names); s.Known || len(s.Found) != 0 {
		t.Errorf("Read(codex) with a file as the cache = %+v, want nothing known", s)
	}
	if l := logLines(t, logPath); len(l) != 1 || !strings.Contains(l[0], "cache") {
		t.Errorf("Read(codex) with a file as the cache logged %v, want one line naming the cache", l)
	}
}

// A relative HOME stands for "no home known": the project's own .claude/ and .codex/ are never read
// as the user's plugin state.
func TestNoHome(t *testing.T) {
	root := t.TempDir()
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("HOME", "rel")
	write(t, filepath.Join(dir, "rel", ".claude", "plugins", "installed_plugins.json"),
		`{"version":2,"plugins":{"superpowers@m":[{"scope":"user"}],`+selfEntry(root)+`}}`)
	write(t, filepath.Join(dir, "rel", ".codex", "config.toml"), "[plugins.\"superpowers@m\"]\n")
	// the same files in the working folder: an empty folder name must not reach them
	write(t, filepath.Join(dir, "plugins", "installed_plugins.json"),
		`{"version":2,"plugins":{"superpowers@m":[{"scope":"user"}],`+selfEntry(root)+`}}`)
	write(t, filepath.Join(dir, "settings.json"), "{}\n")
	write(t, filepath.Join(dir, "config.toml"), "[plugins.\"superpowers@m\"]\n")
	for _, h := range []model.Harness{model.Claude, model.Codex} {
		t.Run(string(h), func(t *testing.T) {
			s := ReadWith(t.Context(), Options{CodexByConfig: true}, h, dir, root, names)
			if s.Known || len(s.Found) != 0 {
				t.Errorf("state = %+v, want unknown and empty", s)
			}
		})
	}
}

// TestCodexConfigTooDeep: a config.toml with a key of 33 parts is not decoded; the state is unknown
// and one log line names the file.
func TestCodexConfigTooDeep(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	logPath := filepath.Join(t.TempDir(), "hooks.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	self := filepath.Join(home, "plugins", "cache", "local", "agent-buenzli", "0.5.0")
	if err := os.MkdirAll(self, 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(home, "config.toml"), strings.Repeat("a.", 32)+"a = 1\n")
	if s := Read(t.Context(), "codex", "/tmp/p", self, names); s.Known || len(s.Found) != 0 {
		t.Errorf("Read(codex, a key of 33 parts) = %+v, want nothing known", s)
	}
	if l := logLines(t, logPath); len(l) != 1 || !strings.Contains(l[0], `"error":"refused"`) || !strings.Contains(l[0], "config.toml") {
		t.Errorf("log = %q, want one line naming config.toml", l)
	}
}

// The settings of this folder enable the plugin, and it is installed for another folder of the same
// project, as in a linked worktree or a second clone: that is no "not installed".
func TestReadClaudeProjectScopeEnabledHere(t *testing.T) {
	cfg, _ := env(t)
	root, project := t.TempDir(), t.TempDir()
	write(t, filepath.Join(cfg, "plugins", "installed_plugins.json"),
		`{"plugins":{"superpowers@m":[{"scope":"project","projectPath":"/tmp/a"}],`+selfEntry(root)+`}}`)
	write(t, filepath.Join(project, ".claude", "settings.json"), `{"enabledPlugins":{"superpowers@m":true}}`)
	if s := Read(t.Context(), "claude", project, root, names); !s.Known || len(s.Found) != 1 {
		t.Errorf("Read = %+v, want superpowers found", s)
	}
}
