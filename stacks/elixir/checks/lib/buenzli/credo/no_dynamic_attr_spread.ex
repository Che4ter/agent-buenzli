defmodule Buenzli.Credo.NoDynamicAttrSpread do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    explanations: [
      check: """
      A bare dynamic attribute part on a component call (`<.comp {assigns}>`,
      `<.comp {@opts}>`, `<.comp {@rest}>`, `<.comp {status_attrs(x)}>`) makes LiveView
      switch change tracking off for that component (`__changed__: nil`, see
      `phoenix_live_view/engine.ex`, "We must disable change tracking when there is a non
      empty dynamic part"): the whole component re-renders and re-sends on every change of
      its parent. Pass named attrs instead.

      Flags, in the `~H` sigils of `.ex` files and, from 0.9.0, in the `.heex` files that LiveView
      provably renders (package README, "Templates"):
      - a function-component or `<.live_component>` tag (`<.name`, `<Mod.name`) with a bare
        `{...}` part (not `name={...}`);
      - on any tag, HTML elements included, a bare `{assigns}` or
        `{Map.take/drop/merge(assigns, ...)}` part.
      Not flagged: other bare parts on HTML elements (`<div {@rest}>`, the documented
      global-attribute pattern). `{@rest}` on a component call is reported; mark a
      deliberate passthrough with `spread-ok: passthrough of declared globals`.

      Marker: `<%!-- spread-ok: <reason> --%>` on the line or in the comment block above
      it (`# spread-ok: <reason>` in Elixir).
      """
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Heex
  alias Buenzli.Credo.Common.Templates
  alias Buenzli.Credo.Common.TemplateUse
  alias Credo.IssueMeta

  @component_tag ~r/\A<(?:\.[a-z_]\w*|[A-Z][\w.]*\.[a-z_]\w*)/
  @assigns_spread ~r/\A\{\s*(?:assigns|Map\.(?:take|drop|merge)\(\s*assigns\b.*)\s*\}\z/s

  @impl true
  def run_on_all_source_files(exec, source_files, params) do
    opts = [only: &TemplateUse.live/3]
    Templates.run(exec, source_files, params, __MODULE__, opts, &super(exec, &1, params))
  end

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = Credo.SourceFile.lines(source_file)

    source_file
    |> Common.heex_texts()
    |> Enum.flat_map(fn {first, text} -> spreads(first, text) end)
    |> Enum.reject(fn {tag_line, line, _message} ->
      Common.marked_between?(lines, tag_line, line, ["spread"])
    end)
    |> Enum.map(fn {_tag_line, line, message} ->
      Common.issue(issue_meta, __MODULE__, message, line, "spread")
    end)
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  # `{tag_line, part_line, message}` per offending bare part.
  defp spreads(first, text) do
    ~r/<(?:\.|[A-Z])[\w.]*|<[a-z][\w-]*/
    |> Regex.scan(text, return: :index)
    |> Enum.flat_map(fn [{idx, len}] ->
      tag = binary_part(text, idx, len)
      component? = Regex.match?(@component_tag, tag)
      rest = binary_part(text, idx + len, byte_size(text) - idx - len)

      for {offset, expr} <- bare_parts(rest),
          message = message(component?, tag, expr),
          message != nil do
        pos = idx + len + offset
        {Heex.heex_line_at(first, text, idx), Heex.heex_line_at(first, text, pos), message}
      end
    end)
  end

  defp message(true, tag, expr),
    do:
      "#{tag} spreads #{expr}: a dynamic attribute part turns change tracking off for the " <>
        "component; pass named attrs"

  defp message(false, tag, expr) do
    if Regex.match?(@assigns_spread, expr),
      do: "#{tag} spreads #{expr}: pass named attrs, never the whole assigns"
  end

  # Bare `{...}` parts of one tag's attribute list: `{offset, expression}`. Walks to the
  # tag's closing `>` (outside quotes and braces); a bare part is a `{` at depth 0 that is
  # not the value of `name =` (blanks and line breaks around `=` are HEEx).
  defp bare_parts(rest), do: walk(rest, 0, :attrs, [], 0, nil)

  defp walk(<<>>, _off, _mode, acc, _depth, _start), do: Enum.reverse(acc)

  # inside a quoted attribute value
  defp walk(<<q, tail::binary>>, off, {:quote, q}, acc, depth, start),
    do: walk(tail, off + 1, :attrs, acc, depth, start)

  defp walk(<<_, tail::binary>>, off, {:quote, _} = mode, acc, depth, start),
    do: walk(tail, off + 1, mode, acc, depth, start)

  # inside `{...}`
  defp walk(<<"{", tail::binary>>, off, {:brace, kind, from}, acc, depth, start),
    do: walk(tail, off + 1, {:brace, kind, from}, acc, depth + 1, start)

  defp walk(<<"}", tail::binary>>, off, {:brace, kind, from}, acc, 1, start) do
    acc = if kind == :bare, do: [{from, start} | acc], else: acc
    walk(tail, off + 1, :attrs, acc, 0, nil)
  end

  defp walk(<<"}", tail::binary>>, off, {:brace, _, _} = mode, acc, depth, start),
    do: walk(tail, off + 1, mode, acc, depth - 1, start)

  defp walk(<<_, tail::binary>>, off, {:brace, _, _} = mode, acc, depth, start),
    do: walk(tail, off + 1, mode, acc, depth, start)

  # attribute list
  defp walk(<<">", _::binary>>, _off, :attrs, acc, _depth, _start), do: Enum.reverse(acc)

  defp walk(<<q, tail::binary>>, off, :attrs, acc, depth, start) when q in [?", ?'],
    do: walk(tail, off + 1, {:quote, q}, acc, depth, start)

  defp walk(<<"=", tail::binary>>, off, :attrs, acc, depth, start) do
    value = String.trim_leading(tail)
    at = off + 1 + byte_size(tail) - byte_size(value)

    case value do
      <<"{", rest::binary>> -> walk(rest, at + 1, {:brace, :value, off}, acc, 1, nil)
      _ -> walk(value, at, :attrs, acc, depth, start)
    end
  end

  defp walk(<<"{", tail::binary>>, off, :attrs, acc, _depth, _start) do
    # the expression text is recovered by slicing `tail` up to the matching brace
    expr = "{" <> take_balanced(tail, 1, "")
    walk(tail, off + 1, {:brace, :bare, off}, acc, 1, expr)
  end

  defp walk(<<_, tail::binary>>, off, :attrs, acc, depth, start),
    do: walk(tail, off + 1, :attrs, acc, depth, start)

  defp take_balanced(<<>>, _depth, acc), do: acc
  defp take_balanced(<<"}", _::binary>>, 1, acc), do: acc <> "}"
  defp take_balanced(<<"}", t::binary>>, d, acc), do: take_balanced(t, d - 1, acc <> "}")
  defp take_balanced(<<"{", t::binary>>, d, acc), do: take_balanced(t, d + 1, acc <> "{")
  defp take_balanced(<<c, t::binary>>, d, acc), do: take_balanced(t, d, acc <> <<c>>)
end
