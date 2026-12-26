defmodule Buenzli.Credo.NoInlineStyle do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [csp_allows_inline_style: true],
    explanations: [
      check: """
      No new inline `style=` attribute in HEEx. This enforces WEB-22, which holds with or
      without a Content-Security-Policy: a CSP without `style-src 'unsafe-inline'` makes a
      browser block the attribute, and where the project allows inline styles today (or sends
      no CSP) they break when a CSP tightens. A style that matters must be a class.

      Scans every `~H` sigil of an `.ex` file and, from 0.9.0, every `.heex` file that is not the
      template of a mail (package README, "Templates") for a `style=`
      attribute on an HTML tag or a component call (`<.chart style="...">` reaches the DOM the same way; a
      component call's `style={@style}` or other non-string expression is the component's own
      attribute, a variant, and is not reported, except on the passthrough components
      `<.link>`, `<.button>`, `<.form>`, `<.focus_wrap>`, `<.dynamic_tag>` and the other
      Phoenix.Component built-ins, which pass it on to an HTML element). A
      `<style>` element is not an attribute and is out of scope. Existing sites are held by the
      per-file count in `config/buenzli_baseline.exs` (key `NoInlineStyle`), which only
      falls. A deliberate site takes `<%!-- inline-style-ok: <reason> --%>` on the attribute's
      line, the tag's line, or the comment block directly above either (the reason is
      required); every other inline style attribute is debt until it is a class.

      Two fixes work under a strict CSP: set the style from a JS hook through the CSSOM
      (`el.style.width = ...` or `el.style.cssText = ...`: neither is blocked by `style-src`
      without `'unsafe-inline'`, while `setAttribute("style", ...)` is; measured in Chrome 159
      and Firefox 162, MDN says otherwise for `cssText`), or a finite set of classes.

      The param `csp_allows_inline_style:` (default `true`) says whether the project's CSP
      allows inline styles today. With `true` the message says the style will break when the CSP
      drops `'unsafe-inline'`; with `false` the CSP already blocks it. Any other value is
      reported once per run, on line 1.

      Scope the check with Credo's `files:` (the web layer).
      """,
      params: [
        csp_allows_inline_style:
          "Whether the CSP currently allows inline styles (default `true`); selects the " <>
            "message: `true` warns that the style will break when the CSP drops " <>
            "`'unsafe-inline'`, `false` that the CSP blocks it now."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Heex
  alias Buenzli.Credo.Common.Templates
  alias Buenzli.Credo.Common.TemplateUse
  alias Credo.Check.Params

  @doc false
  @impl true
  def run(%SourceFile{} = source_file, params) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = Credo.SourceFile.lines(source_file)
    allows? = Params.get(params, :csp_allows_inline_style, __MODULE__)

    source_file
    |> Common.heex_texts()
    |> Enum.flat_map(fn {first, text} -> sites(first, text) end)
    |> Enum.reject(fn {line, tag_line, _tag} ->
      Common.marked?(lines, line, ["inline-style"], previous_line: false) or
        Common.marked?(lines, tag_line, ["inline-style"], previous_line: false)
    end)
    |> Enum.map(fn {line, _tag_line, tag} ->
      Common.issue(issue_meta, __MODULE__, message(tag, allows?), line, "style")
    end)
    |> Common.finish(__MODULE__, source_file, issue_meta)
    |> Kernel.++(
      if Keyword.get(params, :config_notice, true),
        do: bad_param_issue(allows?, issue_meta),
        else: []
    )
  end

  # A bad `csp_allows_inline_style:` joins the findings: the first file carries the notice.
  @impl true
  def run_on_all_source_files(exec, source_files, params) do
    quiet = Keyword.put(params, :config_notice, false)
    opts = [params: quiet, only: &TemplateUse.not_mail/3]

    Templates.run(exec, source_files, params, __MODULE__, opts, fn files ->
      Common.notice_once(
        exec,
        files,
        params,
        __MODULE__,
        not is_boolean(Params.get(params, :csp_allows_inline_style, __MODULE__)),
        quiet,
        &super(exec, &1, &2)
      )
    end)
  end

  # A value that is not a boolean (`"false"`) would silently pick the default message.
  defp bad_param_issue(allows?, _issue_meta) when is_boolean(allows?), do: []

  defp bad_param_issue(allows?, issue_meta) do
    message =
      "#{inspect(__MODULE__)}: :csp_allows_inline_style must be true or false (got #{inspect(allows?)})."

    [Common.issue(issue_meta, __MODULE__, message, 1)]
  end

  defp message(tag, false) do
    "CSP: inline style= on <#{tag}> is blocked without style-src 'unsafe-inline'; use a class, " <>
      "a JS hook that sets el.style, or mark it: <%!-- inline-style-ok: <reason> --%>"
  end

  defp message(tag, _allows) do
    "CSP: inline style= on <#{tag}> will break when the CSP drops 'unsafe-inline'; use a class, " <>
      "a JS hook that sets el.style, or mark it: <%!-- inline-style-ok: <reason> --%>"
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

  # `{line, tag_line, tag}` per `style` attribute of a tag.
  defp sites(first, text) do
    ~r/<(?:\.|[A-Z])[\w.]*|<[a-z][\w-]*/
    |> Regex.scan(text, return: :index)
    |> Enum.flat_map(fn [{idx, len}] ->
      tag = binary_part(text, idx + 1, len - 1)
      attrs = Heex.heex_masked_attrs(text, idx + len)

      for [{pos, match_len}] <- Regex.scan(~r/(?<![\w:.@-])style\s*=/, attrs, return: :index),
          not component_value?(tag, text, idx + len + pos + match_len) do
        {Heex.heex_line_at(first, text, idx + len + pos), Heex.heex_line_at(first, text, idx),
         tag}
      end
    end)
  end
end
