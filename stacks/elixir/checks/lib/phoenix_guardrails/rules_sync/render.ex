defmodule PhoenixGuardrails.RulesSync.Render do
  @moduledoc """
  Renders the rule files: header, frontmatter, body and the `glob-table.json` text.

  Internal to `PhoenixGuardrails.RulesSync`; not a public API.
  """

  alias PhoenixGuardrails.RulesSync
  alias PhoenixGuardrails.RulesSync.Options
  alias PhoenixGuardrails.RulesSync.Sources

  @doc false
  def render_files(opts, lock) do
    opts.files
    |> Enum.reduce_while({:ok, []}, fn {name, spec}, {:ok, acc} ->
      case render_file(opts, lock, name, spec) do
        {:ok, rendered} -> {:cont, {:ok, [rendered | acc]}}
        {:error, _} = error -> {:halt, error}
      end
    end)
    |> case do
      {:ok, acc} -> {:ok, Enum.reverse(acc)}
      error -> error
    end
  end

  defp render_file(opts, lock, name, spec) do
    sources = Keyword.fetch!(spec, :sources)
    paths = spec |> Keyword.get(:paths, []) |> expand_paths(opts.root)

    with {:ok, parts} <- Sources.read_sources(opts, lock, sources),
         {:ok, house} <- Sources.read_house(opts, Keyword.get(spec, :house, name)) do
      parts = parts ++ house
      header = header(Enum.map(parts, & &1.origin), opts.house_dir)
      body = Enum.map_join(parts, "\n", & &1.text)
      {:ok, {name, frontmatter(paths) <> header <> "\n\n" <> body, paths}}
    end
  end

  @doc false
  def header(origins, house_dir) do
    lines = Enum.map_join(origins, "\n", &"  #{&1}")

    "<!-- GENERATED v#{RulesSync.version()} by #{RulesSync.generator()}; do not edit. " <>
      "Edit the playbook or #{house_dir}/. Sources, in order:\n#{lines}\n-->"
  end

  defp frontmatter([]), do: ""

  defp frontmatter(paths) do
    "---\npaths:\n" <> Enum.map_join(paths, "", &"  - #{JSON.encode!(&1)}\n") <> "---\n"
  end

  defp expand_paths(paths, root) do
    Enum.flat_map(paths, fn
      :oban_workers -> oban_workers(root)
      glob when is_binary(glob) -> [glob]
    end)
  end

  defp oban_workers(root) do
    root
    |> Path.join("lib/**/*.ex")
    |> Path.wildcard()
    |> Enum.filter(&(File.read!(&1) =~ ~r/^\s*use Oban\.Worker\b/m))
    |> Enum.map(&Path.relative_to(&1, root))
    |> Enum.sort()
  end

  # Pretty JSON by hand: the stdlib encoder does not keep key order.
  @doc false
  def glob_table_json([]), do: "{}\n"

  def glob_table_json(table) do
    entries =
      Enum.map_join(table, ",\n", fn {name, paths} ->
        globs = Enum.map_join(paths, ",\n", &"    #{JSON.encode!(&1)}")
        "  #{JSON.encode!(name)}: [\n#{globs}\n  ]"
      end)

    "{\n#{entries}\n}\n"
  end

  # Entries of the existing table for files another generator wrote.
  @doc false
  def foreign_table(opts, own_names) do
    with {:ok, text} <-
           File.read(Options.abs_path(opts, Path.join(opts.out_dir, "glob-table.json"))),
         {:ok, %{} = table} <- JSON.decode(text) do
      table
      |> Enum.filter(fn {name, globs} ->
        name not in own_names and is_list(globs) and foreign?(opts, name)
      end)
      |> Enum.sort()
    else
      _ -> []
    end
  end

  defp foreign?(opts, name) do
    case header_of(opts, name) do
      {:ok, %{generator: generator}} -> generator != RulesSync.generator()
      _ -> false
    end
  end

  defp header_of(opts, name) do
    case File.read(Options.abs_path(opts, Path.join(opts.out_dir, name))) do
      {:ok, text} -> RulesSync.parse_header(text)
      error -> error
    end
  end
end
