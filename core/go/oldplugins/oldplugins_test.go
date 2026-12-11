package oldplugins

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/google/go-cmp/cmp"
)

// state writes a Claude installed-plugins file under a temp CLAUDE_CONFIG_DIR and returns the log path.
func claudeState(t *testing.T, doc string) string {
	t.Helper()
	cfg := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", cfg)
	logPath := filepath.Join(t.TempDir(), "hooks.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	if doc != "" {
		dir := filepath.Join(cfg, "plugins")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "installed_plugins.json"), []byte(doc), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return logPath
}

func logLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

const userAndProject = `{"version":2,"plugins":{
 "buenzli-core@m":[{"scope":"user","version":"0.4.0"}],
 "buenzli-elixir@m":[{"scope":"project","projectPath":"/tmp/demo_app"},{"scope":"local","projectPath":"/tmp/other"}],
 "agent-buenzli@m":[{"scope":"user"}],
 "unrelated@m":[{"scope":"user"}]}}`

func TestClaudeUserScopeCountsEverywhere(t *testing.T) {
	claudeState(t, userAndProject)
	got := installed("claude", "/tmp/elsewhere")
	want := []string{"buenzli-core@m"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("plugin list mismatch (-want +got):\n%s", diff)
	}
}

func TestClaudeProjectScopeCountsOnlyForItsProject(t *testing.T) {
	claudeState(t, userAndProject)
	got := installed("claude", "/tmp/demo_app")
	want := []string{"buenzli-core@m", "buenzli-elixir@m"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("plugin list mismatch (-want +got):\n%s", diff)
	}
	// local scope for another project does not silence this one
	if got := installed("claude", "/tmp/third"); len(got) != 1 {
		t.Fatalf("project B is not silenced by project A: %v", got)
	}
	if got := installed("claude", "/tmp/other"); len(got) != 2 {
		t.Fatalf("local scope for /tmp/other must count there: %v", got)
	}
}

func TestClaudeProjectPathThroughASymlinkMatches(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("no symlinks")
	}
	claudeState(t, `{"plugins":{"buenzli-elixir@m":[{"scope":"project","projectPath":`+jsonString(t, link)+`}]}}`)
	if got := installed("claude", real); len(got) != 1 {
		t.Fatalf("got %v", got)
	}
}

func TestMissingStateFileIsEmptyAndQuiet(t *testing.T) {
	logPath := claudeState(t, "")
	if got := installed("claude", "/tmp/demo_app"); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
	if lines := logLines(t, logPath); len(lines) != 0 {
		t.Fatalf("a missing file is the normal case, no log: %v", lines)
	}
}

func TestBrokenStateFileIsEmptyWithOneLogLine(t *testing.T) {
	for _, doc := range []string{"{not json", `{"plugins":[1,2]}`, `{"plugins":{"buenzli-core@m":"x"}}`} {
		t.Run(doc, func(t *testing.T) {
			logPath := claudeState(t, doc)
			if got := installed("claude", "/tmp/demo_app"); len(got) != 0 {
				t.Fatalf("%q: got %v", doc, got)
			}
			lines := logLines(t, logPath)
			if len(lines) != 1 || !strings.Contains(lines[0], "old_plugins") || !strings.Contains(lines[0], "installed_plugins.json") {
				t.Fatalf("%q: got %v, want one log line naming the file", doc, lines)
			}
		})
	}
}

func TestDefaultClaudeConfigDirIsHomeDotClaude(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	dir := filepath.Join(home, ".claude", "plugins")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "installed_plugins.json"), []byte(`{"plugins":{"buenzli-core@m":[{"scope":"user"}]}}`), 0o644)
	if got := installed("claude", "/tmp/demo_app"); len(got) != 1 {
		t.Fatalf("got %v", got)
	}
}

func codexConfig(t *testing.T, doc string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	logPath := filepath.Join(t.TempDir(), "hooks.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	if doc != "" {
		if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(doc), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return logPath
}

func TestCodexPluginTables(t *testing.T) {
	codexConfig(t, `
[plugins."buenzli-core@m"]
enabled = true
[plugins."buenzli-elixir@m"]
enabled = false
[plugins."agent-buenzli@m"]
enabled = true
[marketplaces.m]
source = "x"
`)
	got := installed("codex", "/tmp/demo_app")
	want := []string{"buenzli-core@m"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("plugin list, a disabled plugin does not run mismatch (-want +got):\n%s", diff)
	}
}

func TestCodexMissingAndBroken(t *testing.T) {
	logPath := codexConfig(t, "")
	if got := installed("codex", "/tmp/demo_app"); len(got) != 0 || len(logLines(t, logPath)) != 0 {
		t.Fatalf("missing: %v", got)
	}
	logPath = codexConfig(t, "[plugins.\n")
	if got := installed("codex", "/tmp/demo_app"); len(got) != 0 {
		t.Fatalf("broken: %v", got)
	}
	if lines := logLines(t, logPath); len(lines) != 1 || !strings.Contains(lines[0], "config.toml") {
		t.Fatalf("want one log line naming config.toml: %v", lines)
	}
}

func TestUnknownHarnessIsEmpty(t *testing.T) {
	claudeState(t, userAndProject)
	if got := installed("other", "/tmp/demo_app"); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

func TestNoticeNamesTheOldPluginAndTheCommand(t *testing.T) {
	claudeState(t, userAndProject)
	line := notice("claude", "/tmp/demo_app")
	for _, want := range []string{
		"agent-buenzli is installed next to buenzli-core and buenzli-elixir; remove buenzli-core and buenzli-elixir with: ",
		"claude plugin uninstall buenzli-core@m --scope user",
		"claude plugin uninstall buenzli-elixir@m --scope project",
	} {
		if !strings.Contains(line, want) {
			t.Fatalf("notice %q lacks %q", line, want)
		}
	}
	if notice("claude", "/tmp/third") == "" {
		t.Fatal("user scope still gives a notice")
	}
	claudeState(t, "")
	if notice("claude", "/tmp/demo_app") != "" {
		t.Fatal("nothing installed: no notice")
	}
}

func TestClaudeDisabledPluginDoesNotCount(t *testing.T) {
	claudeState(t, userAndProject)
	cfg := os.Getenv("CLAUDE_CONFIG_DIR")
	root := t.TempDir()
	// the project install of /tmp/demo_app is matched through the state file; settings come from root
	write := func(path, text string) {
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(cfg, "settings.json"), `{"enabledPlugins":{"buenzli-core@m":false}}`)
	if got := installed("claude", "/tmp/elsewhere"); len(got) != 0 {
		t.Fatalf("user-disabled: %v", got)
	}
	// project settings enable it again (local > project > user)
	write(filepath.Join(root, ".claude", "settings.json"), `{"enabledPlugins":{"buenzli-core@m":true}}`)
	got := installed("claude", root)
	if diff := cmp.Diff([]string{"buenzli-core@m"}, got); diff != "" {
		t.Fatalf("installed(claude, project enables) mismatch (-want +got):\n%s", diff)
	}
	write(filepath.Join(root, ".claude", "settings.local.json"), `{"enabledPlugins":{"buenzli-core@m":false}}`)
	if got := installed("claude", root); len(got) != 0 {
		t.Fatalf("local disables: %v", got)
	}
}

func TestClaudeBrokenSettingsFailOpenWithOneLogLine(t *testing.T) {
	logPath := claudeState(t, userAndProject)
	_ = os.WriteFile(filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "settings.json"), []byte("{nope"), 0o644)
	if got := installed("claude", "/tmp/elsewhere"); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
	if lines := logLines(t, logPath); len(lines) != 1 || !strings.Contains(lines[0], "settings.json") {
		t.Fatalf("log: %v", lines)
	}
}

// jsonString is s as a JSON string (a Windows path holds backslashes).
func jsonString(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// installed is the ids of Find, each once, in order; notice is NoticeFor of Find.
func installed(harness model.Harness, projectRoot string) []string {
	var ids []string
	for _, f := range Find(context.Background(), harness, projectRoot) {
		if !slices.Contains(ids, f.ID) {
			ids = append(ids, f.ID)
		}
	}
	return ids
}

func notice(harness model.Harness, projectRoot string) string {
	return NoticeFor(harness, Find(context.Background(), harness, projectRoot))
}
