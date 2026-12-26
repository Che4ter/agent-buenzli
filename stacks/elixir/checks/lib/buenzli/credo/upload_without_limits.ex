defmodule Buenzli.Credo.UploadWithoutLimits do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    explanations: [
      check: """
      Every `allow_upload/3` declares `accept:`, `max_entries:` and `max_file_size:` (WEB-14).
      Without `accept:` LiveView raises when the call runs; without the other two it takes its
      defaults, one entry of 8 MB, which nobody chose for this upload.

      `accept: :any` takes every file type: say why with `# upload-any-ok: <reason>` above the
      call or inside it. The marker does not stand for a missing option.

      Reads the imported call and `Phoenix.LiveView.allow_upload`, piped or not, with a literal
      keyword list. Options from a variable, a module attribute or a function are not judged.
      In a file that defines its own `allow_upload/3` the bare call is not read.
      """
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls

  @required [:accept, :max_entries, :max_file_size]

  @doc false
  @impl true
  def run(%SourceFile{} = source_file, params) do
    issue_meta = IssueMeta.for(source_file, params)

    if SourceFile.source(source_file) =~ "allow_upload" do
      lines = SourceFile.lines(source_file)
      ast = source_file |> SourceFile.ast() |> Calls.unpipe()

      for {line, last, opts} <- calls(ast), problem = problem(opts, lines, line..last) do
        Common.issue(issue_meta, __MODULE__, "WEB-14: " <> problem, line, "allow_upload")
      end
      |> Common.finish(__MODULE__, source_file, issue_meta)
    else
      []
    end
  end

  defp calls(ast) do
    aliases = Aliases.aliases(ast)
    own? = ast |> Calls.functions() |> Calls.reachable(:allow_upload, 3) != []

    {_ast, found} =
      Macro.prewalk(ast, [], fn
        {:allow_upload, meta, [_, _, opts]} = node, acc when not own? ->
          {node, [{meta[:line], Calls.max_line(node, meta[:line]), opts} | acc]}

        {{:., _, [module, :allow_upload]}, meta, [_, _, opts]} = node, acc ->
          if Calls.module_name(module, aliases) == "Phoenix.LiveView",
            do: {node, [{meta[:line], Calls.max_line(node, meta[:line]), opts} | acc]},
            else: {node, acc}

        node, acc ->
          {node, acc}
      end)

    found
  end

  defp problem(opts, lines, first..last//_) do
    if Keyword.keyword?(opts) do
      missing = @required -- Keyword.keys(opts)

      cond do
        missing != [] ->
          "allow_upload without #{Enum.map_join(missing, ", ", &"#{&1}:")}; state each limit"

        opts[:accept] == :any and not marked?(lines, first, last) ->
          "allow_upload takes every file type (accept: :any); name the types, or say why " <>
            "with `# upload-any-ok: <reason>`"

        true ->
          nil
      end
    end
  end

  defp marked?(lines, first, last),
    do: Common.marked_between?(lines, first, last, ["upload-any"], previous_line: false)
end
