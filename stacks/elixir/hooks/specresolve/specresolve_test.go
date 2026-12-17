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
	fs, ns := check(t, root, specWith([4]string{"`LendingDeskWeb.GuestLive.Show`", "`mount/3`, `handle_event/3`, `mount/9`", "-", "-"}))
	if len(fs) != 1 || !strings.Contains(fs[0].Text, "mount/9") || len(ns) != 0 {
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
