defmodule PhoenixGuardrails.Credo.NoAssignsAsValue do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    explanations: [
      check: """
      Handing the whole assigns map (or a `Map.take/drop/merge/put/new/...` of it) to a component as one
      attribute value (`<.x opts={assigns}>`, `<.x a={Map.take(assigns, [:b])}>`) defeats
      change tracking: the value is a new map whenever any assign changes, so the component
      re-renders on every change of its parent. Pass named attrs.

      A direct template call such as `{panel(assigns)}` bypasses the named attribute contract.

      Scans `~H` sigils of `.ex` files and `.heex` files, any tag. Elixir code outside `~H`
      is not scanned: `comp(assigns)` in a function body hands the caller's assigns,
      `__changed__` included, to another function component, which keeps change tracking.
      The bare spread `{assigns}` is NoDynamicAttrSpread's.

      Marker: `<%!-- assigns-value-ok: <reason> --%>` on the line or in the comment block
      above it (`# assigns-value-ok: <reason>` in Elixir).
      """
    ]

  alias PhoenixGuardrails.Credo.Common
  alias PhoenixGuardrails.Credo.Common.Heex
  alias Credo.IssueMeta

  @assigns_value ~r/\A\{\s*(?:assigns|Map\.(?:take|drop|merge|put|new|delete|reject|filter|update)\(\s*assigns\b.*)\s*\}\z/s

  @template_call ~r/\{\s*[a-z_][\w]*[!?]?\s*\(\s*assigns\s*\)\s*\}/

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = Credo.SourceFile.lines(source_file)

    source_file
    |> Common.heex_texts()
    |> Enum.flat_map(fn {first, text} -> values(first, text) ++ calls(first, text) end)
    |> Enum.reject(fn {line, _expr} ->
      Common.marked_between?(lines, line, line, ["assigns-value"])
    end)
    |> Enum.map(fn {line, expr} ->
      message = "template expression #{expr} passes the whole assigns: use named attrs"
      Common.issue(issue_meta, __MODULE__, message, line, "assigns-value")
    end)
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  defp calls(first, text) do
    for [{index, length}] <- Regex.scan(@template_call, text, return: :index) do
      {Heex.heex_line_at(first, text, index), binary_part(text, index, length)}
    end
  end

  # `{line, expression}` per `name={...}` attribute value that is the whole assigns.
  defp values(first, text) do
    ~r/[\w:.-]=\{/
    |> Regex.scan(text, return: :index)
    |> Enum.flat_map(fn [{idx, len}] ->
      rest = binary_part(text, idx + len - 1, byte_size(text) - idx - len + 1)
      expr = take_balanced(rest, 0, "")

      if Regex.match?(@assigns_value, expr),
        do: [{Heex.heex_line_at(first, text, idx), expr}],
        else: []
    end)
  end

  # The `{...}` expression at the start of `text`, braces balanced.
  defp take_balanced(<<>>, _depth, acc), do: acc

  defp take_balanced(<<"\"", t::binary>>, d, acc) do
    {str, rest} = take_string(t, "\"")
    take_balanced(rest, d, acc <> str)
  end

  defp take_balanced(<<"}", _::binary>>, 1, acc), do: acc <> "}"
  defp take_balanced(<<"}", t::binary>>, d, acc), do: take_balanced(t, d - 1, acc <> "}")
  defp take_balanced(<<"{", t::binary>>, d, acc), do: take_balanced(t, d + 1, acc <> "{")
  defp take_balanced(<<c, t::binary>>, d, acc), do: take_balanced(t, d, acc <> <<c>>)

  # A double-quoted string literal (opening quote already consumed), braces inside ignored.
  defp take_string(<<>>, acc), do: {acc, <<>>}
  defp take_string(<<"\\", c, t::binary>>, acc), do: take_string(t, acc <> <<"\\", c>>)
  defp take_string(<<"\"", t::binary>>, acc), do: {acc <> "\"", t}
  defp take_string(<<c, t::binary>>, acc), do: take_string(t, acc <> <<c>>)
end
