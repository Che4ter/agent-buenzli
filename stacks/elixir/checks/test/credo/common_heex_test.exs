defmodule PhoenixGuardrails.Credo.CommonHeexTest do
  use ExUnit.Case, async: true

  alias PhoenixGuardrails.Credo.Common
  alias PhoenixGuardrails.Credo.Common.Heex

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
end
