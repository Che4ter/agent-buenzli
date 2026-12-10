defmodule Mix.Tasks.Buenzli.CssSources do
  @shortdoc "Check that every @source path of the stylesheet exists (JS-15)"
  @moduledoc """
  Fails on a Tailwind `@source` path that does not exist (JS-15). Tailwind skips a missing
  path silently and exits 0, so classes used only under a moved or renamed folder vanish from
  the build without an error.

      mix buenzli.css_sources
      mix buenzli.css_sources --file assets/css/app.css --file other.css

  ## What is read

  Every `@source "<path>";` and `@source not "<path>";` line. `@source inline(...)` is ignored.
  A path is resolved relative to the folder of the stylesheet; a glob (`../lib/**/*.ex`) is
  cut at its first glob segment, and the longest literal prefix must exist as a file or folder.
  The task has no Tailwind dependency.

  ## Options

  `--file PATH` (repeatable): the stylesheet; default `assets/css/app.css`.

  ## Exit codes

  0 all paths exist; 1 at least one is missing, one line per path,
  `<file>:<line>: @source path does not exist: <path>`; 2 a given file is missing or an
  option is unknown.
  """

  use Mix.Task

  @default_file "assets/css/app.css"
  # A directive starts a statement: at the line start or after `;`, `{` or `}`. A mention mid-line
  # (a `//` note, a value) is not one.
  @source ~r/(?:^|[;{}])\s*@source\s+(?:not\s+)?(["'])(.*?)\1/
  @comment ~r"""
  "(?:[^"\\\n]|\\.)*"|'(?:[^'\\\n]|\\.)*'|(/\*.*?\*/)
  """sx

  @impl Mix.Task
  def run(argv) do
    {opts, rest, invalid} = OptionParser.parse(argv, strict: [file: :keep])

    if rest != [] or invalid != [], do: fail("usage: mix buenzli.css_sources [--file PATH]...", 2)

    files =
      case Keyword.get_values(opts, :file) do
        [] -> [@default_file]
        given -> given
      end

    Enum.each(files, fn file ->
      File.regular?(file) || fail("buenzli.css_sources: stylesheet not found: #{file}", 2)
    end)

    missing = Enum.flat_map(files, &missing/1)

    if missing == [] do
      :ok
    else
      Enum.each(missing, fn line -> Mix.shell().error(line) end)
      exit({:shutdown, 1})
    end
  end

  defp missing(file) do
    base = Path.dirname(file)

    file
    |> File.read!()
    |> blank_comments()
    |> String.split("\n")
    |> Enum.with_index(1)
    |> Enum.flat_map(fn {line, number} -> check_line(line, number, file, base) end)
  end

  defp check_line(line, number, file, base) do
    @source
    |> Regex.scan(line, capture: :all_but_first)
    |> Enum.map(fn [_quote, path] -> path end)
    |> Enum.reject(&File.exists?(Path.expand(literal_prefix(&1), base)))
    |> Enum.map(&"#{file}:#{number}: @source path does not exist: #{&1}")
  end

  # Comment text becomes spaces; newlines stay, so line numbers hold. Strings are matched first,
  # so the `/**/` of a glob inside quotes is not a comment.
  defp blank_comments(css) do
    Regex.replace(@comment, css, fn
      whole, "" -> whole
      whole, _comment -> String.replace(whole, ~r/[^\n]/, " ")
    end)
  end

  # Segments up to the first one holding a glob character.
  defp literal_prefix(path) do
    segments = String.split(path, "/")
    literal = Enum.take_while(segments, &(not String.contains?(&1, ["*", "?", "[", "{"])))

    case literal do
      [] -> "."
      [""] -> "/"
      _ -> Enum.join(literal, "/")
    end
  end

  defp fail(message, code) do
    Mix.shell().error(message)
    exit({:shutdown, code})
  end
end
