defmodule Buenzli.Credo.ForBlockWithoutKey do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    explanations: [
      check: """
      A block comprehension in HEEx (`<%= for x <- @xs do %>` or `<% for ... do %>`)
      cannot carry `:key`, so LiveView diffs it by index: a prepend or removal re-sends
      every following row. Use `<tag :for={x <- @xs} :key={x.id}>` instead (ForWithoutKey
      checks the attribute form). Convert to `:for` only when the block renders one root
      element: later siblings that read the loop variable break the rewrite. The key must be
      unique within the list (a duplicate raises at render): use a row id, never a label or
      content; when no unique id exists, mark the site instead of inventing a key.

      Scans `~H` sigils in `.ex` files and whole `.heex` files. A block `for` with one generator
      over a slot declared on the same function (`slot :action` and `for a <- @action do`, as
      `mix phx.new` generates for a table's actions) is accepted: slot entries are fixed by the
      caller's markup.
      Marker: `<%!-- for-ok: <reason> --%>` on the line or in the comment block above it.
      """
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Slots
  alias Credo.IssueMeta

  @block_for ~r/<%=?\s*for\s/

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = Credo.SourceFile.lines(source_file)
    decls = Slots.declared_slots(source_file)

    source_file
    |> Common.heex_texts()
    |> Enum.flat_map(&block_for_lines(&1, decls))
    |> Enum.uniq()
    |> Enum.sort()
    |> Enum.reject(&Common.marked?(lines, &1, ["for"]))
    |> Enum.map(fn no ->
      Common.issue(
        issue_meta,
        __MODULE__,
        "a block `for` cannot carry :key; convert to `:for={...}` with `:key={row.id}` (a unique " <>
          "row id, never a label or content: a duplicate raises at render) only when the block " <>
          "renders one root element, or mark it when no unique id exists: " <>
          "`<%!-- for-ok: <reason> --%>`",
        no,
        "for"
      )
    end)
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  # Line of each block `for`, matched on the whole text so a `for` split from its `<%=`
  # across lines is found too.
  defp block_for_lines({first, text}, decls) do
    slots = Slots.declarations_at(decls, first).slots

    for [{idx, len}] <- Regex.scan(@block_for, text, return: :index),
        not slot_loop?(text, idx + len, slots) do
      first + length(String.split(binary_part(text, 0, idx), "\n")) - 1
    end
  end

  # `<%= for action <- @action do %>` over a declared slot: the generated `table/1` shape.
  defp slot_loop?(text, from, slots) do
    rest = binary_part(text, from, byte_size(text) - from)

    case Regex.run(~r/\A(.*?)\s+do\s*%>/s, rest) do
      [_, expr] -> Slots.slot_source?(expr, slots)
      _ -> false
    end
  end
end
