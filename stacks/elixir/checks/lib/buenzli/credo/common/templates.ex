defmodule Buenzli.Credo.Common.Templates do
  @moduledoc false
  # The `.heex` files of a Credo run. Credo parses every file as Elixir and drops one that does
  # not parse (`Credo.CLI.Task.LoadAndValidateSourceFiles`, Credo 1.7.19), so it hands a check
  # no template but the odd one that is valid Elixir. The templates are found here by the
  # patterns of the run and of the check, and the check runs on them itself. They never go into
  # the execution's source files: Credo's own checks run at the same time and would get them.

  alias Buenzli.Credo.Common.Markers
  alias Buenzli.Files
  alias Credo.Check.Params
  alias Credo.Execution
  alias Credo.Execution.ExecutionIssues
  alias Credo.Service.SourceFileAST
  alias Credo.SourceFile

  @wildcards ["*", "{", "}", "?", "[", "]"]
  @elixir_ending ~r/\.(?:exs?|\{[^{}]*\bexs?\b[^{}]*\})\z/

  @doc """
  Runs `fun` on the Elixir files of `source_files`, then `check` on every template in scope: the
  `.heex` files that both the `files:` of the run and those of the check name. A pattern names
  the templates below a folder, a template by its path, and by a glob that ends in `.ex` or
  `.exs` (Credo turns `lib/` of a config into `lib/**/*.{ex,exs}`) those with that glob's name;
  the path of an Elixir file names none.

  `opts`: `only:` (`TemplateUse.live/3` or `not_mail/3`) gets the absolute paths, the working
  directory and what those functions take as options, and returns the paths to read; `params:`
  replaces the params for the templates. A template that cannot be read or is
  not UTF-8 is skipped: a raise here would end the consumer's run.

  An execution of no run (`Credo.Test.Case.run_check/3`) and a run on stdin know no files:
  `fun` gets `source_files` as they are.
  """
  def run(exec, source_files, params, check, opts \\ [], fun)

  def run(%Execution{cli_options: nil}, source_files, _params, _check, _opts, fun),
    do: fun.(source_files)

  def run(%Execution{read_from_stdin: true}, source_files, _params, _check, _opts, fun),
    do: fun.(source_files)

  def run(exec, source_files, params, check, opts, fun) do
    result = fun.(Enum.reject(source_files, &heex?(&1.filename)))
    root = Execution.working_dir(exec)
    template_params = Keyword.get(opts, :params, params)

    exec
    |> in_scope(params, check, root)
    |> only(opts[:only], root, exec)
    |> Enum.flat_map(&source_file/1)
    |> Enum.each(fn source_file ->
      source_file |> SourceFile.lines() |> Markers.template()
      run_on(source_file, exec, template_params, check)
    end)

    result
  end

  defp only([], _only, _root, _exec), do: []
  defp only(paths, nil, _root, _exec), do: paths

  defp only(paths, only, root, exec) do
    read = for %{filename: name} <- Execution.get_source_files(exec), do: Path.expand(name)
    files = Enum.filter(read, &String.ends_with?(&1, ".ex"))
    # A run has its own source file server: its pid names the run.
    only.(paths, root, files: files, run: exec.source_files_pid)
  end

  # Credo's default output looks the line of an issue up in the files of the run when it is
  # verbose, and raises for a file that is not there: such an issue says its line in its text.
  defp run_on(source_file, %Execution{verbose: true, format: nil} = exec, params, check) do
    for issue <- check.run(source_file, params) do
      ExecutionIssues.append(exec, %{
        issue
        | line_no: nil,
          column: nil,
          message: "#{issue.message} (line #{issue.line_no})"
      })
    end
  end

  defp run_on(source_file, exec, params, check),
    do: check.run_on_source_file(exec, source_file, params)

  # A template is no Elixir, also when it happens to parse as such.
  defp source_file(path) do
    with {:ok, source} <- File.read(path),
         true <- String.valid?(source) do
      source_file = SourceFile.parse(source, path)
      SourceFileAST.put(source_file, [])
      [source_file]
    else
      _ -> []
    end
  end

  defp in_scope(%Execution{files: files}, params, check, root) do
    run = found(files.included, files.excluded, root)
    excluded = Params.files_excluded(params, check)

    case Params.files_included(params, check, nil) do
      nil -> excluding(run, excluded, root)
      included -> MapSet.intersection(run, found(included, excluded, root))
    end
    |> Enum.sort()
  end

  defp found(included, excluded, root) do
    included
    |> List.wrap()
    |> Enum.flat_map(&templates(&1, root))
    |> MapSet.new()
    |> excluding(excluded, root)
  end

  defp excluding(paths, excluded, root) do
    {regexes, patterns} = excluded |> List.wrap() |> Enum.split_with(&is_struct(&1, Regex))

    paths
    |> MapSet.difference(patterns |> Enum.flat_map(&templates(&1, root)) |> MapSet.new())
    |> MapSet.reject(fn path -> Enum.any?(regexes, &Regex.match?(&1, path)) end)
  end

  # The working directory is a path, not a pattern: only what a pattern says below it is a glob.
  defp templates(pattern, root) do
    path = Path.expand(pattern, root)
    glob = Path.relative_to(path, root)

    cond do
      File.exists?(path) -> named(path)
      not String.contains?(glob, @wildcards) -> []
      Path.type(glob) == :absolute -> matching("/", Path.relative_to(glob, "/"))
      true -> matching(root, glob)
    end
  end

  defp matching(root, glob) do
    # `*_live.ex` names `*_live.html.heex` too.
    same_name =
      if glob =~ @elixir_ending,
        do: below(root, String.replace(glob, @elixir_ending, "{,.*}.heex")),
        else: []

    Enum.flat_map(below(root, glob), &named/1) ++ same_name
  end

  defp named(path) do
    cond do
      File.dir?(path) -> below(path, "**/*.heex")
      heex?(path) -> [path]
      true -> []
    end
  end

  defp below(root, glob), do: root |> Files.list(glob) |> Enum.map(&Path.join(root, &1))

  defp heex?(path), do: String.ends_with?(path, ".heex")
end
