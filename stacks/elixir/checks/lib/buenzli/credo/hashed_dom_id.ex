defmodule Buenzli.Credo.HashedDomId do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    explanations: [
      check: """
      A DOM id is built from the row's unique key (`id={"entry-\#{entry.id}"}`), never from a
      hash of its content (LV-40). `:erlang.phash2/1` has 2^27 values and two rows with equal
      content hash alike under every function: two elements then share an id, which breaks
      patches, streams and hooks.

      Reports an `id={...}` of a tag or component, in `~H` and in every `.heex` file, whose
      expression calls `:erlang.phash2`, `phash`, `md5` or `:crypto.hash`. An id built in a
      function (`id={dom_id(@row)}`) is not followed.

      Marker, for a long hash of a value that is unique itself (a path that is no valid id):
      `<%!-- dom-id-ok: <reason> --%>` on the line or above the tag. Advisory: not in the
      example config.
      """
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.Heex
  alias Buenzli.Credo.Common.Templates

  @hashes [":erlang.phash2", ":erlang.phash", ":erlang.md5", ":crypto.hash"]
  @text ~r/phash|md5|crypto/

  @impl true
  def run_on_all_source_files(exec, source_files, params),
    do: Templates.run(exec, source_files, params, __MODULE__, &super(exec, &1, params))

  @doc false
  @impl true
  def run(%SourceFile{} = source_file, params) do
    issue_meta = IssueMeta.for(source_file, params)
    lines = SourceFile.lines(source_file)
    texts = if SourceFile.source(source_file) =~ @text, do: Heex.heex_texts(source_file), else: []

    for {first, text} <- texts,
        {line, tag_line} <- sites(first, text),
        not Common.marked?(lines, line, ["dom-id"]),
        not Common.marked?(lines, tag_line, ["dom-id"]) do
      message =
        "LV-40: this id is a hash, and two elements can share it; build it from the row's " <>
          "unique key (`\"entry-\#{entry.id}\"`)"

      Common.issue(issue_meta, __MODULE__, message, line, "id")
    end
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  # `{line, line of the tag}` per `id={...}` that holds a hash.
  defp sites(first, text) do
    expressions = Heex.heex_expressions(text)
    tags = Heex.attr_tag_offsets(text, expressions)

    for {offset, :attr, code} <- expressions,
        code =~ @text,
        id?(text, offset),
        hash?(Heex.expression_ast(:attr, code)),
        do:
          {Heex.heex_line_at(first, text, offset),
           Heex.heex_line_at(first, text, Map.get(tags, offset, offset))}
  end

  defp id?(text, offset), do: binary_part(text, 0, offset) =~ ~r/[\s"'}]id\s*=\s*\z/

  defp hash?(ast) do
    {_ast, found} =
      Macro.prewalk(ast, false, fn node, acc -> {node, acc or hash_call?(node)} end)

    found
  end

  defp hash_call?(node) do
    case Calls.named_call(node, %{}) do
      {:remote, mod, fun, _arity, _line} when is_binary(mod) ->
        Calls.call_matches?(mod, fun, @hashes)

      _other ->
        false
    end
  end
end
