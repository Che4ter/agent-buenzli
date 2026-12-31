package specresolve

import (
	"bytes"
	"context"
	"errors"
	"github.com/BurntSushi/toml"
	"github.com/Che4ter/agent-buenzli/core/go/stacks"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/setupcheck"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/speccheck"
)

const loans = `defmodule LendingDesk.Loans do
  @moduledoc """
  def hidden(a) in a heredoc
  """

  # def commented(a)
  def lend(book, guest), do: {book, guest}
  def available(book \\ nil), do: book
  defp secret(a), do: a
  def renew(
        loan,
        days
      ) do
    {loan, days}
  end

  defdelegate count(scope), to: LendingDesk.Counter
end
`

const guestLive = `defmodule LendingDeskWeb.GuestLive.Show do
  use LendingDeskWeb, :live_view

  def mount(_params, _session, socket), do: {:ok, socket}
  def handle_event("reserve", _p, socket), do: {:noreply, socket}
end
`

func write(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	write(t, root, "mix.exs", "defmodule LendingDesk.MixProject do\nend\n")
	write(t, root, "lib/lending_desk/loans.ex", loans)
	write(t, root, "lib/lending_desk_web/live/guest_live/show.ex", guestLive)
	return root
}

func specWith(rows ...[4]string) string {
	// screen, reads, writes, reference
	var b strings.Builder
	b.WriteString("## Screens, actors and data flow\n\n")
	b.WriteString("| Flow | Screen (new/existing) | Route, access scope | Actor, where checked | Reads from | Writes through, dedupe key | Updated by (topic, message) | Reference module, difference |\n|---|---|---|---|---|---|---|---|\n")
	for i, r := range rows {
		b.WriteString("| Flow " + string(rune('A'+i)) + " | " + r[0] + " | /x | guest | " + r[1] + " | " + r[2] + " | none | " + r[3] + " |\n")
	}
	return b.String()
}

func check(t *testing.T, root, spec string) ([]speccheck.Finding, []speccheck.Note) {
	t.Helper()
	return checkWith(t, root, spec, New())
}

// checkWith is check with r as the resolver of the elixir stack.
func checkWith(t *testing.T, root, spec string, r speccheck.Resolver) ([]speccheck.Finding, []speccheck.Note) {
	t.Helper()
	o := speccheck.Options{Resolvers: []speccheck.StackResolver{{Stack: "elixir", Detect: Detector, Resolver: r}}}
	write(t, root, "docs/specs/s.md", spec)
	fs, ns, err := o.CheckSpec(context.Background(), root, "docs/specs/s.md", speccheck.DefaultGlobs(), []speccheck.Stack{{Name: "elixir", Root: root}})
	if err != nil {
		t.Fatal(err)
	}
	return fs, ns
}

func texts(fs []speccheck.Finding) string {
	var b strings.Builder
	for _, f := range fs {
		b.WriteString(f.String() + "\n")
	}
	return b.String()
}

func TestElixirResolverModule(t *testing.T) {
	root := fixture(t)
	fs, _ := check(t, root, specWith([4]string{"`LendingDeskWeb.GuestLive.Show`", "`LendingDesk.Loans`", "-", "-"}))
	if len(fs) != 0 {
		t.Fatalf("%s", texts(fs))
	}
	fs, _ = check(t, root, specWith([4]string{"`LendingDeskWeb.GuestLive.Missing`", "-", "-", "-"}))
	if len(fs) != 1 || fs[0].Rule != "SPEC-02" || !strings.Contains(fs[0].Text, "LendingDeskWeb.GuestLive.Missing") {
		t.Fatalf("%s", texts(fs))
	}
}

func TestElixirResolverFunctionArity(t *testing.T) {
	root := fixture(t)
	fs, _ := check(t, root, specWith([4]string{"`LendingDeskWeb.GuestLive.Show`", "`LendingDesk.Loans.lend/2`, `LendingDesk.Loans.available/0`, `LendingDesk.Loans.available/1`, `LendingDesk.Loans.renew/2`, `LendingDesk.Loans.count/1`", "-", "-"}))
	if len(fs) != 0 {
		t.Fatalf("%s", texts(fs))
	}
	fs, _ = check(t, root, specWith([4]string{"-", "`LendingDesk.Loans.lend/3`", "-", "-"}))
	if len(fs) != 1 || !strings.Contains(fs[0].Text, "lend/3") || !strings.Contains(fs[0].Text, "lend/2") {
		t.Fatalf("%s", texts(fs))
	}
	// a bare fun/arity resolves inside the row's one existing Screen module
	fs, ns := check(t, root, specWith([4]string{"`LendingDesk.Loans`", "`lend/2`, `count/1`, `lend/9`", "-", "-"}))
	if len(fs) != 1 || !strings.Contains(fs[0].Text, "lend/9") || len(ns) != 0 {
		t.Fatalf("%s %v", texts(fs), ns)
	}
	// no unique existing Screen module: a note, never a finding
	fs, ns = check(t, root, specWith([4]string{"`LendingDeskWeb.NewScreen` (new)", "`mount/3`", "-", "-"}))
	if len(fs) != 0 || len(ns) != 1 {
		t.Fatalf("%s %v", texts(fs), ns)
	}
}

func TestElixirResolverDefpNotFound(t *testing.T) {
	root := fixture(t)
	fs, _ := check(t, root, specWith([4]string{"-", "`LendingDesk.Loans.secret/1`", "-", "-"}))
	if len(fs) != 1 || !strings.Contains(fs[0].Text, "defp") {
		t.Fatalf("%s", texts(fs))
	}
}

func TestElixirResolverCommentAndHeredocIgnored(t *testing.T) {
	root := fixture(t)
	fs, _ := check(t, root, specWith([4]string{"-", "`LendingDesk.Loans.hidden/1`, `LendingDesk.Loans.commented/1`", "-", "-"}))
	if len(fs) != 2 {
		t.Fatalf("%s", texts(fs))
	}
}

func TestElixirResolverDepsNote(t *testing.T) {
	root := fixture(t)
	fs, ns := check(t, root, specWith([4]string{"-", "`Phoenix.PubSub`, `Phoenix.PubSub.broadcast/3`", "-", "-"}))
	if len(fs) != 0 || len(ns) < 1 {
		t.Fatalf("%s %v", texts(fs), ns)
	}
	// with deps/ the dependency is looked up there
	write(t, root, "deps/phoenix_pubsub/lib/phoenix/pubsub.ex", "defmodule Phoenix.PubSub do\n  def broadcast(a, b, c), do: {a, b, c}\nend\n")
	fs, ns = check(t, root, specWith([4]string{"-", "`Phoenix.PubSub`, `Phoenix.PubSub.broadcast/3`", "-", "-"}))
	if len(fs) != 0 || len(ns) != 0 {
		t.Fatalf("%s %v", texts(fs), ns)
	}
	fs, _ = check(t, root, specWith([4]string{"-", "`Phoenix.PubSub.broadcast/2`", "-", "-"}))
	if len(fs) != 1 {
		t.Fatalf("wrong arity in a dependency is a finding: %s", texts(fs))
	}
	// a name the standard library or a missing dependency may hold stays a note
	fs, ns = check(t, root, specWith([4]string{"-", "`Enum.map/2`", "-", "-"}))
	if len(fs) != 0 || len(ns) != 1 {
		t.Fatalf("%s %v", texts(fs), ns)
	}
}

func TestElixirResolverNewExempt(t *testing.T) {
	root := fixture(t)
	fs, _ := check(t, root, specWith([4]string{"`LendingDeskWeb.GuestLive.Reserve` (new)", "-", "`LendingDesk.Reservations.create/2` (new)", "-"}))
	if len(fs) != 0 {
		t.Fatalf("%s", texts(fs))
	}
	// prose, a path, a topic string and other columns are ignored
	fs, _ = check(t, root, specWith([4]string{"`/guest/reservations`", "`loans:changed`, `some text`", "-", "`lib/x.ex`"}))
	if len(fs) != 0 {
		t.Fatalf("%s", texts(fs))
	}
}

func TestElixirResolverSkipsBuildAndDeps(t *testing.T) {
	root := fixture(t)
	write(t, root, "_build/dev/lib/x/ghost.ex", "defmodule LendingDesk.Ghost do\nend\n")
	write(t, root, "node_modules/p/ghost.ex", "defmodule LendingDesk.Ghost2 do\nend\n")
	fs, _ := check(t, root, specWith([4]string{"-", "`LendingDesk.Ghost`, `LendingDesk.Ghost2`", "-", "-"}))
	if len(fs) != 2 {
		t.Fatalf("%s", texts(fs))
	}
}

func notes2(ns []speccheck.Note) string {
	var b strings.Builder
	for _, n := range ns {
		b.WriteString(n.Text + "\n")
	}
	return b.String()
}

func TestIncompleteIndexIsNote(t *testing.T) {
	root := t.TempDir()
	write(t, root, "lib/a.ex", "defmodule LendingDesk.A do\nend\n")
	write(t, root, "lib/b.ex", "defmodule LendingDesk.B do\nend\n")
	write(t, root, "lib/c.ex", "defmodule LendingDesk.Loans do\n  def lend(a, b), do: {a, b}\nend\n")
	fs, ns := checkWith(t, root, specWith([4]string{"`LendingDesk.Loans`", "`LendingDesk.Loans.lend/2`, `LendingDesk.A.nothing/0`", "-", "-"}), newResolver(2))
	if len(fs) != 0 || len(ns) == 0 {
		t.Fatalf("%s | %s", texts(fs), notes2(ns))
	}
}

func TestOversizeFileMakesIndexIncomplete(t *testing.T) {
	root := t.TempDir()
	write(t, root, "lib/a.ex", "defmodule LendingDesk.A do\nend\n")
	write(t, root, "lib/big.ex", "defmodule LendingDesk.Big do\nend\n"+strings.Repeat("# padding padding padding\n", 50000))
	fs, ns := check(t, root, specWith([4]string{"`LendingDesk.Big`", "-", "-", "-"}))
	if len(fs) != 0 || len(ns) == 0 {
		t.Fatalf("%s | %s", texts(fs), notes2(ns))
	}
}

func TestUnreadableDirMakesIndexIncomplete(t *testing.T) {
	if os.Geteuid() == 0 || runtime.GOOS == "windows" {
		t.Skip("needs a folder that cannot be read")
	}
	root := t.TempDir()
	log := filepath.Join(t.TempDir(), "log.jsonl")
	t.Setenv("BUENZLI_CREDO_LOG", log)
	write(t, root, "lib/a.ex", "defmodule LendingDesk.A do\nend\n")
	write(t, root, "lib/locked/x.ex", "defmodule LendingDesk.Locked do\nend\n")
	if err := os.Chmod(filepath.Join(root, "lib/locked"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(root, "lib/locked"), 0o755) })
	fs, ns := check(t, root, specWith([4]string{"`LendingDesk.Locked`", "-", "-", "-"}))
	if len(fs) != 0 || len(ns) == 0 {
		t.Fatalf("%s | %s", texts(fs), notes2(ns))
	}
	data, _ := os.ReadFile(log)
	if !strings.Contains(string(data), `"outcome":"skipped"`) || !strings.Contains(string(data), `"event":"spec_phase"`) {
		t.Fatalf("no log line: %q", data)
	}
}

func TestCancelledContextIsNote(t *testing.T) {
	root := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	found, err := New().Resolve(ctx, root, speccheck.Name{Text: "LendingDesk.Nope", Kind: "module"})
	var ne *speccheck.NoteError
	if found || !errors.As(err, &ne) {
		t.Fatalf("%v %v", found, err)
	}
}

func TestStdlibRootIsNotOwnNamespace(t *testing.T) {
	root := fixture(t)
	write(t, root, "lib/mix/tasks/lend.ex", "defmodule Mix.Tasks.Lend do\n  def run(args), do: args\nend\n")
	fs, ns := check(t, root, specWith([4]string{"-", "`Mix.Project`, `Mix.Project.config/0`", "-", "-"}))
	if len(fs) != 0 || len(ns) == 0 {
		t.Fatalf("%s | %s", texts(fs), notes2(ns))
	}
	// a name in the project's own namespace is still a finding
	fs, _ = check(t, root, specWith([4]string{"-", "`LendingDesk.Typo`", "-", "-"}))
	if len(fs) != 1 {
		t.Fatalf("%s", texts(fs))
	}
}

func TestParseOneLineModuleHeredocBinary(t *testing.T) {
	root := fixture(t)
	write(t, root, "lib/lending_desk/misc.ex", `defmodule LendingDesk.Misc, do: nil

defmodule LendingDesk.Tpl do
  def render, do: """
  def fake(a)
  """

  def pack(<<a, b>>, c), do: {a, b, c}
  def real(x), do: x
end
`)
	fs, _ := check(t, root, specWith([4]string{"-", "`LendingDesk.Misc`, `LendingDesk.Tpl.render/0`, `LendingDesk.Tpl.pack/2`, `LendingDesk.Tpl.real/1`", "-", "-"}))
	if len(fs) != 0 {
		t.Fatalf("%s", texts(fs))
	}
	fs, _ = check(t, root, specWith([4]string{"-", "`LendingDesk.Tpl.fake/1`, `LendingDesk.Tpl.pack/3`", "-", "-"}))
	if len(fs) != 2 {
		t.Fatalf("%s", texts(fs))
	}
}

func TestSkipsDepsAndBuildOnlyAtRoot(t *testing.T) {
	root := fixture(t)
	write(t, root, "lib/lending_desk/deps/helper.ex", "defmodule LendingDesk.Deps.Helper do\nend\n")
	write(t, root, "lib/lending_desk/_build/tool.ex", "defmodule LendingDesk.Build.Tool do\nend\n")
	write(t, root, "deps/x/lib/ghost.ex", "defmodule LendingDesk.Ghost3 do\nend\n")
	write(t, root, ".git/x/ghost.ex", "defmodule LendingDesk.Ghost4 do\nend\n")
	fs, _ := check(t, root, specWith([4]string{"-", "`LendingDesk.Deps.Helper`, `LendingDesk.Build.Tool`", "-", "-"}))
	if len(fs) != 0 {
		t.Fatalf("nested deps and _build are project code: %s", texts(fs))
	}
	fs, _ = check(t, root, specWith([4]string{"-", "`LendingDesk.Ghost3`, `LendingDesk.Ghost4`", "-", "-"}))
	if len(fs) != 2 {
		t.Fatalf("root deps and .git are not project code: %s", texts(fs))
	}
}

func TestMonorepoStackRoot(t *testing.T) {
	root := t.TempDir()
	write(t, root, "backend/mix.exs", "defmodule LendingDesk.MixProject do\nend\n")
	write(t, root, "backend/lib/lending_desk/loans.ex", loans)
	write(t, root, "backend/docs/specs/s.md", specWith([4]string{"`LendingDesk.Loans`", "`LendingDesk.Loans.lend/3`", "-", "-"}))
	o := speccheck.Options{Stacks: map[string]stacks.Detector{Detector: setupcheck.MixRoot},
		Resolvers: []speccheck.StackResolver{{Stack: "elixir", Detect: Detector, Resolver: New()}}}
	var out, errb bytes.Buffer
	code := o.Main(t.Context(), []string{"--root", root, "backend/docs/specs/s.md"}, &out, &errb)
	if code != 1 || !strings.Contains(out.String(), "backend/docs/specs/s.md:5: SPEC-02: `LendingDesk.Loans.lend/3`") {
		t.Fatalf("%d %q %q", code, out.String(), errb.String())
	}
}

func TestDetectorNamePinned(t *testing.T) {
	var cfg struct {
		Detect string `toml:"detect"`
	}
	if _, err := toml.DecodeFile("../../stack.toml", &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Detect != Detector {
		t.Fatalf("stack.toml detect = %q, Detector = %q", cfg.Detect, Detector)
	}
}

// TestTripleQuotesInACommentOpenNoHeredoc: a comment holding `"""` (on its own line, or after code)
// opens no heredoc, so the functions after it are found.
func TestTripleQuotesInACommentOpenNoHeredoc(t *testing.T) {
	root := fixture(t)
	write(t, root, "lib/p/a.ex", "defmodule P.A do\n  # docs use \"\"\" heredocs\n  def run(x), do: x\nend\n")
	write(t, root, "lib/p/b.ex", "defmodule P.B do\n  def one(x), do: x # ends with '''\n  def two(x), do: x\n  def s, do: \"a # b\"\n  def three(x), do: x\nend\n")
	fs, ns := check(t, root, specWith([4]string{"-", "`P.A.run/1`, `P.B.one/1`, `P.B.two/1`, `P.B.s/0`, `P.B.three/1`", "-", "-"}))
	if len(fs) != 0 || len(ns) != 0 {
		t.Fatalf("%s %v", texts(fs), ns)
	}
}

// TestUnreadableDepsIsCouldNotTell: a deps/ that cannot be read is "could not tell" with one log
// line, never "deps/ is absent".
func TestUnreadableDepsIsCouldNotTell(t *testing.T) {
	if os.Geteuid() == 0 || runtime.GOOS == "windows" {
		t.Skip("needs a folder that cannot be read")
	}
	root := fixture(t)
	log := filepath.Join(t.TempDir(), "log.jsonl")
	t.Setenv("BUENZLI_CREDO_LOG", log)
	if err := os.Mkdir(filepath.Join(root, "deps"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(root, "deps"), 0o755) })
	fs, ns := check(t, root, specWith([4]string{"-", "`Phoenix.LiveView`, `Ecto.Repo`", "-", "-"}))
	if len(fs) != 0 || len(ns) == 0 || strings.Contains(notes2(ns), "deps/ is absent") || !strings.Contains(notes2(ns), "could not be read") {
		t.Fatalf("%s | %s", texts(fs), notes2(ns))
	}
	data, _ := os.ReadFile(log)
	if n := strings.Count(string(data), `"file":"deps"`); n != 1 {
		t.Fatalf("%d log lines for deps/, want 1: %q", n, data)
	}
}

const forms = `defprotocol P.Proto do
  def run(data)
  def size data
  def other(data)
end

defmodule P.Out do
  defmodule __MODULE__.In do
    def inner(a), do: a
  end

  defmodule __MODULE__.Short, do: (def brief(a), do: a)

  defmacro m(a), do: a
  defguard is_a(x) when is_integer(x)
  defguardp is_hidden(x) when is_integer(x)
  defmacrop hidden(x), do: x

  def np x, y do
    {x, y}
  end

  def multi x,
          {y, z},
          w \\ nil do
    {x, y, z, w}
  end

  def guarded x when x > 0 do
    x
  end

  def short x, do: x
  def none do
    :ok
  end

  def left <> right, do: {left, right}

  defmodule Line do def on_line(a), do: a end

  def after_line(a), do: a
end

defmodule P.OneLine do def first a, b do {a, b} end end

defprotocol P.Small, do: (def go(x))

defmodule P.Str do
  def greet "hi", name do
    name
  end

  def lit "a" do
    :ok
  end

  def paren("a"), do: 1
  def chr(?a), do: 1
  def sig ~r/a/, x do
    x
  end

  def noted # "not an argument"
  def note2 # "x", y
end

defmodule P.Heads do
  def only_head

  def long,
    do: :ok

  def flag when true, do: 1
  def tup {a, b} do {a, b} end
  def lst [h | t] do {h, t} end
  def map %{a: a} do a end
  def atom :ok do 1 end
  def pin ^x do x end
  def bin <<a, b>> do {a, b} end
  def bins <<
    a, b >>, c do
    {a, b, c}
  end
  def inside {a, :do}, b do {a, b} end
  def open %{
    a: a
  }, b do
    {a, b}
  end
  def mem x when x in [1, 2], do: x
  def words do_x, undo, when_x, anywhen do
    {do_x, undo, when_x, anywhen}
  end
end
`

func TestResolveDefinitionForms(t *testing.T) {
	root := fixture(t)
	write(t, root, "lib/p/forms.ex", forms)
	found := []string{
		"P.Proto", "P.Proto.run/1", "P.Proto.size/1", "P.Proto.other/1",
		"P.Out.In", "P.Out.In.inner/1", "P.Out.Short", "P.Out.Short.brief/1",
		"P.Out.m/1", "P.Out.is_a/1", "P.Out.np/2", "P.Out.multi/2", "P.Out.multi/3",
		"P.Out.guarded/1", "P.Out.short/1", "P.Out.none/0",
		"P.Out.Line.on_line/1", "P.Out.after_line/1", "P.OneLine.first/2",
		"P.Small", "P.Small.go/1",
		"P.Str.greet/2", "P.Str.lit/1", "P.Str.paren/1", "P.Str.chr/1", "P.Str.sig/2",
		"P.Str.noted/0", "P.Str.note2/0",
		"P.Heads.only_head/0", "P.Heads.long/0", "P.Heads.flag/0", "P.Heads.tup/1", "P.Heads.lst/1",
		"P.Heads.map/1", "P.Heads.atom/1", "P.Heads.pin/1", "P.Heads.bin/1", "P.Heads.bins/2",
		"P.Heads.inside/2", "P.Heads.open/2", "P.Heads.mem/1", "P.Heads.words/4",
	}
	for _, name := range found {
		t.Run(name, func(t *testing.T) {
			fs, ns := check(t, root, specWith([4]string{"-", "`" + name + "`", "-", "-"}))
			if len(fs) != 0 || len(ns) != 0 {
				t.Errorf("findings %q, notes %v, want none", texts(fs), ns)
			}
		})
	}
	// private, absent, and a name a nested or one-line module defines stay findings
	missing := []string{
		"P.Out.is_hidden/1", "P.Out.hidden/1", "P.Out.gone/0", "P.Out.np/1", "P.Out.inner/1",
		"P.Out.on_line/1", "P.Out.Line.after_line/1", "P.Out.left/1", "P.Out.left/2",
		"P.Str.greet/0",
	}
	for _, name := range missing {
		t.Run("missing "+name, func(t *testing.T) {
			fs, _ := check(t, root, specWith([4]string{"-", "`" + name + "`", "-", "-"}))
			if len(fs) != 1 {
				t.Errorf("findings %q, want one", texts(fs))
			}
		})
	}
}

func TestResolveUseIsANote(t *testing.T) {
	root := fixture(t)
	write(t, root, "lib/p/repo.ex", `defmodule P.Repo do
  use Ecto.Repo, otp_app: :p

  def mine(a), do: a
  defp secret(a), do: a
end

defmodule P.Line do use(Ecto.Repo) end

defmodule P.Outer do
  defmodule Inner do
    use Ecto.Repo, otp_app: :p
  end

  def used(a), do: a
end

defmodule P.Atom do
  use :gen_statem
end

defmodule P.Base do
  use __MODULE__.Helpers
end

defmodule P.Web do
  def html_helpers do
    quote do
      use Gettext, backend: P.Gettext
    end
  end

  defmacro opts do
    quote location: :keep do
      use GenServer
    end
  end
end

defmodule P.After do
  def helpers do
    quote do
      import P.X
    end
  end

  use Ecto.Repo
end

defmodule P.Var do
  use = 1
end

defmodule P.OwnDo do
  defmacro opts do
    quote location: :keep,
          generated: true
    do
      use GenServer
    end
  end
end

defmodule P.LastDo do
  defmacro opts(x) do
    quote bind_quoted: [
            x: x
          ] do
      use GenServer
    end
  end
end

defmodule P.Paren do
  defmacro opts do
    quote(
      location: :keep
    ) do
      use GenServer
    end
  end
end

defmodule P.OneLine do
  def helpers do
    quote location: :keep, do: 1
  end

  use Ecto.Repo
end
`)
	for _, name := range []string{"P.Repo.get/2", "P.Repo.mine/2", "P.Repo.secret/1", "P.Line.all/1", "P.Outer.Inner.get/2", "P.Atom.gone/0", "P.Base.gone/0", "P.After.get/2", "P.OneLine.get/2"} {
		t.Run(name, func(t *testing.T) {
			fs, ns := check(t, root, specWith([4]string{"-", "`" + name + "`", "-", "-"}))
			if len(fs) != 0 || len(ns) != 1 || !strings.Contains(ns[0].Text, "may be generated by `use`") || ns[0].Transient {
				t.Errorf("findings %q, notes %v, want one lasting `use` note", texts(fs), ns)
			}
		})
	}
	// the use of a nested module, of a quote block and a variable named use excuse nothing
	for _, name := range []string{"P.Outer.get/2", "P.Web.gone/0", "P.Var.gone/0", "P.OwnDo.gone/0", "P.LastDo.gone/0", "P.Paren.gone/0"} {
		t.Run("missing "+name, func(t *testing.T) {
			fs, ns := check(t, root, specWith([4]string{"-", "`" + name + "`", "-", "-"}))
			if len(fs) != 1 || len(ns) != 0 {
				t.Errorf("findings %q, notes %v, want one finding", texts(fs), ns)
			}
		})
	}
}

func TestElixirResolverCallback(t *testing.T) {
	root := fixture(t)
	write(t, root, "lib/lending_desk/scanner.ex", "defmodule LendingDesk.Scanner do\n  @callback scan(code :: String.t(), keyword()) ::\n              {:ok, term()} | :error\n"+
		"  @callback name :: String.t()\n  @callback ready?() :: boolean()\n  @callback long(\n              a :: term(),\n              b :: term(),\n              c :: term()\n            ) :: :ok\nend\n")
	names := "`LendingDesk.Scanner.scan/2`, `LendingDesk.Scanner.name/0`, `LendingDesk.Scanner.ready?/0`, `LendingDesk.Scanner.long/3`"
	if fs, ns := check(t, root, specWith([4]string{"-", names, "-", "-"})); len(fs) != 0 || len(ns) != 0 {
		t.Errorf("callbacks: %s %v, want nothing", texts(fs), ns)
	}
	if fs, _ := check(t, root, specWith([4]string{"-", "`LendingDesk.Scanner.scan/3`", "-", "-"})); len(fs) != 1 {
		t.Errorf("a callback with another arity: %s, want one finding", texts(fs))
	}
}
