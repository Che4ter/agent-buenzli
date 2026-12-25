defmodule Buenzli.Credo.CommonHeexTest do
  use ExUnit.Case, async: true

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Heex

  defp texts(code, file \\ "lib/x.ex"),
    do: code |> Credo.SourceFile.parse(file) |> Common.heex_texts()

  test "an HTML comment is blanked, offsets and newlines kept" do
    html = "<!-- <div phx-click=\"x\">\n</div> -->\n<p>a</p>"
    code = "defmodule A do\n  def f(assigns), do: ~H\"\"\"\n#{html}\n\"\"\"\nend\n"

    assert [{3, text}] = texts(code)
    refute text =~ "phx-click"
    assert byte_size(text) == byte_size(html <> "\n")
    assert length(String.split(text, "\n")) == length(String.split(html <> "\n", "\n"))
    assert text =~ "<p>a</p>"
  end

  test "a .heex file is scanned from line 1 with its HTML comments blanked" do
    assert [{1, text}] = texts("<!-- <b phx-click=\"x\"> -->\n<i></i>\n", "lib/x.html.heex")
    refute text =~ "phx-click"
    assert text =~ "<i></i>"
  end

  test "a ~H with ''' delimiters starts one line below the sigil, like \"\"\"" do
    code = "defmodule A do\n  def f(assigns), do: ~H'''\n<p>a</p>\n'''\nend\n"
    assert [{3, "<p>a</p>\n"}] = texts(code)
  end

  test "a non-binary sigil part keeps the line count and does not drop its width" do
    parts = ["<p>", {:foo, [], [{:bar, [], nil}]}, "</p>\n<i></i>\n"]
    text = Heex.sigil_text(parts)

    assert text =~ "<p>"
    assert text =~ "</p>\n<i></i>\n"
    assert byte_size(text) > byte_size("<p></p>\n<i></i>\n")
    assert length(String.split(text, "\n")) == 3
  end

  test "heex_expressions: body, EEx and attribute values with their offsets; static text skipped" do
    text =
      ~S[<.x a={@a} {@rest} title="{no}">{b("}")}<%= c %><%# d %><script>{e}</script></.x>]

    assert Heex.heex_expressions(text) == [
             {6, :attr, "@a"},
             {32, :body, ~S[b("}")]},
             {40, :eex, " c "}
           ]

    for {offset, _kind, _code} <- Heex.heex_expressions(text),
        do: assert(binary_part(text, offset, 1) in ["{", "<"])
  end

  test "heex_expressions with spreads: true lists the bare {...} attribute parts too" do
    text = ~S[<.x a={@a} {@rest} title="{no}">{b}</.x>]

    assert Heex.heex_expressions(text, spreads: true) == [
             {6, :attr, "@a"},
             {11, :spread, "@rest"},
             {32, :body, "b"}
           ]
  end

  test "expression_ast: parsing writes no warning" do
    # per process: the stderr of the VM also holds the warnings of the tests that run beside this one
    {result, diagnostics} =
      Code.with_diagnostics(fn ->
        # closed with `end`, an `fn` opener parses with an empty clause body, which warns
        Heex.expression_ast(:eex, " fn f -> ")
      end)

    assert {:fn, _, _} = result
    assert diagnostics == []
  end

  test "expression_ast: an EEx block opener parses once closed, other broken code is nil" do
    assert {:@, _, [{:x, _, _}]} = Heex.expression_ast(:body, "@x")
    assert {:if, _, _} = Heex.expression_ast(:eex, " if @x do ")
    assert Heex.expression_ast(:body, "if @x do") == nil
    assert Heex.expression_ast(:eex, " {:ok, v} -> ") == nil
  end

  # A check reads HEEx through `Common.heex_texts`: comments blanked, the line of a one-line
  # `~H` right, `.heex` files included. These read the `~H` node themselves, each for a reason.
  @reads_sigil_itself %{
    "credo/common/calls.ex" => "asks only whether a function renders",
    "credo/common/controller_templates.ex" => "needs the module that holds the sigil",
    "credo/common/heex.ex" => "is the shared reader",
    "credo/common/render.ex" => "needs the function body that holds the sigil",
    "credo/component_without_attrs.ex" => "needs the function that holds the sigil",
    "credo/for_without_key.ex" => "slot feeding needs the function that holds the sigil",
    "credo/size_guard.ex" => "counts the lines of a template, comments included"
  }

  test "only the listed files read :sigil_H themselves" do
    root = Path.expand("../../lib/buenzli", __DIR__)

    found =
      for file <- Path.wildcard(Path.join(root, "**/*.ex")),
          File.read!(file) =~ ~r/\{:sigil_H\b/,
          do: Path.relative_to(file, root)

    assert Enum.sort(found) == @reads_sigil_itself |> Map.keys() |> Enum.sort()
  end
end
