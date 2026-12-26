defmodule Buenzli.Credo.PhxClickOnlyOnButtonOrLink do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [allowed_tags: ~w(button a input select textarea summary)],
    explanations: [
      check: """
      `phx-click` only on a `button` or an `a` (A11Y-03): a `div`, `span` or `tr` with a click
      binding cannot be reached by keyboard and has no role for a screen reader.

      Scans every `~H` sigil of an `.ex` file and, from 0.9.0, every `.heex` file for an HTML tag
      with a `phx-click` attribute whose tag is not in `allowed_tags` (default: the native controls
      `button a input select textarea summary`). Component calls (`<.link phx-click>`,
      `<Mod.comp phx-click>`) are not reported: the component decides what it renders.
      `phx-click-away` and the other `phx-click-*` attributes are not `phx-click`.

      A tag outside `allowed_tags` is accepted when it is made operable on its own: it carries
      `role="button"` (also `role={"button"}`) and a key binding, and either the binding is a
      window binding (`phx-window-keydown`, `phx-window-keyup`) or the tag has a non-negative
      literal `tabindex` (`tabindex="0"`, `tabindex={0}`) next to `phx-keydown` or `phx-keyup`,
      so it takes focus. `phx-key` alone is only a filter and does not count; `tabindex="-1"`
      or a non-literal `tabindex` does not count either.

      A wrapper of a native control the keyboard reaches is accepted too, since that control's
      click lands on the wrapper: an element around a `<button>`, and a `<label>` around a
      literal `type="radio"` or `type="checkbox"` input. The control has no literal
      `type="submit"` or `"reset"` and no `tabindex="-1"`. Neither it nor an element between it
      and the wrapper has its own `phx-click`, `:if`, `:for`, `disabled`, `hidden` or the class
      `hidden`, and it sits in no `<template>` and no EEx `if`, `for` or `case` block. A
      component (`<.button>`) is not looked into.

      Existing sites are held by the per-file count in `config/buenzli_baseline.exs` (key
      `PhxClickOnlyOnButtonOrLink`), which only falls; there is no marker kind.

      Params: `allowed_tags`. Scope the check with Credo's `files:` (the web layer).
      """,
      params: [allowed_tags: "HTML tags that may carry `phx-click`."]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Heex
  alias Buenzli.Credo.Common.Templates

  @doc false
  @impl true
  def run_on_all_source_files(exec, source_files, params),
    do: Templates.run(exec, source_files, params, __MODULE__, &super(exec, &1, params))

  @doc false
  @impl true
  def run(%SourceFile{} = source_file, params) do
    allowed = Params.get(params, :allowed_tags, __MODULE__)
    issue_meta = IssueMeta.for(source_file, params)

    source_file
    |> Common.heex_texts()
    |> Enum.flat_map(fn {first, text} -> sites(first, text, allowed) end)
    |> Enum.map(fn {line, tag} ->
      Common.issue(
        issue_meta,
        __MODULE__,
        "A11Y-03: phx-click on <#{tag}>; use a <button> or <a> " <>
          "(keyboard and screen-reader access)",
        line,
        "phx-click"
      )
    end)
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  # `{line, tag}` per `phx-click` attribute on an HTML tag outside `allowed`.
  defp sites(first, text, allowed) do
    ~r/<[a-z][\w-]*/
    |> Regex.scan(text, return: :index)
    |> Enum.flat_map(fn [{idx, len}] ->
      tag = binary_part(text, idx + 1, len - 1)

      if tag in allowed,
        do: [],
        else: clicks(first, text, idx + len, tag)
    end)
  end

  defp clicks(first, text, from, tag) do
    masked = Heex.heex_masked_attrs(text, from)

    if operable?(text, from, masked) or wraps_control?(tag, text, from) do
      []
    else
      for [{pos, _}] <-
            Regex.scan(~r/(?<![\w:.@-])phx-click\s*=/, masked, return: :index) do
        {Heex.heex_line_at(first, text, from + pos), tag}
      end
    end
  end

  # A click on a native control inside, with no nearer `phx-click`, reaches the wrapper's
  # binding (LiveView dispatches to the closest one), so the keyboard reaches it too.
  defp wraps_control?(tag, text, from) do
    case Heex.element_body(text, tag, from) do
      {start, stop} -> holds_control?(tag, binary_part(text, start, stop - start))
      nil -> false
    end
  end

  defp holds_control?(wrapper, body) do
    unreached = unreached_spans(body) ++ block_spans(body)

    ~r/<(button|input)(?![\w.:-])/
    |> Regex.scan(body, return: :index)
    |> Enum.any?(fn [{at, len}, {name_at, name_len}] ->
      not Enum.any?(unreached, fn {first, last} -> at > first and at < last end) and
        forwards?(wrapper, binary_part(body, name_at, name_len), body, at + len)
    end)
  end

  # The spans of the elements of `body` whose content the keyboard does not reach, or not
  # through the wrapper: a `<template>`, or an element with its own `phx-click`, not always
  # rendered, or hidden.
  defp unreached_spans(body) do
    for [{at, len}, {name_at, name_len}] <-
          Regex.scan(~r/<([.:A-Za-z][\w.:-]*)/, body, return: :index),
        name = binary_part(body, name_at, name_len),
        {masked, raw} = attrs(body, at + len),
        name == "template" or not passed_through?(masked, raw),
        {_start, stop} <- [Heex.element_body(body, name, at + len)],
        do: {at, stop}
  end

  # The spans from each EEx `if`, `for`, `case` (and the like) block to its `end`.
  defp block_spans(body) do
    body
    |> Heex.heex_expressions()
    |> Enum.filter(fn {_offset, kind, _code} -> kind == :eex end)
    |> Enum.reduce({[], []}, &block_step/2)
    |> elem(1)
  end

  # `{open, spans}`: `open` holds the offset of each open conditional block, `nil` for another
  # block, whose `end` closes it alone.
  defp block_step({offset, :eex, code}, {open, spans}) do
    cond do
      Regex.match?(~r/\A\s*end\b/, code) ->
        case open do
          [nil | rest] -> {rest, spans}
          [first | rest] -> {rest, [{first, offset} | spans]}
          [] -> {[], spans}
        end

      Regex.match?(~r/\bdo\s*\z|\bfn\b.*->\s*\z/s, code) ->
        conditional? = Regex.match?(~r/\A\s*(?:if|unless|for|case|cond|with)\b/, code)
        {[if(conditional?, do: offset) | open], spans}

      true ->
        {open, spans}
    end
  end

  defp attrs(text, from) do
    masked = Heex.heex_masked_attrs(text, from)
    {masked, binary_part(text, from, byte_size(masked))}
  end

  defp forwards?(wrapper, name, body, from) do
    {masked, raw} = attrs(body, from)
    type = values(masked, raw, "type")

    reached?(masked, raw) and
      case name do
        "button" -> not Enum.any?(type, &literal?(&1, "submit|reset"))
        "input" -> wrapper == "label" and Enum.any?(type, &literal?(&1, "radio|checkbox"))
      end
  end

  # The control takes the keyboard's click and hands it on, and is in the tab order.
  defp reached?(masked, raw) do
    passed_through?(masked, raw) and
      not Enum.any?(values(masked, raw, "tabindex"), &Regex.match?(~r/\A\s*["'{]\s*-/, &1))
  end

  # No binding of its own, always rendered, not hidden or disabled.
  defp passed_through?(masked, raw) do
    not Regex.match?(
      ~r/(?<![\w:.@-])(?:(?:phx-click|:if|:for)\s*=|(?:disabled|hidden)(?![\w-]))/,
      masked
    ) and not Enum.any?(values(masked, raw, "class"), &hidden_class?/1)
  end

  defp literal?(value, pattern),
    do: Regex.match?(Regex.compile!("\\A\\s*\\{?\\s*([\"'])(?:#{pattern})\\1"), value)

  defp hidden_class?(value),
    do: Regex.match?(~r/\A\s*(["'])(?:[^"']*\s)?hidden(?:\s[^"']*)?\1/, value)

  # Operable without a native control: `role="button"`, a key binding and, unless the binding
  # is a window binding, a non-negative literal `tabindex` (so the tag can take focus).
  defp operable?(text, from, masked) do
    raw = binary_part(text, from, byte_size(masked))
    window? = attr?(masked, ~r/phx-window-key(?:down|up)/)
    element? = attr?(masked, ~r/phx-key(?:down|up)/)

    values(masked, raw, "role") |> Enum.any?(&role_button?/1) and
      (window? or (element? and values(masked, raw, "tabindex") |> Enum.any?(&focusable?/1)))
  end

  defp attr?(masked, name),
    do: Regex.match?(Regex.compile!("(?<![\\w:.@-])" <> Regex.source(name) <> "\\s*="), masked)

  # The masked text blanks values, so the literal value is read from the same offsets of the
  # raw text: what follows `name=` for each occurrence of the attribute.
  defp values(masked, raw, name) do
    ~r/(?<![\w:.@-])#{name}\s*=/
    |> Regex.scan(masked, return: :index)
    |> Enum.map(fn [{pos, len}] -> binary_part(raw, pos + len, byte_size(raw) - pos - len) end)
  end

  # `role="button"`, `role='button'` and `role={"button"}`.
  defp role_button?(value),
    do: String.match?(value, ~r/\A\s*(?:(["'])button\1|\{\s*(["'])button\2\s*\})/)

  # `tabindex="0"`, `tabindex={0}` and larger literals; `-1`, a variable or a call is refused.
  defp focusable?(value),
    do: String.match?(value, ~r/\A\s*(?:(["'])\d+\1|\{\s*\d+\s*\})/)
end
