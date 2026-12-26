defmodule Buenzli.Credo.AsyncResultWithoutFailed do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    explanations: [
      check: """
      `<.async_result>` renders nothing when its function failed and there is no `:failed` slot
      (LV-04): the user sees an empty place and no error. Give it `<:failed :let={_reason}>`
      with a text and, where it helps, a way to try again.

      Reports each `<.async_result>` without the slot, in `~H` and in every `.heex` file. An
      `assign_async` key that is rendered without `<.async_result>` is not seen.

      Marker: `<%!-- async-failed-ok: <reason> --%>` on the line of the tag or above it.
      Advisory: not in the example config.
      """
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Heex
  alias Buenzli.Credo.Common.Templates

  @tag ~r/<((?:Phoenix\.Component)?\.async_result)(?=[\s>\/])/
  @component ~r/<((?:[A-Z][\w.]*)?\.[a-z_]\w*)/

  @impl true
  def run_on_all_source_files(exec, source_files, params),
    do: Templates.run(exec, source_files, params, __MODULE__, &super(exec, &1, params))

  @doc false
  @impl true
  def run(%SourceFile{} = source_file, params) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = SourceFile.lines(source_file)
    texts = if SourceFile.source(source_file) =~ @tag, do: Heex.heex_texts(source_file), else: []

    for {first, text} <- texts,
        line <- sites(first, text),
        not Common.marked?(lines, line, ["async-failed"]) do
      message =
        "LV-04: <.async_result> without a <:failed> slot shows nothing when the function " <>
          "failed; add `<:failed :let={_reason}>`"

      Common.issue(issue_meta, __MODULE__, message, line, "async_result")
    end
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  defp sites(first, text) do
    for [{offset, _}, {at, len}] <- Regex.scan(@tag, text, return: :index),
        no_slot?(text, binary_part(text, at, len), at + len),
        do: Heex.heex_line_at(first, text, offset)
  end

  # `from`: where the name of the tag ends. A tag that is not closed is no template yet.
  defp no_slot?(text, name, from) do
    case Heex.element_body(text, name, from) do
      {start, stop} -> not failed_slot?(text, start, stop)
      nil -> text |> Heex.heex_masked_attrs(from) |> String.ends_with?("/")
    end
  end

  # A slot of its own, not that of a component inside.
  defp failed_slot?(text, start, stop) do
    body = binary_part(text, start, stop - start)

    nested =
      for [_, {at, len}] <- Regex.scan(@component, body, return: :index),
          inner = Heex.element_body(body, binary_part(body, at, len), at + len),
          do: inner

    ~r/<:failed(?=[\s>\/])/
    |> Regex.scan(body, return: :index)
    |> Enum.any?(fn [{pos, _}] ->
      not Enum.any?(nested, fn {from, to} -> pos >= from and pos < to end)
    end)
  end
end
