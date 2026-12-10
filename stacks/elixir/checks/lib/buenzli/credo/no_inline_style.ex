defmodule Buenzli.Credo.NoInlineStyle do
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
      an HTML tag or a component call (`<.chart style="...">` reaches the DOM the same way; a
      component call's `style={@style}` or other non-string expression is the component's own
      attribute, a variant, and is not reported, except on the passthrough components
      `<.link>`, `<.button>`, `<.form>`, `<.focus_wrap>`, `<.dynamic_tag>` and the other
      Phoenix.Component built-ins, which pass it on to an HTML element). A
      `<style>` element is not an attribute and is out of scope. Existing sites are held by the
      per-file count in `config/buenzli_baseline.exs` (key `NoInlineStyle`), which only
      falls; there is no marker kind, every inline style attribute is debt until it is a class.

      Scope the check with Credo's `files:` (the web layer).
      """
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Heex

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

  # On a component call (`<.x>`, `<Mod.x>`) a `style={...}` whose expression is not a string
  # (`{@style}`, `{:primary}`) is the component's own attribute, not CSS.
  # Phoenix's own passthrough components (and the generated `<.button>`) hand a `style` on to an
  # HTML element through their `:global` rest, so their `style={...}` is CSS and stays reported.
  @passthrough ~w(link button form focus_wrap dynamic_tag live_title live_file_input
                  live_img_preview inputs_for)

  defp component_value?(tag, text, at) do
    component? =
      (String.starts_with?(tag, ".") or String.match?(tag, ~r/^[A-Z]/)) and
        not passthrough?(tag)

    rest = text |> binary_part(at, byte_size(text) - at) |> String.trim_leading()

    component? and String.starts_with?(rest, "{") and
      not (rest
           |> String.trim_leading("{")
           |> String.trim_leading()
           |> String.starts_with?(["\"", "~"]))
  end

  defp passthrough?("." <> name), do: name in @passthrough
  defp passthrough?("Phoenix.Component." <> name), do: name in @passthrough
  defp passthrough?(_tag), do: false

  # `{line, tag}` per `style` attribute of a tag.
  defp sites(first, text) do
    ~r/<(?:\.|[A-Z])[\w.]*|<[a-z][\w-]*/
    |> Regex.scan(text, return: :index)
    |> Enum.flat_map(fn [{idx, len}] ->
      tag = binary_part(text, idx + 1, len - 1)
      attrs = Heex.heex_masked_attrs(text, idx + len)

      for [{pos, match_len}] <- Regex.scan(~r/(?<![\w:.@-])style\s*=/, attrs, return: :index),
          not component_value?(tag, text, idx + len + pos + match_len) do
        {Heex.heex_line_at(first, text, idx + len + pos), tag}
      end
    end)
  end
end
