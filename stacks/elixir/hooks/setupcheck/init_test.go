package setupcheck

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestInitPartOtpApp(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	writeFile(t, filepath.Join(root, "mix.exs"), "defmodule Demo.MixProject do\n  # app: :commented\n  def project do\n    [\n      otp_app: :nope,\n      app: :demo_app,\n      deps: [{:x, app: false}]\n    ]\n  end\nend\n")
	part, present, err := InitPart(context.Background(), root, nil)
	if err != nil || !present {
		t.Fatalf("present %v, err %v", present, err)
	}
	if part.Stack != "elixir" || len(part.Top) != 1 || part.Top[0] != `otp_app = "demo_app"` {
		t.Errorf("part %+v", part)
	}
	// below a Mix root: not present
	sub := filepath.Join(root, "sub")
	os.MkdirAll(sub, 0o755)
	if _, present, err := InitPart(context.Background(), sub, nil); present || err != nil {
		t.Errorf("sub folder: present %v err %v", present, err)
	}
	// no mix.exs at all
	if _, present, err := InitPart(context.Background(), t.TempDir(), nil); present || err != nil {
		t.Errorf("empty: present %v err %v", present, err)
	}
}

func TestInitPartUmbrellaRefused(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	writeFile(t, filepath.Join(root, "mix.exs"), "defmodule U.MixProject do\n  def project, do: [apps_path: \"apps\"]\nend\n")
	_, _, err := InitPart(context.Background(), root, nil)
	if err == nil || !strings.Contains(err.Error(), "umbrella") || !strings.Contains(err.Error(), "step 4") {
		t.Errorf("err %v", err)
	}
	// no app: at all
	root2, _ := filepath.EvalSymlinks(t.TempDir())
	writeFile(t, filepath.Join(root2, "mix.exs"), "defmodule X.MixProject do\nend\n")
	if _, _, err := InitPart(context.Background(), root2, nil); err == nil || !strings.Contains(err.Error(), "step 4") {
		t.Errorf("no app: err %v", err)
	}
}

func TestInitBodyEqualsReadme(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile("(?s)minimal form[^\n]*\n\n\\s*```toml\n(.*?)```").FindSubmatch(data)
	if m == nil {
		t.Fatal("README Adopt step 5 block not found")
	}
	var lines []string
	for _, l := range strings.Split(string(m[1]), "\n") {
		lines = append(lines, strings.TrimPrefix(l, "   "))
	}
	block := strings.ReplaceAll(strings.Join(lines, "\n"), "my_app", "demo_app")
	root, _ := filepath.EvalSymlinks(t.TempDir())
	writeFile(t, filepath.Join(root, "mix.exs"), "def project, do: [app: :demo_app]\n")
	part, _, err := InitPart(context.Background(), root, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := "stacks  = [\"elixir\"]\n" + part.Top[0] + "\n\n" + part.Body
	if strings.TrimSpace(got) != strings.TrimSpace(block) {
		t.Errorf("got:\n%s\nreadme:\n%s", got, block)
	}
}

func TestAppNameIgnoresStringsAndHeredocs(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	mix := "defmodule D.MixProject do\n" +
		"  @s \"app: :in_string\"\n" +
		"  @t ~s(app: :in_sigil)\n" +
		"  @u ~S[app: :in_upper_sigil]\n" +
		"  @h \"\"\"\n  app: :in_heredoc\n  \"\"\"\n" +
		"  @c ?\"\n" +
		"  @x 1 # app: :in_comment\n" +
		"  def project, do: [app: :lending]\n" +
		"end\n"
	writeFile(t, filepath.Join(root, "mix.exs"), mix)
	part, present, err := InitPart(context.Background(), root, nil)
	if err != nil || !present || part.Top[0] != `otp_app = "lending"` {
		t.Fatalf("part %+v present %v err %v", part, present, err)
	}
	writeFile(t, filepath.Join(root, "mix.exs"), "defmodule D do\n  @s \"app: :x\" # app: :y\n  @h ~s(app: :z)\nend\n")
	if _, present, err := InitPart(context.Background(), root, nil); present || err == nil || !strings.Contains(err.Error(), "no app:") {
		t.Errorf("only text: present %v err %v", present, err)
	}
}

func TestUmbrellaCheckIgnoresStrings(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	writeFile(t, filepath.Join(root, "mix.exs"), "defmodule D do\n  @s \"apps_path: x\"\n  # apps_path: \"apps\"\n  def project, do: [app: :demo]\nend\n")
	if part, present, err := InitPart(context.Background(), root, nil); err != nil || !present || part.Top[0] != `otp_app = "demo"` {
		t.Errorf("not an umbrella: %+v %v %v", part, present, err)
	}
}
