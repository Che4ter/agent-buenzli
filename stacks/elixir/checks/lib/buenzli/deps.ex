defmodule Buenzli.Deps do
  @moduledoc """
  Where the running project's dependencies lie and what `mix.lock` pins them at, the playbook's
  checkout among them.

  Internal to the package; not a public API.
  """

  @playbook "buenzli_elixir"
  @stack_dir "stacks/elixir"

  @doc false
  # The dependency name of the playbook; its `mix.lock` entry pins the sha.
  def playbook_name, do: @playbook

  @doc false
  # `Mix.Project.deps_paths/0` with string names, or none when the project's deps cannot be loaded.
  @spec paths() :: %{String.t() => Path.t()}
  def paths do
    Map.new(Mix.Project.deps_paths(), fn {name, path} -> {Atom.to_string(name), path} end)
  rescue
    # rescue-ok: boundary: deps_paths/0 raises when the project's deps cannot be loaded; no deps then means the defaults
    _ ->
      %{}
  end

  @doc false
  # The absolute folder of dependency `name`: the one Mix knows (this is what makes `deps_path:`
  # and `MIX_DEPS_PATH` work), else `deps/<name>`.
  @spec path(Path.t(), %{String.t() => Path.t()}, String.t()) :: Path.t()
  def path(root, paths, name),
    do: Path.expand(Map.get(paths, name, Path.join("deps", name)), root)

  @doc false
  # The playbook is the git checkout's root. For the documented `subdir: "stacks/elixir/checks"`
  # dependency Mix reports the package's folder, so its parent three levels up is taken when that
  # one holds the stack. Only then: a missing `deps/` must never adopt an unrelated parent.
  @spec playbook(Path.t(), %{String.t() => Path.t()}) :: Path.t()
  def playbook(root, paths) do
    dep = path(root, paths, @playbook)
    above = Path.expand("../../..", dep)

    if File.dir?(dep) and Path.join(above, @stack_dir <> "/checks") == dep and
         not File.dir?(Path.join(dep, @stack_dir)),
       do: above,
       else: dep
  end

  @doc false
  @spec lock(Path.t()) :: String.t()
  def lock(root) do
    case File.read(Path.join(root, "mix.lock")) do
      {:ok, text} -> text
      {:error, _} -> ""
    end
  end

  @doc false
  # The commit of a git dep, the version of a hex dep, "unlocked" for any other.
  @spec version(String.t(), String.t()) :: String.t()
  def version(lock, name) do
    name = Regex.escape(name)

    with nil <- Regex.run(~r/"#{name}": \{:git, "[^"]*", "([0-9a-f]+)"/, lock),
         nil <- Regex.run(~r/"#{name}": \{:hex, :[a-z_]+, "([^"]+)"/, lock) do
      "unlocked"
    else
      [_, version] -> version
    end
  end

  @doc false
  # The git URL of a git dep, nil when it is not locked as one.
  @spec git_url(String.t(), String.t()) :: String.t() | nil
  def git_url(lock, name) do
    case Regex.run(~r/"#{Regex.escape(name)}": \{:git, "([^"]*)"/, lock) do
      [_, url] -> url
      nil -> nil
    end
  end

  @doc false
  # The `tag:` option of a git dep, nil when it is not locked as one or has no tag.
  @spec tag(String.t(), String.t()) :: String.t() | nil
  def tag(lock, name) do
    locked = ~r/"#{Regex.escape(name)}": \{:git, "[^"]*", "[0-9a-f]+", \[([^\]]*)\]/

    with [_, opts] <- Regex.run(locked, lock),
         [_, tag] <- Regex.run(~r/(?:\A|[\s,])tag: "([^"]*)"/, opts) do
      tag
    else
      _ -> nil
    end
  end

  @doc false
  # Whether the project names `name` as a path dependency, which never appears in `mix.lock`.
  @spec path_dep?(String.t()) :: boolean()
  def path_dep?(name) do
    Enum.any?(Mix.Project.config()[:deps] || [], fn dep ->
      opts = if is_tuple(dep), do: elem(dep, tuple_size(dep) - 1)
      is_list(opts) and Atom.to_string(elem(dep, 0)) == name and Keyword.has_key?(opts, :path)
    end)
  end
end
