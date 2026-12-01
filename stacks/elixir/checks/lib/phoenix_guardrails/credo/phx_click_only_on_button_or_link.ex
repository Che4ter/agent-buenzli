defmodule PhoenixGuardrails.Credo.PhxClickOnlyOnButtonOrLink do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [allowed_tags: ~w(button a input select textarea summary)],
    explanations: [
      check: """
      `phx-click` only on a `button` or an `a` (A11Y-03): a `div`, `span` or `tr` with a click
      binding cannot be reached by keyboard and has no role for a screen reader.

      Scans every `~H` sigil of an `.ex` file and every `.heex` file for an HTML tag with a
      `phx-click` attribute whose tag is not in `allowed_tags` (default: the native controls
      `button a input select textarea summary`). Component calls (`<.link phx-click>`,
      `<Mod.comp phx-click>`) are not reported: the component decides what it renders.
      `phx-click-away` and the other `phx-click-*` attributes are not `phx-click`.

      A tag outside `allowed_tags` is accepted when it is made operable on its own: it carries
      `role="button"` (also `role={"button"}`) and a key binding, and either the binding is a
      window binding (`phx-window-keydown`, `phx-window-keyup`) or the tag has a non-negative
      literal `tabindex` (`tabindex="0"`, `tabindex={0}`) next to `phx-keydown` or `phx-keyup`,
      so it takes focus. `phx-key` alone is only a filter and does not count; `tabindex="-1"`
      or a non-literal `tabindex` does not count either.

      Existing sites are held by the per-file count in `config/guardrails_baseline.exs` (key
      `PhxClickOnlyOnButtonOrLink`), which only falls; there is no marker kind.

      Params: `allowed_tags`. Scope the check with Credo's `files:` (the web layer).
      """,
      params: [allowed_tags: "HTML tags that may carry `phx-click`."]
    ]

  alias PhoenixGuardrails.Credo.Common
  alias PhoenixGuardrails.Credo.Common.Heex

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

    if operable?(text, from, masked) do
      []
    else
      for [{pos, _}] <-
            Regex.scan(~r/(?<![\w:.@-])phx-click\s*=/, masked, return: :index) do
        {Heex.heex_line_at(first, text, from + pos), tag}
      end
    end
  end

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
