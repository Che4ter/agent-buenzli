defmodule Buenzli.RulesSync.Request do
  @moduledoc """
  What only Mix and Elixir know about a project, for `buenzli fetch-rules --request`: the name of
  the app (in an umbrella each app with its folder), folder and locked version of the packages
  whose texts the config takes, the evaluated upstream edits and the files behind a shorthand.

  `needs` is the answer of `buenzli fetch-rules --needs`; the config is read there and nowhere
  here. The keys are those of the Go package `rulerequest`, which checks them.

  Internal to `mix buenzli.rules_sync`; not a public API.
  """

  alias Buenzli.Deps
  alias Buenzli.Files

  @version 1
  @by "mix buenzli.rules_sync"
  # The token of the headers written before 0.4.0, built from parts (never one literal).
  @formerly "mix " <> "guard" <> "rails.rules_sync"

  @doc false
  # `{:error, message}` when the project cannot be described; an edits file that raises, raises.
  @spec build(Path.t(), map()) :: {:ok, map()} | {:error, String.t()}
  def build(root, needs) do
    paths = Deps.paths()
    lock = Deps.lock(root)

    with {:ok, sha} <- playbook_sha(lock),
         {:ok, app} <- apps(),
         {:ok, edits} <- edits(root, needs) do
      {:ok,
       Map.merge(app, %{
         version: @version,
         by: @by,
         formerly: [@formerly],
         playbook: %{name: Deps.playbook_name(), path: Deps.playbook(root, paths), version: sha},
         packages: packages(root, paths, lock, needs["packages"]),
         edits: edits,
         lists: Map.new(needs["lists"], &{&1, files(root, app, &1)})
       })}
    end
  end

  # The header names the playbook's commit, so there has to be one.
  defp playbook_sha(lock) do
    name = Deps.playbook_name()

    case {Deps.version(lock, name), Deps.path_dep?(name)} do
      {"unlocked", true} ->
        {:error,
         "#{name} is a path dependency and path dependencies carry no commit, so the generated " <>
           "headers cannot name one. Use a git dependency, for example " <>
           "`git: \"file:///abs/path/to/clone\", ref: \"<sha>\"` (with `subdir: \"stacks/elixir/checks\"`)"}

      {"unlocked", false} ->
        {:error,
         "#{name} is not in mix.lock, so the generated headers would carry no commit. " <>
           "Run `mix deps.get` to lock it"}

      {sha, _} ->
        {:ok, sha}
    end
  end

  defp apps do
    case {Mix.Project.apps_paths(), Mix.Project.config()[:app]} do
      {nil, nil} ->
        {:error, "mix.exs names no `app:`"}

      {nil, app} ->
        {:ok, %{app: app}}

      {apps, _} ->
        {:ok, %{apps: for({name, path} <- Enum.sort(apps), do: %{name: name, path: path})}}
    end
  end

  # A package without a folder is left out; the binary names what the config wanted from it.
  defp packages(root, paths, lock, names) do
    for name <- names, path = Deps.path(root, paths, name), File.dir?(path) do
      %{name: name, path: path, version: Deps.version(lock, name)}
    end
  end

  # An edits file that the config names has to be there, the default one may be missing.
  defp edits(root, %{"edits_file" => name, "edits_file_set" => named}) do
    path = Path.join(root, name)

    cond do
      File.regular?(path) ->
        {edits, _} = Code.eval_file(path)

        if is_list(edits) and Enum.all?(edits, &is_map/1),
          do: {:ok, Enum.map(edits, &Map.take(&1, [:source, :action, :match, :with, :reason]))},
          else: {:error, "#{name} must evaluate to a list of maps"}

      named or File.exists?(path) ->
        {:error, "the edits_file #{inspect(name)} does not exist or is not a file"}

      true ->
        {:ok, []}
    end
  end

  # Every module that is an Oban worker, whatever its folder.
  defp files(root, app, ":oban_workers") do
    ["" | for(%{path: path} <- Map.get(app, :apps, []), do: path <> "/")]
    |> Enum.flat_map(&Files.list(root, &1 <> "lib/**/*.ex"))
    |> Enum.filter(&(File.read!(Path.join(root, &1)) =~ ~r/^\s*use Oban(?:\.Pro)?\.Worker\b/m))
    |> Enum.sort()
  end

  defp files(_root, _app, _unknown), do: []
end
