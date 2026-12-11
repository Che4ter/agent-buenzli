package mixscan

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/setup"
	"github.com/google/go-cmp/cmp"
)

func mixFile(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "mix.exs")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func appsDirOf(lines []Line) string {
	for _, line := range lines {
		if v, ok := line.AppsPath(); ok {
			return v
		}
	}
	return ""
}

func codeOf(text string) string {
	var out []string
	for _, l := range scan(text) {
		out = append(out, l.Code)
	}
	return strings.Join(out, "\n")
}

// The pattern is Unicode-aware; the Go pattern spells the class out.
func TestAppsPathPatternMatchesUnicodeSpace(t *testing.T) {
	if m := appsPathRe.FindStringSubmatch("apps_path:\u3000\x1c\"svc\""); m == nil || m[1] != "svc" {
		t.Errorf("appsPathRe with Unicode spaces: %v", m)
	}
	if appsPathRe.MatchString("apps_path:\u200b\"svc\"") {
		t.Error("U+200B is not whitespace")
	}
}

func TestAppsPathWithFileSeparatorChar(t *testing.T) {
	path := mixFile(t, "defmodule U do\n  def project, do: [apps_path:\x1c\"services\"]\nend\n")
	lines := Lines(context.Background(), path)
	if len(lines) != 3 || !lines[1].IsUmbrella() || appsDirOf(lines) != "services" {
		t.Errorf("lines %+v", lines)
	}
	path = mixFile(t, "defmodule U do\n  @s \"apps_path: \\\"x\\\"\"\nend\n")
	if lines := Lines(context.Background(), path); appsDirOf(lines) != "" || lines[1].IsUmbrella() {
		t.Errorf("a string is not apps_path: %+v", lines)
	}
}

func TestMixLinesEndAtLoneCarriageReturn(t *testing.T) {
	lines := Lines(context.Background(), mixFile(t, "defmodule U do\r  # comment\r  def project, do: [apps_path: \"svc\"]\rend\r"))
	if len(lines) != 4 || !lines[2].IsUmbrella() || appsDirOf(lines) != "svc" {
		t.Fatalf("lines %+v", lines)
	}
	// \v, \f, U+0085 and U+2028 are not line ends here
	if n := len(scan("a\vb\fc\u0085d e\u2028f\x1cg\n")); n != 1 {
		t.Errorf("%d lines", n)
	}
}

func TestScanMixSigilsAndInterpolation(t *testing.T) {
	for name, text := range map[string]string{
		"multi-letter sigil": "x ~HEEX(app: :bad) y\n",
		"nested quote":       "x \"a #{\"}\"} app: :bad\" y\n",
		"nested heredoc":     "x \"\"\"\n#{\"\\\"\"} app: :bad\n\"\"\" y\n",
		"deep braces":        "x \"#{%{a: {1}}[:a]} app: :bad\" y\n",
		"char literal brace": "x \"#{?{} app: :bad\" y\n",
	} {
		t.Run(name, func(t *testing.T) {
			if strings.Contains(codeOf(text), "app:") {
				t.Errorf("%s: %q", name, codeOf(text))
			}
			if !strings.HasSuffix(strings.TrimRight(codeOf(text), "\n "), "y") {
				t.Errorf("%s: code after the span is lost: %q", name, codeOf(text))
			}
		})
	}
	if !strings.Contains(codeOf("~s(x) app: :ok\n"), "app: :ok") {
		t.Error("code after a sigil is blanked")
	}
}

// A ?" inside #{...} is a character literal, not a string opener (U3).
func TestInterpEndCharLiteralQuote(t *testing.T) {
	text := `"#{?"}"`
	if got := interpEnd(text, 3); got != len(text)-1 {
		t.Errorf("interpEnd = %d, want %d", got, len(text)-1)
	}
	if !strings.Contains(codeOf("x \"#{?\"}\" app: :ok\n"), "app: :ok") {
		t.Errorf("code after the string is blanked: %q", codeOf("x \"#{?\"}\" app: :ok\n"))
	}
}

// A # inside #{...} starts a comment that runs to the line end (U3).
func TestInterpEndSkipsComment(t *testing.T) {
	text := "\"#{x # \"\n}\""
	if got := interpEnd(text, 3); got != len(text)-1 {
		t.Errorf("interpEnd = %d, want %d", got, len(text)-1)
	}
	if !strings.Contains(codeOf(text+" app: :ok\n"), "app: :ok") {
		t.Errorf("code after the string is blanked: %q", codeOf(text+" app: :ok\n"))
	}
}

func TestMixLinesOneDecodePath(t *testing.T) {
	data := []byte("defmodule D do\n  @s \"\xff\"\n  def project, do: [app: :lending\xfe]\nend\n")
	path := mixFile(t, string(data))
	got, want := Lines(context.Background(), path), Decode(data)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Lines(path) vs Decode(data) mismatch (-want +got):\n%s", diff)
	}
}

func TestMixLinesOversizeIsLogged(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "hooks.log")
	t.Setenv("BUENZLI_CREDO_LOG", logPath)
	path := mixFile(t, strings.Repeat("a", setup.MaxFileBytes+1))
	if got := Lines(context.Background(), path); got != nil {
		t.Errorf("got %d lines", len(got))
	}
	if data, _ := os.ReadFile(logPath); !strings.Contains(string(data), `"outcome":"skipped"`) {
		t.Errorf("log: %q", data)
	}
	if got := Lines(context.Background(), filepath.Join(t.TempDir(), "missing")); got != nil {
		t.Errorf("a missing file has no lines, got %+v", got)
	}
}
