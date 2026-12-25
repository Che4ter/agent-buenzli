defmodule Buenzli.RulesSync.Render do
  @moduledoc """
  Renders the rule files: header, frontmatter, body and the `glob-table.json` text.

  Internal to `Buenzli.RulesSync`; not a public API.
  """

  alias Buenzli.Files
  alias Buenzli.RulesSync
  alias Buenzli.RulesSync.Options
  alias Buenzli.RulesSync.Sources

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
    configured = Keyword.get(spec, :paths, [])
    paths = expand_paths(configured, opts.root)

    with :ok <- require_matches(name, configured, paths),
         {:ok, parts} <- Sources.read_sources(opts, lock, sources),
         {:ok, house} <- Sources.read_house(opts, name, spec[:house]) do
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

  # The names of the files that hold `:oban_workers` although it finds no file. After a build
  # they all have globs: a file with the token alone is refused by `require_matches/3`.
  @doc false
  def empty_tokens(opts) do
    named =
      for {name, spec} <- opts.files, :oban_workers in Keyword.get(spec, :paths, []), do: name

    # `lib/` is read only when a file uses the token
    if named != [] and oban_workers(opts.root) == [], do: named, else: []
  end

  @doc false
  def no_worker,
    do: "finds no file with `use Oban.Worker` or `use Oban.Pro.Worker`"

  defp oban_workers(root) do
    # the second glob is the lib folders of an umbrella
    ["lib/**/*.ex", "apps/*/lib/**/*.ex"]
    |> Enum.flat_map(&Files.list(root, &1))
    |> Enum.filter(&(File.read!(Path.join(root, &1)) =~ ~r/^\s*use Oban(?:\.Pro)?\.Worker\b/m))
    |> Enum.sort()
  end

  # A file without `paths:` loads in every session, so scoped paths that match nothing must
  # never be written that way. Only a token can expand to nothing.
  defp require_matches(name, [_ | _] = configured, []) do
    tokens = Enum.map_join(configured, ", ", &inspect(":#{&1}"))

    {:error,
     {:bad_config,
      "the `paths` of #{inspect(name)} match no file: #{tokens} #{no_worker()} " <>
        "under lib/ or apps/*/lib/. Add a glob, or leave the entry out " <>
        "until the first worker exists"}}
  end

  defp require_matches(_name, _configured, _paths), do: :ok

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
      {:ok, %{generator: generator}} -> not RulesSync.own_generator?(generator)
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
