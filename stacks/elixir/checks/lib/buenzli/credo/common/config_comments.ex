defmodule Buenzli.Credo.Common.ConfigComments do
  @moduledoc false
  # Credo's config comments (`credo:disable-for-…`) of one file, read as Credo reads them
  # (`Credo.Check.ConfigCommentFinder`, Credo 1.7.19): from the comments of the parsed source, so
  # a trailing comment counts and a line of a string or heredoc does not. Re-read that module on
  # a Credo bump.

  alias Credo.Check.ConfigComment
  alias Credo.SourceFile

  @doc "The `issues` of `source_file` that none of its config comments drops."
  def keep(issues, source_file) do
    case issues != [] and comments(source_file) do
      [_ | _] = comments ->
        Enum.reject(issues, fn issue ->
          Enum.any?(comments, &ConfigComment.ignores_issue?(&1, issue))
        end)

      _none ->
        issues
    end
  end

  # In a template Credo reads no config comment.
  defp comments(%SourceFile{filename: filename} = source_file) do
    source = SourceFile.source(source_file)

    with false <- String.ends_with?(filename, ".heex"),
         true <- source =~ format(),
         {:ok, _ast, comments} <-
           Code.string_to_quoted_with_comments(source, emit_warnings: false) do
      Enum.flat_map(comments, &comment/1)
    else
      _ -> []
    end
  end

  defp comment(%{text: text, line: line}) do
    case Regex.run(format(), text) do
      [_, instruction, params] -> [ConfigComment.new(instruction, params, line)]
      nil -> []
    end
  end

  defp format, do: ~r/#\s*credo\:([\w\-\:]+)\s*(.*)/i
end
