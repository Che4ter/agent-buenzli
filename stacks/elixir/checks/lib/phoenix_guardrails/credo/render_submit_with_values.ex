defmodule PhoenixGuardrails.Credo.RenderSubmitWithValues do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    explanations: [
      check: """
      Fill forms through `form(view, selector, data)` and submit with `render_submit/1`
      (TEST-16): `form/3` raises on a field the markup lacks, so a renamed input fails the test.
      A `render_submit` that carries values (`render_submit(element, values)` with a map or a
      variable, or the `render_submit(view, "event", values)` form) sends them without that check
      and is reported. `render_submit(view, "event")`, whose second argument is an event name
      literal, carries no values and is not. The qualified `Phoenix.LiveViewTest.render_submit/2,3`
      (also through an alias) is read like the imported call.

      Scope it to the test files with Credo's `files:`. Existing sites are held by the per-file count in
      `config/guardrails_baseline.exs` (key `RenderSubmitWithValues`), which only falls. There is
      no marker kind: a test that needs the event form (a handler with no form in the markup)
      stays in the baseline until it is rewritten.

      `render_change` is out of scope; TEST-16 names it, but its values are the hand-typed
      change payload of a single field, which `form/3` data cannot replace one for one.
      """
    ]

  alias PhoenixGuardrails.Credo.Common
  alias PhoenixGuardrails.Credo.Common.Aliases
  alias PhoenixGuardrails.Credo.Common.Calls

  @doc false
  @impl true
  def run(%SourceFile{} = source_file, params) do
    issue_meta = IssueMeta.for(source_file, params)

    ast = SourceFile.ast(source_file)

    ast
    |> Calls.unpipe()
    |> sites(Aliases.aliases(ast))
    |> Enum.map(fn {line, message} ->
      Common.issue(issue_meta, __MODULE__, message, line, "render_submit")
    end)
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  defp sites(ast, aliases) do
    {_ast, acc} =
      Macro.prewalk(ast, [], fn
        {:render_submit, meta, [_target, _second | _] = args} = node, acc ->
          {node, hit(args, meta[:line], acc)}

        {{:., _, [_mod, :render_submit]}, meta, [_target, _second | _] = args} = node, acc ->
          if live_view_test?(node, aliases),
            do: {node, hit(args, meta[:line], acc)},
            else: {node, acc}

        node, acc ->
          {node, acc}
      end)

    Enum.reverse(acc)
  end

  defp live_view_test?(node, aliases) do
    match?({:remote, "Phoenix.LiveViewTest", :render_submit, _, _}, Calls.call_of(node, aliases))
  end

  # `render_submit(view, "event")` names an event and carries no values.
  defp hit([_view, event], _line, acc) when is_binary(event), do: acc
  defp hit(args, line, acc), do: [{line, message(args)} | acc]

  defp message([_view, _event, _values]),
    do:
      "TEST-16: render_submit(view, event, values) bypasses form/3; " <>
        "fill the form with form(view, selector, data) |> render_submit()"

  defp message(_args),
    do:
      "TEST-16: render_submit with values bypasses form/3's field check; " <>
        "pass the data to form(view, selector, data) and call render_submit/1"
end
