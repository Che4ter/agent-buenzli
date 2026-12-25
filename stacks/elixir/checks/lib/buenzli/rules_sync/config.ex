defmodule Buenzli.RulesSync.Config do
  @moduledoc """
  Reads the rule config of `mix buenzli.rules_sync` from `buenzli.toml` at the project root.

  `buenzli fetch-rules` (the Go binary `Buenzli.Binary.resolve/3` found) is the only TOML parser: it
  validates the whole file and prints the Elixir part as JSON (`--elixir-config`, machine
  mode: stdout only, exit 0 with the config or exit 2 with `{"error", "kind"}`, kind
  `"config"`). This module runs it and
  maps the JSON to the keyword list `Buenzli.RulesSync.build/1` takes as `:config`. The
  contract is section 5 of `core/process/rule-delivery.md` in the playbook.

  Internal to `Buenzli.RulesSync`; not a public API.
  """

  alias Buenzli.RulesSync.Options

  @config_version 1
  # The only `paths` shorthand; fetch-rules refuses every other `":<name>"`. No atom is ever
  # built from config input.
  @shorthands %{":oban_workers" => :oban_workers}

  @type reason :: {:bad_config, String.t()} | {:missing_checkout, Path.t()}

  @doc """
  Runs `<bin> fetch-rules --root <root> --elixir-config` and returns the decoded config as
  `[house_dir:, edits_file:, files: [{name, [sources:, paths:] ++ [house:]}]]`, `house_dir:`
  and `edits_file:` only when the project wrote them. `bin` is the absolute path
  `Buenzli.Binary.resolve/3` returned; `playbook` is relative to `root` or absolute. A checkout without a `core/` folder is `{:missing_checkout, playbook}`; nothing is
  run then.
  """
  @spec load(Path.t(), Path.t(), Path.t()) :: {:ok, keyword()} | {:error, reason()}
  def load(bin, root, playbook) do
    case fetch_rules(bin, root, playbook, ["--elixir-config"], stderr_to_stdout: false) do
      {:ok, {out, status}} -> decode(out, status)
      error -> error
    end
  end

  @doc """
  Runs `<bin> fetch-rules --root <root> <args>` and returns its output and exit status. `bin` is
  the absolute path `Buenzli.Binary.resolve/3` returned (already checked). `opts` are passed to
  `System.cmd/3` (`:stderr_to_stdout`). A checkout without `<playbook>/core` is
  `{:missing_checkout, playbook}`; nothing is run then. The one place that runs the binary.
  """
  @spec fetch_rules(Path.t(), Path.t(), Path.t(), [String.t()], keyword()) ::
          {:ok, {String.t(), non_neg_integer()}} | {:error, {:missing_checkout, Path.t()}}
  def fetch_rules(bin, root, playbook, args, opts) do
    root = Path.expand(root)

    with :ok <- check_checkout(root, playbook) do
      # unsafe-ok: cmd: absolute path resolved and checksum-checked by Buenzli.Binary (or named
      # unverified by BUENZLI_BIN_UNVERIFIED=1), never a shell, fixed subcommand and an argument list
      {:ok, System.cmd(bin, ["fetch-rules", "--root", root | args], opts)}
    end
  end

  @doc false
  @spec check_checkout(Path.t(), Path.t()) :: :ok | {:error, {:missing_checkout, Path.t()}}
  def check_checkout(root, playbook) do
    if File.dir?(Path.join(Path.expand(playbook, root), "core")),
      do: :ok,
      else: {:error, {:missing_checkout, playbook}}
  end

  @doc "True when the Mix project config still carries the pre-0.4.0 `rules:` key."
  @spec legacy_rules?(keyword()) :: boolean()
  def legacy_rules?(mix_config), do: Keyword.has_key?(mix_config, :rules)

  defp decode(out, status) do
    with true <- String.valid?(out),
         {:ok, json} <- JSON.decode(out) do
      from_json(json, status)
    else
      _ -> unexpected(out, status)
    end
  end

  defp from_json(%{"error" => error, "kind" => "config"}, 2) when is_binary(error),
    do: {:error, {:bad_config, error}}

  defp from_json(%{"version" => @config_version} = json, 0), do: to_keyword(json)

  defp from_json(%{"version" => version}, 0) when is_integer(version),
    do:
      bad(
        "fetch-rules --elixir-config printed config version #{version}; this :buenzli_elixir " <>
          "reads version #{@config_version} only"
      )

  defp from_json(json, status), do: unexpected(JSON.encode!(json), status)

  defp to_keyword(
         %{"house_dir" => house_dir, "edits_file" => edits_file, "files" => files} = json
       )
       when is_binary(house_dir) and is_binary(edits_file) and is_list(files) do
    files
    |> Enum.reduce_while({:ok, []}, fn file, {:ok, acc} ->
      case to_file(file) do
        {:ok, entry} -> {:cont, {:ok, [entry | acc]}}
        error -> {:halt, error}
      end
    end)
    |> case do
      {:ok, entries} ->
        house = written(json, :house_dir, house_dir, Options.default_house_dir())
        edits = written(json, :edits_file, edits_file, Options.default_edits_file())
        {:ok, house ++ edits ++ [files: Enum.reverse(entries)]}

      error ->
        error
    end
  end

  defp to_keyword(json), do: unexpected(JSON.encode!(json), 0)

  # Only a value that buenzli.toml wrote: it must exist, the default may not. An older binary
  # sets no `_set` mark; a value other than the default is then the project's own.
  defp written(json, key, value, default) do
    if json["#{key}_set"] == true or value != default, do: [{key, value}], else: []
  end

  defp to_file(%{"name" => name, "sources" => sources, "paths" => paths} = file)
       when is_binary(name) and is_list(sources) and is_list(paths) do
    with {:ok, paths} <- to_paths(paths),
         {:ok, house} <- to_house(file) do
      {:ok, {name, [sources: sources, paths: paths] ++ house}}
    end
  end

  defp to_file(other), do: unexpected(JSON.encode!(other), 0)

  # Only null (or an absent key) omits `:house`; any other non-string is refused, a second
  # line behind fetch-rules' own check.
  defp to_house(%{"house" => house}) when is_binary(house), do: {:ok, [house: house]}
  defp to_house(%{"house" => nil}), do: {:ok, []}
  defp to_house(%{"house" => _} = file), do: unexpected(JSON.encode!(file), 0)
  defp to_house(_file), do: {:ok, []}

  defp to_paths(paths) do
    Enum.reduce_while(paths, {:ok, []}, fn path, {:ok, acc} ->
      case path_entry(path) do
        {:ok, entry} -> {:cont, {:ok, acc ++ [entry]}}
        error -> {:halt, error}
      end
    end)
  end

  defp path_entry(":" <> _ = path) do
    case Map.fetch(@shorthands, path) do
      {:ok, atom} -> {:ok, atom}
      :error -> bad("unknown paths shorthand #{path}")
    end
  end

  defp path_entry(path), do: {:ok, path}

  defp unexpected(out, status) do
    shown = if String.valid?(out), do: String.slice(out, 0, 200), else: "(not UTF-8)"

    bad(
      "buenzli fetch-rules --elixir-config exit #{status} with unexpected output: #{inspect(shown)} " <>
        "(is the :buenzli_elixir checkout complete? run `mix deps.get`)"
    )
  end

  defp bad(message), do: {:error, {:bad_config, message}}
end
