package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/gitrun/gitruntest"
	"github.com/Che4ter/agent-buenzli/core/go/setup"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixscan"
)

func TestMain(m *testing.M) {
	gitruntest.LeaveHookRepository()
	m.Run()
}

func mustGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// umbrellaPlaybook is a playbook checkout with one core rule for the Elixir globs, and its sha.
func umbrellaPlaybook(t *testing.T) (string, string) {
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
	pb := filepath.Join(t.TempDir(), "pb")
	writeFile(t, filepath.Join(pb, "core/rules/README.md"), "# core/rules\n\n## Globs per stack\n\n| Stack | `core-time.md` |\n|---|---|\n| Elixir | `lib/my_app/**` |\n")
	writeFile(t, filepath.Join(pb, "core/rules/core-time.md"), "# Time\n")
	mustGit(t, pb, "init", "-q", "-b", "main")
	mustGit(t, pb, "add", "-A")
	mustGit(t, pb, "commit", "-q", "-m", "fixture")
	return pb, mustGit(t, pb, "rev-parse", "HEAD")
}

// The two umbrella readers share the read cap too: a mix.exs over setup.MaxFileBytes is no umbrella
// to the setup check (mixscan.ReadCapped refuses it) and one warning to fetch-rules, never a full read.
func TestUmbrellaReaderCapped(t *testing.T) {
	pb, sha := umbrellaPlaybook(t)
	text := "defmodule Demo.MixProject do\n  def project, do: [apps_path: \"apps\"]\n" +
		strings.Repeat("  # padding past the read cap\n", setup.MaxFileBytes/29+1) + "end\n"
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "buenzli.toml"), "stacks = [\"elixir\"]\notp_app = \"demo_app\"\n")
	writeFile(t, filepath.Join(root, "mix.exs"), text)
	if _, err := mixscan.ReadCapped(filepath.Join(root, "mix.exs")); err == nil {
		t.Error("the setup side's reader read a mix.exs over the cap")
	}
	var out, errb bytes.Buffer
	code := wire().Main(t.Context(), []string{"fetch-rules", "--checkout", pb, "--sha", sha, "--root", root}, strings.NewReader(""), &out, &errb)
	want := fmt.Sprintf("fetch-rules: warning: mix.exs is larger than %d bytes; the umbrella check is skipped\n", setup.MaxFileBytes)
	if code != 0 || errb.String() != want {
		t.Errorf("fetch-rules: %d %q %q", code, out.String(), errb.String())
	}
}

// The setup check and fetch-rules' umbrella warning read mix.exs through one reader (U1): per row,
// mixscan.IsUmbrella and the warning of an Elixir-mode run of the wired binary give the same answer.
func TestUmbrellaReadersAgree(t *testing.T) {
	pb, sha := umbrellaPlaybook(t)
	const head = "defmodule Demo.MixProject do\n  use Mix.Project\n"
	for _, row := range []struct {
		name, body string
		umbrella   bool
	}{
		{"heredoc", "  @moduledoc \"\"\"\n  apps_path: \"apps\"\n  \"\"\"\n  def project, do: [app: :demo_app]\n", false},
		{"sigil", "  @x ~s(apps_path: \"apps\")\n  def project, do: [app: :demo_app]\n", false},
		{"after ?\" in an interpolation, in the string", "  @x \"#{?\"} apps_path: \\\"apps\\\"\"\n  def project, do: [app: :demo_app]\n", false},
		{"after ?\" in an interpolation, as code", "  @x \"#{?\"}\"\n  def project, do: [apps_path: \"apps\"]\n", true},
		{"commented out", "  # def project, do: [apps_path: \"apps\"]\n  def project, do: [app: :demo_app]\n", false},
		{"code", "  def project, do: [apps_path: \"apps\"]\n", true},
	} {
		t.Run(row.name, func(t *testing.T) {
			text := head + row.body + "end\n"
			if got := mixscan.IsUmbrella([]byte(text)); got != row.umbrella {
				t.Errorf("mixscan.IsUmbrella = %v, want %v", got, row.umbrella)
			}
			root := t.TempDir()
			writeFile(t, filepath.Join(root, "buenzli.toml"), "stacks = [\"elixir\"]\notp_app = \"demo_app\"\n")
			writeFile(t, filepath.Join(root, "mix.exs"), text)
			var out, errb bytes.Buffer
			code := wire().Main(t.Context(), []string{"fetch-rules", "--checkout", pb, "--sha", sha, "--root", root}, strings.NewReader(""), &out, &errb)
			if code != 0 {
				t.Fatalf("fetch-rules: %d %q %q", code, out.String(), errb.String())
			}
			if warned := strings.Contains(errb.String(), "(an umbrella)"); warned != row.umbrella {
				t.Errorf("fetch-rules warned = %v, want %v: %q", warned, row.umbrella, errb.String())
			}
		})
	}
}
