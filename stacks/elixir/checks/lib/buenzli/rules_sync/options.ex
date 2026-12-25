defmodule Buenzli.RulesSync.Options do
  @moduledoc """
  Normalizes and validates the options and the configuration of `Buenzli.RulesSync`: defaults, the files table, the upstream edits, dependency paths and the preconditions of a build.

  Internal to `Buenzli.RulesSync`; not a public API.
  """

  alias Buenzli.RulesSync.Sources

  @default_playbook_name "buenzli_elixir"
  @default_house_dir "rules/house"
  @default_edits_file "rules/upstream_edits.exs"
  @out_dir ".claude/rules"
  @stack_dir "stacks/elixir"

  @doc false
  def default_house_dir, do: @default_house_dir

  @doc false
  def default_edits_file, do: @default_edits_file

  @doc false
  # The dependency name of the playbook; its `mix.lock` entry pins the sha.
  def playbook_repo, do: @default_playbook_name

  @doc false
  # The folder of the playbook that holds the Elixir stack; a short source name is read from it.
  def stack_dir, do: @stack_dir

  # The directory of dependency `name` relative to `root` when Mix knows it and it lies
  # below the root (this is what makes `deps_path:` and `MIX_DEPS_PATH` work), else
  # `deps/<name>`. A directory outside the root is returned as its absolute path.
  # `deps_paths` is the keyword list of `Mix.Project.deps_paths/0`.
  @doc false
  def dep_path(root, deps_paths, name) do
    case Enum.find_value(deps_paths, fn {dep, path} -> Atom.to_string(dep) == name && path end) do
      nil -> Path.join("deps", name)
      found -> relative_or_absolute(Path.expand(found), root)
    end
  end

  # `path` relative to `root` when it lies below it, else the absolute path.
  @doc false
  def relative_or_absolute(path, root) do
    relative = Path.relative_to(path, Path.expand(root))
    if Path.type(relative) == :relative, do: relative, else: path
  end

  # Names of the running project's path dependencies (they never appear in `mix.lock`).
  defp mix_path_deps do
    for dep <- Mix.Project.config()[:deps] || [],
        {name, opts} = dep_name_opts(dep),
        is_list(opts) and Keyword.has_key?(opts, :path),
        do: Atom.to_string(name)
  end

  defp dep_name_opts({name, opts}), do: {name, opts}
  defp dep_name_opts({name, _req, opts}), do: {name, opts}
  defp dep_name_opts(other), do: {other, nil}

  # The running project's dependency paths (`Mix.Project.deps_paths/0`), or `[]` when its
  # deps cannot be loaded.
  @doc false
  def mix_deps_paths do
    Mix.Project.deps_paths()
  rescue
    # rescue-ok: boundary: deps_paths/0 raises when the project's deps cannot be loaded; no deps then means the defaults
    _ ->
      []
  end

  @doc false
  def normalize(opts) do
    opts = Map.new(opts)
    root = Map.get(opts, :root) || File.cwd!()

    with {:ok, config} <- fetch_config(opts),
         :ok <- validate_config(config),
         house_dir = config |> Keyword.get(:house_dir, @default_house_dir) |> normalize_dir(root),
         :ok <- house_inside_root(house_dir),
         out_dir = @out_dir,
         {:ok, edits} <- fetch_edits(opts, config, root),
         :ok <- validate_edits(edits) do
      deps_paths = Map.get_lazy(opts, :deps_paths, &mix_deps_paths/0)
      playbook = root |> playbook(deps_paths) |> normalize_dir(root)

      with :ok <- out_clear_of_sources(out_dir, [house_dir, playbook, "deps"]),
           :ok <- house_exists(config, house_dir, root) do
        {:ok,
         %{
           root: root,
           config: config,
           files: Keyword.fetch!(config, :files),
           playbook: playbook,
           repo: @default_playbook_name,
           deps_paths: deps_paths,
           path_deps: Map.get_lazy(opts, :path_deps, &mix_path_deps/0),
           house_dir: house_dir,
           out_dir: out_dir,
           edits: edits
         }}
      end
    end
  end

  defp fetch_config(opts) do
    case Map.get(opts, :config) do
      nil -> bad("no config given")
      config -> {:ok, config}
    end
  end

  # The output folder is wiped of stale generated files and rewritten; it must never be
  # (or lie inside) the overlay folder, the playbook or the dependencies folder.
  defp out_clear_of_sources(out_dir, sources) do
    case Enum.find(sources, &(Path.type(&1) == :relative and within?(out_dir, &1))) do
      nil -> :ok
      source -> bad("the output folder #{out_dir} must not be or lie inside #{inspect(source)}")
    end
  end

  defp within?(path, dir), do: path == dir or String.starts_with?(path, dir <> "/")

  # The header names the overlay folder; outside the project it would be an absolute,
  # machine-specific path, so `--check` would drift between checkouts.
  defp house_inside_root(house_dir) do
    if Path.type(house_dir) == :absolute,
      do: bad(":house_dir must lie inside the project, got #{inspect(house_dir)}"),
      else: :ok
  end

  # A configured overlay folder must exist, the default one may be missing (no overlays).
  defp house_exists(config, house_dir, root) do
    case Keyword.fetch(config, :house_dir) do
      {:ok, written} ->
        if File.dir?(Path.expand(house_dir, root)),
          do: :ok,
          else: bad(":house_dir #{inspect(written)} is not a folder")

      :error ->
        :ok
    end
  end

  @config_keys [:house_dir, :edits_file, :files]

  defp validate_config(config) do
    with :ok <- check_keyword(config, "the rule config"),
         :ok <- check_known_keys(config),
         :ok <- check_strings(config),
         {:ok, files} <- fetch_files(config),
         :ok <- check_no_duplicates(files) do
      validate_files(files)
    end
  end

  defp validate_files(files) do
    Enum.find_value(files, :ok, fn file ->
      case validate_file(file) do
        :ok -> nil
        error -> error
      end
    end)
  end

  defp check_no_duplicates(files) do
    names = for {name, _} <- files, is_binary(name), do: name

    case names -- Enum.uniq(names) do
      [] -> :ok
      [name | _] -> bad("duplicate output file #{inspect(name)}")
    end
  end

  @name_regex ~r/\A[a-z0-9][a-z0-9_.-]*\.md\z/

  defp bad(message), do: {:error, {:bad_config, message}}

  defp check_keyword(value, what) do
    if Keyword.keyword?(value), do: :ok, else: bad("#{what} must be a keyword list")
  end

  defp check_known_keys(config) do
    case Keyword.keys(config) -- @config_keys do
      [] -> :ok
      unknown -> bad("unknown key #{inspect(hd(unknown))} (known: #{inspect(@config_keys)})")
    end
  end

  defp check_strings(config) do
    Enum.find_value([:house_dir, :edits_file], :ok, fn key ->
      case Keyword.fetch(config, key) do
        {:ok, value} when not is_binary(value) -> bad("#{inspect(key)} must be a string")
        _ -> nil
      end
    end)
  end

  defp fetch_files(config) do
    case Keyword.fetch(config, :files) do
      {:ok, files} when is_list(files) -> {:ok, files}
      {:ok, _} -> bad(":files must be a list of {name, spec} tuples")
      :error -> bad("missing key :files")
    end
  end

  defp validate_file({name, spec}) when is_binary(name) and is_list(spec) do
    Enum.find_value(
      [&check_file_name/2, &check_file_sources/2, &check_file_options/2],
      :ok,
      & &1.(name, spec)
    )
  end

  defp validate_file(other),
    do: bad("each file must be {\"name.md\", sources: [...]}, got #{inspect(other)}")

  # Each `check_file_*` returns an error tuple for the first problem it finds, else nil.
  defp check_file_name(name, _spec) do
    cond do
      name == "glob-table.json" ->
        bad("#{inspect(name)} is the glob table, not a rule file")

      String.starts_with?(name, "core-") ->
        bad(
          "#{inspect(name)} starts with `core-`, which is reserved for the core rules " <>
            "written by `buenzli fetch-rules`; choose another name"
        )

      not Regex.match?(@name_regex, name) ->
        bad(
          "#{inspect(name)} is not a valid output name (lower-case letters, digits, `_`, `.`, `-`, " <>
            "ending in .md; no folders)"
        )

      true ->
        nil
    end
  end

  defp check_file_sources(name, spec) do
    cond do
      not Keyword.keyword?(spec) ->
        bad("the spec of #{inspect(name)} must be a keyword list")

      not match?({:ok, sources} when is_list(sources), Keyword.fetch(spec, :sources)) ->
        bad("#{inspect(name)} needs :sources, a list of strings")

      not Enum.all?(Keyword.fetch!(spec, :sources), &is_binary/1) ->
        bad(":sources of #{inspect(name)} must be a list of strings")

      true ->
        nil
    end
  end

  defp check_file_options(name, spec) do
    cond do
      not is_list(Keyword.get(spec, :paths, [])) ->
        bad(":paths of #{inspect(name)} must be a list")

      not Enum.all?(Keyword.get(spec, :paths, []), &(is_binary(&1) or &1 == :oban_workers)) ->
        bad(":paths of #{inspect(name)} must hold glob strings and `:oban_workers` only")

      not is_binary(Keyword.get(spec, :house, "")) ->
        bad(":house of #{inspect(name)} must be a string")

      (unknown = Keyword.keys(spec) -- [:sources, :paths, :house]) != [] ->
        bad(
          "unknown key(s) #{inspect(unknown)} in the spec of #{inspect(name)}; allowed: :sources, :paths, :house"
        )

      true ->
        nil
    end
  end

  # One spelling for the output folder: expanded, relative to the root when below it, so the
  # keys of the built files, the generated list and the glob table always agree.
  defp normalize_dir(dir, root), do: relative_or_absolute(Path.expand(dir, root), root)

  # The playbook is the git checkout's root. For the documented `subdir: "stacks/elixir/checks"`
  # dependency (a full checkout, no `sparse:`) Mix reports the package directory,
  # `deps/buenzli_elixir/stacks/elixir/checks`, so walk up to the directory that holds
  # `stacks/elixir` (at most `stacks/elixir/checks` deep); a path that has none is kept.
  # `deps_paths` is the keyword list of `Mix.Project.deps_paths/0`; the result is relative to
  # `root` when it lies below it.
  @doc false
  @spec playbook(Path.t(), keyword() | %{atom() => Path.t()}) :: Path.t()
  def playbook(root, deps_paths) do
    dep = dep_path(root, deps_paths, @default_playbook_name)
    abs = Path.expand(dep, root)

    case Enum.find(candidates(abs), &File.dir?(Path.join(&1, @stack_dir))) do
      nil -> dep
      found -> relative_or_absolute(found, root)
    end
  end

  # Only the dependency's own folder or the checkout root above its `stacks/elixir/checks`
  # subdir, and only when the folder exists (a missing `deps/` must never adopt an
  # unrelated parent or the project itself).
  defp candidates(abs) do
    cond do
      not File.dir?(abs) ->
        []

      Path.basename(abs) == "checks" and Path.basename(Path.dirname(abs)) == "elixir" and
          Path.basename(Path.dirname(Path.dirname(abs))) == "stacks" ->
        [abs, abs |> Path.dirname() |> Path.dirname() |> Path.dirname()]

      true ->
        [abs]
    end
  end

  @doc false
  def abs_path(opts, rel), do: Path.expand(rel, opts.root)

  @edit_actions [:replace, :drop]

  defp validate_edits(edits) when is_list(edits) do
    edits
    |> Enum.with_index(1)
    |> Enum.find_value(:ok, fn {edit, n} ->
      case edit_problem(edit) do
        nil -> nil
        problem -> bad("edit ##{n}: #{problem}")
      end
    end)
  end

  defp validate_edits(_), do: bad("the upstream edits must be a list of maps")

  defp edit_problem(%{} = edit) do
    cond do
      not is_binary(edit[:source]) ->
        "needs a :source string"

      edit[:action] not in @edit_actions ->
        "needs :action, :replace or :drop"

      not (is_binary(edit[:match]) and String.trim(edit[:match]) != "") ->
        "needs a non-empty :match string"

      edit[:action] == :replace and not is_binary(edit[:with]) ->
        "a :replace needs a :with string"

      true ->
        nil
    end
  end

  defp edit_problem(_), do: "must be a map"

  # The upstream edits of `opts`, else of the edits file: the configured one must be a file, the
  # default one may be missing (no edits).
  defp fetch_edits(%{edits: edits}, _config, _root), do: {:ok, edits}

  defp fetch_edits(_opts, config, root) do
    configured = Keyword.get(config, :edits_file)
    name = configured || @default_edits_file
    path = Path.join(root, name)

    cond do
      File.regular?(path) ->
        {edits, _} = Code.eval_file(path)
        {:ok, edits}

      configured || File.exists?(path) ->
        bad(":edits_file #{inspect(name)} does not exist or is not a file")

      true ->
        {:ok, []}
    end
  end

  @doc false
  def lock_text({:ok, text}), do: text
  def lock_text(_), do: ""

  # An edit whose source no file uses would never apply and never report.
  @doc false
  def check_edit_sources(opts) do
    used = Enum.flat_map(opts.files, fn {_name, spec} -> Keyword.fetch!(spec, :sources) end)

    case Enum.find(opts.edits, &(&1.source not in used)) do
      nil ->
        :ok

      edit ->
        {:error,
         {:stale_edit,
          Map.take(Map.put_new(edit, :reason, "its source is in no file's sources"), [
            :source,
            :match,
            :action,
            :reason
          ])}}
    end
  end

  # The header names the playbook commit; an unlocked dep would stamp `unlocked`.
  @doc false
  def require_locked(lock, opts) do
    repo = opts.repo

    cond do
      Sources.lock_version(lock, repo) != "unlocked" -> :ok
      repo in opts.path_deps -> {:error, {:path_dependency, repo}}
      true -> {:error, {:unlocked, repo}}
    end
  end

  # The header is one space-separated line per source: no whitespace in what it names.
  @doc false
  def require_no_whitespace(opts) do
    named =
      [opts.house_dir, opts.repo] ++
        Enum.flat_map(opts.files, fn {name, spec} ->
          [name, Keyword.get(spec, :house, name) | Keyword.fetch!(spec, :sources)]
        end)

    case Enum.find(named, &(&1 =~ ~r/\s/)) do
      nil -> :ok
      value -> {:error, {:whitespace, value}}
    end
  end

  @doc false
  def require_dir(opts) do
    if File.dir?(abs_path(opts, opts.playbook)),
      do: :ok,
      else: {:error, {:missing_source, opts.playbook}}
  end
end
