defmodule PhoenixGuardrails.Credo.NoInlineStyle do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    explanations: [
      check: """
      No new inline `style=` attribute in HEEx: with a Content-Security-Policy that has no
      `style-src 'unsafe-inline'` a browser blocks the attribute, so a style that matters must
      be a class. This enforces WEB-22; it follows from the CSP the
      project ships. Enable it only for a project whose CSP forbids inline styles.

      Scans every `~H` sigil of an `.ex` file and every `.heex` file for a `style=` attribute on
      an HTML tag or a component call (`<.chart style=...>` reaches the DOM the same way). A
      `<style>` element is not an attribute and is out of scope. Existing sites are held by the
      per-file count in `config/guardrails_baseline.exs` (key `NoInlineStyle`), which only
      falls; there is no marker kind, every inline style attribute is debt until it is a class.

      Scope the check with Credo's `files:` (the web layer).
      """
    ]

  alias PhoenixGuardrails.Credo.Common
  alias PhoenixGuardrails.Credo.Common.Heex

  @doc false
  @impl true
  def run(%SourceFile{} = source_file, params) do
    issue_meta = IssueMeta.for(source_file, params)

    source_file
    |> Common.heex_texts()
    |> Enum.flat_map(fn {first, text} -> sites(first, text) end)
    |> Enum.map(fn {line, tag} ->
      Common.issue(
        issue_meta,
        __MODULE__,
        "CSP: inline style= on <#{tag}> is blocked without style-src 'unsafe-inline'; use a class",
        line,
        "style"
      )
    end)
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  # `{line, tag}` per `style` attribute of a tag.
  defp sites(first, text) do
    ~r/<(?:\.|[A-Z])[\w.]*|<[a-z][\w-]*/
    |> Regex.scan(text, return: :index)
    |> Enum.flat_map(fn [{idx, len}] ->
      tag = binary_part(text, idx + 1, len - 1)
      attrs = Heex.heex_masked_attrs(text, idx + len)

      for [{pos, _}] <- Regex.scan(~r/(?<![\w:.@-])style\s*=/, attrs, return: :index) do
        {Heex.heex_line_at(first, text, idx + len + pos), tag}
      end
    end)
  end
end
