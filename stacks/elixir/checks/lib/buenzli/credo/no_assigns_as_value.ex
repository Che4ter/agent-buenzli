defmodule Buenzli.Credo.NoAssignsAsValue do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    explanations: [
      check: """
      Handing the whole assigns map (or a `Map.take/drop/merge/put/new/...` of it) to a component as one
      attribute value (`<.x opts={assigns}>`, `<.x a={Map.take(assigns, [:b])}>`) defeats
      change tracking: the value is a new map whenever any assign changes, so the component
      re-renders on every change of its parent. Pass named attrs.

      A template call that hands the whole assigns to a function (`{panel(assigns)}`,
      `<%= panel(assigns) %>`, `{Mod.panel(assigns)}`, `{assigns |> panel() |> f()}`)
      bypasses the named attribute contract the same way. Reading one key
      (`assigns.x`, `assigns[:x]`, `Map.get(assigns, :x)`) is not flagged.

      Scans the Elixir expressions of `~H` sigils of `.ex` files and of `.heex` files (body
      `{...}`, EEx tags and `name={...}` values, any tag); comments, quoted static attribute
      values, `{...}` in the body of a `phx-no-curly-interpolation` tag and everything but EEx
      tags in `<script>`/`<style>` bodies are not code. Elixir code outside `~H` is not
      scanned: `comp(assigns)` in a function body hands the caller's assigns, `__changed__`
      included, to another function component, which keeps change tracking. The bare
      spread `{assigns}` is NoDynamicAttrSpread's.

      Marker: `<%!-- assigns-value-ok: <reason> --%>` on the line or in the comment block
      above it (`# assigns-value-ok: <reason>` in Elixir); for an attribute value, above the
      line that opens its tag (no comment fits between the attributes of a multi-line tag).
      """
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.Heex
  alias Credo.IssueMeta

  # One-key reads of assigns: not the whole map as a value.
  @key_reads [{Access, :get}, {Map, :get}, {Map, :fetch}, {Map, :fetch!}, {Map, :has_key?}]

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = Credo.SourceFile.lines(source_file)

    source_file
    |> Common.heex_texts()
    |> Enum.flat_map(&offending/1)
    |> Enum.reject(fn {from, line, _expr} ->
      Common.marked_between?(lines, from, line, ["assigns-value"])
    end)
    |> Enum.map(fn {_from, line, expr} ->
      message = "template expression #{expr} passes the whole assigns: use named attrs"
      Common.issue(issue_meta, __MODULE__, message, line, "assigns-value")
    end)
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  # `{marker_from, line, shown expression}` per template expression that passes the whole
  # assigns. An attribute value takes its marker from its tag's opening line on
  # (`Heex.attr_tag_offsets/2`).
  defp offending({first, text}) do
    expressions = Heex.heex_expressions(text)
    tags = Heex.attr_tag_offsets(text, expressions)

    for {offset, kind, code} <- expressions,
        ast = parse(kind, code),
        ast != nil,
        whole_assigns?(kind, ast) do
      line = Heex.heex_line_at(first, text, offset)
      {Heex.heex_line_at(first, text, Map.get(tags, offset, offset)), line, shown(kind, code)}
    end
  end

  # An EEx tag that opens a block (`<%= if ok?(assigns) do %>`) parses once closed.
  defp parse(kind, code) do
    case Code.string_to_quoted(code) do
      {:ok, ast} -> ast
      {:error, _} when kind == :eex -> parse_block(code)
      {:error, _} -> nil
    end
  end

  defp parse_block(code) do
    case Code.string_to_quoted(code <> "\nend") do
      {:ok, ast} -> ast
      {:error, _} -> nil
    end
  end

  defp shown(:eex, code), do: "<%= #{String.trim(code)} %>"
  defp shown(_kind, code), do: "{#{String.trim(code)}}"

  # An attribute value that is the assigns itself, or any call with the bare assigns as
  # an argument (pipes rewritten to calls first).
  defp whole_assigns?(:attr, ast) do
    assigns?(ast) or passes_assigns?(ast)
  end

  defp whole_assigns?(_kind, ast), do: passes_assigns?(ast)

  defp passes_assigns?(ast) do
    {_ast, found} =
      ast
      |> Calls.unpipe()
      |> Macro.prewalk(false, fn node, found ->
        {node, found or Enum.any?(call_args(node), &assigns?/1)}
      end)

    found
  end

  defp assigns?({:assigns, _meta, ctx}) when is_atom(ctx), do: true
  defp assigns?(_node), do: false

  # The arguments of a call node, [] for a one-key read and for anything that is not a
  # call (`assigns.x` is a call on the variable, with no argument).
  defp call_args({{:., _, [{:__aliases__, _, parts}, fun]}, _, args}) when is_list(args) do
    # `__MODULE__.Panel` or `@mod.Panel` has a non-atom part: not a one-key read.
    if Enum.all?(parts, &is_atom/1) and {Module.concat(parts), fun} in @key_reads,
      do: [],
      else: args
  end

  defp call_args({{:., _, [mod, fun]}, _, args}) when is_atom(mod) and is_list(args) do
    if {mod, fun} in @key_reads, do: [], else: args
  end

  defp call_args({{:., _, [_receiver, _fun]}, _, args}) when is_list(args), do: args
  defp call_args({{:., _, [_fun]}, _, args}) when is_list(args), do: args

  defp call_args({name, _, args} = node) when is_atom(name) and is_list(args) do
    case Calls.call_of(node, %{}) do
      {:local, _name, _arity, _line} -> args
      _ -> []
    end
  end

  defp call_args(_node), do: []
end
