defmodule Buenzli.Credo.ForWithoutKey do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [message_components: ["error", "errors"]],
    explanations: [
      check: """
      Reads the `~H` sigils of `.ex` files and, from 0.9.0, the `.heex` files that LiveView
      provably renders (package README, "Templates"); comments are
      not read. The `for_without_key` ratchet of `Buenzli.Ratchets` counts in every template.

      A HEEx comprehension over an assign (`:for={x <- @items}`) without `:key` makes
      LiveView diff by index: a prepend or removal re-sends every following row. Add
      `:key={x.id}` (or stream the list). Streams (`@streams.name`) never need a key.

      The key must be unique within the list: a duplicate raises at render
      (phoenix_live_view 1.1 and later). Use a row id, never a label or content; when no
      unique id exists, mark the site (`for-key-ok`) instead of inventing a key. An index
      is not a key.

      Known limit: only a `:for` whose source is an assign (`@name`) is checked.
      A comprehension over a local variable or a function call, and a `<%= for %>` block,
      are not (a call such as `Enum.with_index(@rows)` is still index-diffed unless it
      carries `:key`). So an inner `:for` over the outer loop's variable is not checked,
      and a marked outer block hides it.

      Templates only a controller renders are never diffed and are accepted: the `~H` of a
      `*HTML` module that calls `embed_templates`, when its
      `*Controller` is in the run and nothing but a controller names it: no other module, in
      code or in HEEx, and no `.heex` file the module does not embed (the `.heex` files beside
      and below the folders of the run's source files are read for this).
      See "Credo on changed files only" in the package README.

      Accepted without a marker: a stream (`@streams.name`, or `{dom_id, row} <- @rows`),
      a slot entry (`<:name :for>` or `:for={entry <- @name}` where the module declares
      `slot :name`, as the `table/1` and `list/1` of a generated `core_components.ex` do),
      a row that carries an `id=` directly inside a `phx-update="stream"` (or dynamic
      `phx-update={...}`) container (a stream row; `phx-update="ignore"` does not count), and
      `<.error :for={msg <- @errors}>` where the function declares `attr :errors, :list` (the
      validation messages of `input/1`, recomputed from the form field on every render, plain
      strings without identity or state), and on any tag the messages of a form field
      (`:for={error <- @form[:name].errors}`). The param `message_components:` (default
      `["error", "errors"]`) names those message components: `<.name :for={msg <- @errors}>`
      where the calling function declares `attr :errors, :list`, and a `:for={msg <- @errors}`
      inside the body of a listed component that declares `attr :errors, :list`, are accepted.

      Also accepted: a `:for={x <- @name}` (one generator, no filter) in a private component
      (`defp`) that declares `attr :name, :list` when every use of it in the file passes slot
      entries: `<.helper name={@slot}>` from a function that declares `slot :slot`, or
      `helper(assigns)` from a function that declares `slot :name`. The list then holds the
      caller's slot entries, which Phoenix.Component's own `table/1` examples iterate without a
      `:key` (`<th :for={col <- @col}>`); slot entries carry no row id. A public helper, a
      capture, another argument, a caller that rebinds `assigns`, a module with external
      templates (`embed_templates`, a `:view` module, or a LiveView or LiveComponent
      without `render/1`, which renders a colocated `.html.heex`), or one caller passing
      data keeps it reported (callers in other files are not visible).

      A list that is replaced as a whole and never patched carries
      `<%!-- for-key-ok: <reason> --%>` on the tag's line or in the comment block above it
      (the shared marker grammar, `Buenzli.Credo.Common.marked?/4`; a marker
      trailing the previous line does not count, so it never exempts the next sibling). A
      list fixed at compile time may carry a `static-for: <reason>` comment (an alias of
      `for-key-ok`), the reason starting with one of a closed set: `declaration` (tabs,
      columns), `slot entries`, `fixed options` or `stream`. A list that changes at runtime,
      whatever its source, takes `:key` with a unique row id, or the marker when no unique id
      exists.
      """,
      params: [
        message_components:
          "Names of message components (`<.name :for={msg <- @errors}>`, or a `:for` over `@errors` in their body; `attr :errors, :list` declared) whose plain-string lists need no `:key`."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.ControllerTemplates
  alias Buenzli.Credo.Common.Heex
  alias Buenzli.Credo.Common.Slots
  alias Buenzli.Credo.Common.Templates
  alias Buenzli.Credo.Common.TemplateUse
  alias Credo.Check.Params
  alias Credo.IssueMeta

  # HEEx allows blanks and line breaks around `=`
  @for_start ~r/:for\s*=\s*\{/

  @impl true
  def run_on_all_source_files(exec, source_files, params) do
    opts = [only: &TemplateUse.live/3]

    Templates.run(exec, source_files, params, __MODULE__, opts, fn files ->
      ControllerTemplates.with_templates(exec, files, params, &super(exec, files, &1))
    end)
  end

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []),
    do: ControllerTemplates.run_unless_only(params, source_file, &scan/2)

  defp scan(source_file, params) do
    issue_meta = IssueMeta.for(source_file, params)
    marker_lines = Credo.SourceFile.lines(source_file)

    decls = Slots.declared_slots(source_file)

    ctx = %{
      marker_lines: marker_lines,
      decls: decls,
      messages: params |> Params.get(:message_components, __MODULE__) |> message_names(),
      slot_fed: slot_fed(source_file, decls)
    }

    source_file
    |> Common.heex_texts()
    |> Enum.flat_map(fn {first, text} -> issues(first, text, issue_meta, ctx) end)
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  defp issues(first, text, issue_meta, ctx) do
    decl = Slots.declarations_at(ctx.decls, first)

    text
    |> flagged_offsets(decl, ctx)
    |> Enum.map(fn {for_at, tag_at} ->
      {Heex.heex_line_at(first, text, for_at), Heex.heex_line_at(first, text, tag_at)}
    end)
    |> Enum.reject(fn {for_line, tag_line} ->
      Common.marked?(ctx.marker_lines, tag_line, ["for-key"], previous_line: false) or
        Common.marked?(ctx.marker_lines, for_line, ["for-key"], previous_line: false)
    end)
    |> Enum.map(fn {line_no, _tag_line} ->
      format_issue(issue_meta,
        message:
          "`:for` over an assign without `:key`: add `:key={row.id}` (a unique row id, never a " <>
            "label or content: a duplicate raises at render), stream the list, or mark it when no " <>
            "unique id exists: `<%!-- for-key-ok: <reason> --%>`.",
        trigger: ":for",
        line_no: line_no
      )
    end)
  end

  # Byte offsets of each `:for={…}` over an assign whose tag has no `:key`.
  defp flagged_offsets(text, decl, ctx) do
    @for_start
    |> Regex.scan(text, return: :index)
    |> Enum.flat_map(fn [{start, len}] ->
      tag_at = tag_start(text, start)
      tag = tag_from(text, tag_at)
      expr = for_expression(text, start + len)

      if over_assign?(expr) and not slot_tag?(tag) and not Regex.match?(~r/:key\s*=/, tag) and
           not Slots.slot_source?(expr, decl.slots) and
           not (stream_row?(tag) and stream_container?(enclosing_tag(text, tag_at))) and
           not message_list?(expr, tag, decl, ctx.messages) and
           not Slots.slot_source?(expr, slot_fed_attrs(decl, ctx.slot_fed)) do
        [{start, tag_at}]
      else
        []
      end
    end)
  end

  defp tag_start(text, pos), do: last_index(binary_part(text, 0, pos), "<") || 0

  # The opening tag from `at` to the next `>` outside braces.
  defp tag_from(text, at) do
    rest = binary_part(text, at, byte_size(text) - at)
    binary_part(rest, 0, tag_end(rest, 0, 0, byte_size(rest)))
  end

  # A row with its own DOM id is a stream row when its parent is a stream container.
  defp stream_row?(tag), do: Regex.match?(~r/\sid\s*=/, tag)

  # `phx-update="stream"` or a dynamic `phx-update={...}` (`ignore`, `append` are not).
  defp stream_container?(nil), do: false
  defp stream_container?(tag), do: Regex.match?(~r/\sphx-update\s*=\s*("stream"|\{)/, tag)

  # `<.error :for={msg <- @errors}>` (a listed message component), or a `:for` over `@errors`
  # in the body of a listed one: the function declares `attr :errors, :list`.
  defp message_list?(expr, tag, decl, names) do
    MapSet.member?(decl.attrs, {:errors, :list}) and Regex.match?(~r/<-\s*@errors\s*$/, expr) and
      (message_tag?(tag, names) or Atom.to_string(Map.get(decl, :name, :"")) in names)
  end

  defp message_tag?(tag, names) do
    case Regex.run(~r/\A<\.([a-z_][a-zA-Z0-9_]*[?!]?)[\s\/>]/, tag) do
      [_, name] -> name in names
      _ -> false
    end
  end

  defp message_names(names), do: names |> List.wrap() |> Enum.map(&to_string/1)

  # The attrs of the enclosing private function that every use in the file feeds with slot
  # entries (`slot_fed/2`).
  defp slot_fed_attrs(decl, slot_fed) do
    case Map.get(decl, :name) do
      nil -> MapSet.new()
      name -> Map.get(slot_fed, name, MapSet.new())
    end
  end

  # `%{fun => MapSet of attr names}`: for each `defp` that declares `attr :a, :list`, the
  # attrs every use in the file passes slot entries to: a `<.fun a={@s}>` tag in a function
  # that declares `slot :s`, or `fun(assigns)` (piped too) from a function that declares
  # `slot :a`. Any other use (a capture, another argument, a tag without the attr or with
  # another value, a mention inside HEEx code) counts against it; no use at all, or a module
  # with external templates (which may call the helper), exempts nothing.
  defp slot_fed(source_file, decls) do
    # a name defined more than once in the file (two modules) is left out
    names = decls |> Enum.map(&Map.get(&1, :name)) |> Enum.frequencies()

    candidates =
      for %{kind: :defp, name: name, attrs: attrs} <- decls,
          names[name] == 1,
          list = for({a, :list} <- attrs, do: a),
          list != [],
          into: %{},
          do: {name, list}

    ast = Credo.Code.ast(source_file)

    if candidates == %{} or Common.external_templates?(ast, Aliases.aliases(ast)) do
      %{}
    else
      uses =
        ast
        |> uses(Map.keys(candidates) |> MapSet.new(), decls)
        |> Enum.group_by(&elem(&1, 0), &elem(&1, 1))

      Map.new(candidates, fn {name, attrs} ->
        {name, fed_attrs(attrs, Map.get(uses, name, []))}
      end)
    end
  end

  defp fed_attrs(_attrs, []), do: MapSet.new()

  defp fed_attrs(attrs, uses),
    do: attrs |> Enum.filter(fn a -> Enum.all?(uses, &feeds_slot?(&1, a)) end) |> MapSet.new()

  defp feeds_slot?({:tag, tag, slots}, attr) do
    case Regex.run(~r/\s#{attr}\s*=\s*\{\s*@([a-z_][a-zA-Z0-9_]*)\s*\}/, tag) do
      [_, slot] -> Enum.any?(slots, &(Atom.to_string(&1) == slot))
      _ -> false
    end
  end

  defp feeds_slot?({:plain, slots}, attr), do: MapSet.member?(slots, attr)
  defp feeds_slot?(:other, _attr), do: false

  # Every use of a candidate name as `{name, use}`; a def head is not a use.
  defp uses(ast, names, decls) do
    {_, acc} =
      ast
      |> Calls.unpipe()
      |> Macro.prewalk([], fn
        {kind, _, [_head, body]}, acc when kind in [:def, :defp] ->
          # a body that rebinds `assigns` (`assigns = assign(assigns, :a, rows)`) may feed
          # data under a slot's name: its uses never count as slot-fed
          ctx = if rebinds_assigns?(body), do: :rebound, else: decls
          {_, inner} = Macro.prewalk(body, acc, &use_node(&1, &2, names, ctx))
          {nil, inner}

        node, acc ->
          use_node(node, acc, names, decls)
      end)

    acc
  end

  # A binding of `assigns` anywhere in the body: the left side of `=`, a `<-` head (`with`,
  # `for`) or a clause head (`case`, `receive`, `fn`); a pinned `^assigns` binds nothing.
  defp rebinds_assigns?(body) do
    {_, found} =
      Macro.prewalk(body, false, fn
        _node, true -> {nil, true}
        {op, _, [pattern, _]} = node, _ when op in [:=, :<-] -> {node, binds_assigns?(pattern)}
        {:->, _, [heads, _]} = node, _ when is_list(heads) -> {node, binds_assigns?(heads)}
        # a `cond` head is a condition, not a pattern: only its bodies can rebind
        {:cond, _, [[do: clauses]]}, _ when is_list(clauses) -> {cond_bodies(clauses), false}
        node, acc -> {node, acc}
      end)

    found
  end

  defp cond_bodies(clauses),
    do: {:__block__, [], for({:->, _, [_head, body]} <- clauses, do: body)}

  defp binds_assigns?(pattern) do
    {_, found} =
      Macro.prewalk(pattern, false, fn
        {:^, _, _}, acc -> {nil, acc}
        {:when, _, args}, acc when is_list(args) -> {Enum.drop(args, -1), acc}
        {:assigns, _, ctx} = node, _ when is_atom(ctx) -> {node, true}
        node, acc -> {node, acc}
      end)

    found
  end

  defp slots_at(:rebound, _line), do: MapSet.new()
  defp slots_at(decls, line), do: Slots.declarations_at(decls, line || 1).slots

  defp use_node({:sigil_H, meta, [{:<<>>, _, [text]}, _]} = node, acc, names, decls)
       when is_binary(text) do
    slots = slots_at(decls, meta[:line])
    {node, heex_uses(Heex.blank_heex_comments(text), names, slots) ++ acc}
  end

  defp use_node({:&, _, [{:/, _, [{name, _, ctx}, _]}]}, acc, names, _decls)
       when is_atom(name) and is_atom(ctx) do
    {nil, add_use(acc, names, name, :other)}
  end

  defp use_node({{:., _, [{:__MODULE__, _, _}, name]}, _, _} = node, acc, names, _decls)
       when is_atom(name) do
    {node, add_use(acc, names, name, :other)}
  end

  defp use_node({name, meta, [{:assigns, _, ctx}]} = node, acc, names, decls)
       when is_atom(name) and is_atom(ctx) do
    {node, add_use(acc, names, name, {:plain, slots_at(decls, meta[:line])})}
  end

  defp use_node({name, _, args} = node, acc, names, _decls)
       when is_atom(name) and is_list(args) do
    {node, add_use(acc, names, name, :other)}
  end

  defp use_node(node, acc, _names, _decls), do: {node, acc}

  defp add_use(acc, names, name, use),
    do: if(MapSet.member?(names, name), do: [{name, use} | acc], else: acc)

  # In a template: each `<.name ...>` tag is a use with its tag text, `{name(assigns)}` a
  # plain use; any other mention of the name (another call, a capture) counts against it.
  defp heex_uses(text, names, slots) do
    Enum.flat_map(names, fn name ->
      word = Regex.escape(Atom.to_string(name))

      tags =
        ~r/<\.#{word}(?=[\s\/>])/
        |> Regex.scan(text, return: :index)
        |> Enum.map(fn [{at, _}] -> {name, {:tag, tag_from(text, at), slots}} end)

      # `<.name` and `</.name` are not mentions (the `.` before the name)
      plain = length(Regex.scan(~r/(?<![\w.])#{word}\(\s*assigns\s*\)/, text))
      mentions = length(Regex.scan(~r/(?<![\w.])#{word}(?![\w?!])/, text))

      tags ++
        List.duplicate({name, {:plain, slots}}, plain) ++
        List.duplicate({name, :other}, mentions - plain)
    end)
  end

  @void ~w(area base br col embed hr img input link meta source track wbr)

  # The opening tag text of the nearest element still open at `at`, or nil.
  defp enclosing_tag(text, at) do
    head = binary_part(text, 0, at)

    case open_tags(head, []) do
      [{_name, tag} | _] -> tag
      [] -> nil
    end
  end

  defp open_tags("", stack), do: stack

  defp open_tags(<<"<%", rest::binary>>, stack), do: open_tags(skip_eex(rest), stack)

  defp open_tags(<<"<!--", rest::binary>>, stack), do: open_tags(skip_past(rest, "-->"), stack)

  defp open_tags(<<"</", rest::binary>>, stack) do
    {name, rest} = take_name(rest)
    open_tags(rest, pop_to(stack, name))
  end

  defp open_tags(<<"<", c, _::binary>> = all, stack)
       when c in ?a..?z or c in ?A..?Z or c in [?., ?:] do
    <<"<", rest::binary>> = all
    {name, _} = take_name(rest)
    len = tag_end(rest, 0, 0, byte_size(rest))
    tag = "<" <> binary_part(rest, 0, len)
    skip = min(len + 1, byte_size(rest))
    after_tag = binary_part(rest, skip, byte_size(rest) - skip)

    cond do
      String.ends_with?(tag, "/") or name in @void -> open_tags(after_tag, stack)
      # a raw-text element: its body is not markup (`if (a<b)`), so skip to its end tag
      name in ~w(script style) -> open_tags(skip_past(after_tag, "</" <> name <> ">"), stack)
      true -> open_tags(after_tag, [{name, tag} | stack])
    end
  end

  defp open_tags(<<_, rest::binary>>, stack), do: open_tags(rest, stack)

  defp skip_eex(rest), do: skip_past(rest, "%>")

  defp skip_past(rest, terminator) do
    case :binary.split(rest, terminator) do
      [_, after_it] -> after_it
      _ -> ""
    end
  end

  defp take_name(rest) do
    [name | _] = Regex.run(~r/\A[A-Za-z0-9_.:\-]*/, rest)
    {name, binary_part(rest, byte_size(name), byte_size(rest) - byte_size(name))}
  end

  defp pop_to(stack, name) do
    case Enum.find_index(stack, fn {n, _} -> n == name end) do
      nil -> stack
      i -> Enum.drop(stack, i + 1)
    end
  end

  # `<:slot :for={…}>` repeats a slot entry, not a row.
  defp slot_tag?(tag), do: String.starts_with?(tag, "<:")

  defp tag_end(_rest, i, _depth, size) when i >= size, do: size

  defp tag_end(rest, i, depth, size) do
    case :binary.at(rest, i) do
      ?{ -> tag_end(rest, i + 1, depth + 1, size)
      ?} -> tag_end(rest, i + 1, max(depth - 1, 0), size)
      ?> when depth == 0 -> i
      _ -> tag_end(rest, i + 1, depth, size)
    end
  end

  # The code between the braces that open just before `start`.
  defp for_expression(text, start) do
    rest = binary_part(text, start, byte_size(text) - start)
    len = brace_end(rest, 0, 1, byte_size(rest))
    binary_part(rest, 0, len)
  end

  defp brace_end(_rest, i, _depth, size) when i >= size, do: size

  defp brace_end(rest, i, depth, size) do
    case :binary.at(rest, i) do
      ?{ -> brace_end(rest, i + 1, depth + 1, size)
      ?} when depth == 1 -> i
      ?} -> brace_end(rest, i + 1, depth - 1, size)
      _ -> brace_end(rest, i + 1, depth, size)
    end
  end

  defp over_assign?(expr) do
    case String.split(expr, "<-", parts: 2) do
      [_, source] ->
        source = String.trim(source)

        String.starts_with?(source, "@") and not String.starts_with?(source, "@streams") and
          not stream_pattern?(expr) and not field_errors?(source)

      _ ->
        false
    end
  end

  # A component iterating a stream it received as an attr (`{dom_id, row} <- @rows`):
  # the stream owns the row ids.
  defp stream_pattern?(expr), do: Regex.match?(~r/^\s*\{\s*dom_id\s*,/, expr)

  # `@form[:name].errors`: the messages of a form field, recomputed on every render, without
  # identity or state (as `<.error :for={msg <- @errors}>`).
  defp field_errors?(source), do: Regex.match?(~r/\A@\w+\[[^\]]+\]\.errors\z/, source)

  defp last_index(string, char) do
    case :binary.matches(string, char) do
      [] -> nil
      matches -> matches |> List.last() |> elem(0)
    end
  end
end
