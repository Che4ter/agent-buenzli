defmodule Mix.Tasks.Buenzli.RulesSync do
  @shortdoc "Generate .claude/rules from the playbook, upstream usage rules and house overlays"
  @moduledoc """
  Writes `.claude/rules/*.md` and `.claude/rules/glob-table.json`, for every stack that
  `buenzli.toml` lists. The one command of an Elixir project.

      mix buenzli.rules_sync             # write
      mix buenzli.rules_sync --check     # exit 1 if a generated file differs, is missing or stale (CI)
      mix buenzli.rules_sync --convert   # rewrite a buenzli.toml that lists the files (before 0.15)

  `buenzli fetch-rules` does the work: it reads the config, plans all files, refuses before the
  first write, and writes, compares or deletes. This task finds the binary, asks it what the
  config needs, collects what only Mix knows (`Buenzli.RulesSync.Request`), hands that over as a
  file and passes on the lines and the exit status. The rules come from the checkout of the
  `:buenzli_elixir` dependency at the commit `mix.lock` pins. The config and the generated header
  are described in `core/process/rule-delivery.md` of the playbook, section 5.

  ## The binary

  `BUENZLI_BIN` (an absolute path to an executable file) is checked against the `SHA256SUMS` of the
  pinned checkout, else a checksum-verified cache under `<build path>/buenzli/<version>/`, else a
  download of the release asset of this package's version, verified before it is cached.
  `BUENZLI_BIN_UNVERIFIED=1` (exactly `1`) skips the check of a `BUENZLI_BIN` and prints one
  warning line to stderr per run; a dev build or a path dependency needs it.
  Without a usable binary the task stops with one line that names the cause and `BUENZLI_BIN`.

  Exit status: 0 ok; 1 drift (`--check` only); 2 any other failure (usage, a `rules:` key left in
  `mix.exs`, an invalid `buenzli.toml`, no verified binary, the dependency not fetched or not
  locked, a missing source, a stale edit, a hand-written file or a link at an output, an
  unexpected raise). A refused run writes nothing.
  """

  use Mix.Task

  alias Buenzli.Deps
  alias Buenzli.RulesSync.Request

  @task "buenzli.rules_sync"

  @impl Mix.Task
  def run(argv) do
    # A `runtime: false` dependency: Mix pruned the OTP applications of the download.
    Buenzli.Binary.ensure_apps!()
    mode = parse!(argv)

    if Keyword.has_key?(Mix.Project.config(), :rules) do
      fail(
        "`rules:` in mix.exs is no longer read; the rule config is buenzli.toml at the project " <>
          "root. The 0.4.0 entry of the playbook's CHANGELOG.md describes the conversion; then " <>
          "remove `rules:` from mix.exs"
      )
    end

    sync(File.cwd!(), mode)
  rescue
    exception in Mix.Error ->
      reraise exception, __STACKTRACE__

    # A raise must never reach the shell as exit 1, which means drift.
    # rescue-ok: boundary: the task is the top of the call stack; any raise becomes exit 2
    exception ->
      Mix.raise(
        "#{@task}: unexpected failure (#{inspect(exception.__struct__)}): " <>
          Exception.message(exception),
        exit_status: 2
      )
  end

  defp parse!(argv) do
    case OptionParser.parse(argv, strict: [check: :boolean, convert: :boolean]) do
      {[], [], []} -> []
      {[check: true], [], []} -> ["--check"]
      {[convert: true], [], []} -> ["--convert"]
      _ -> Mix.raise("usage: mix buenzli.rules_sync [--check | --convert]", exit_status: 2)
    end
  end

  defp sync(root, mode) do
    # Named before the binary is looked for: without the checkout there is nothing to verify it with.
    playbook = Deps.playbook(root, Deps.paths())

    unless File.dir?(Path.join(playbook, "core")) do
      fail(
        "the playbook checkout #{Path.relative_to(playbook, root)} has no core/ folder. The " <>
          ":buenzli_elixir git dependency is not fetched: run `mix deps.get`"
      )
    end

    bin = Buenzli.Binary.resolve_for_task!(root, @task)

    with {:ok, needs} <- needs(bin, root, mode -- ["--check"]),
         {:ok, request} <- Request.build(root, needs) do
      hand_over(bin, root, request, mode)
    else
      {:error, message} -> fail(message)
    end
  end

  defp needs(bin, root, convert) do
    with {out, 0} <- fetch_rules(bin, root, ["--needs" | convert]),
         {:ok, %{"version" => 1, "packages" => _, "lists" => _, "edits_file" => _} = needs} <-
           JSON.decode(out) do
      {:ok, needs}
    else
      {out, status} when is_integer(status) and status > 0 ->
        failed(out, status)

      _ ->
        {:error,
         "the buenzli binary #{bin} does not answer as this version of :buenzli_elixir expects. " <>
           "Unset BUENZLI_BIN, or let it name the binary of the same release"}
    end
  end

  # The request goes through a file: `System.cmd/3` gives a program no input.
  defp hand_over(bin, root, request, mode) do
    dir = Path.join(Mix.Project.build_path(), "buenzli")
    file = Path.join(dir, "request-#{System.unique_integer([:positive])}-#{System.pid()}.json")
    File.mkdir_p!(dir)

    try do
      File.write!(file, JSON.encode!(request), [:exclusive])

      case fetch_rules(bin, root, ["--request", file | mode]) do
        {out, 0} ->
          relay(lines(out))

        {out, 1} ->
          relay(lines(out))
          exit({:shutdown, 1})

        {out, status} ->
          failed(out, status)
      end
    after
      File.rm(file)
    end
  end

  # Text mode: stderr is merged into the output.
  defp fetch_rules(bin, root, args) do
    # unsafe-ok: cmd: absolute path resolved and checksum-checked by Buenzli.Binary (or named
    # unverified by BUENZLI_BIN_UNVERIFIED=1), never a shell, fixed subcommand and an argument list
    System.cmd(bin, ["fetch-rules", "--root", root | args], stderr_to_stdout: true)
  end

  # The last error line of the binary is the message of the task, the lines before it are relayed.
  @spec failed(String.t(), pos_integer()) :: no_return()
  defp failed(out, status) do
    lines = lines(out)

    case Enum.find_index(lines, &error_line?/1) do
      nil ->
        relay(lines)
        fail("fetch-rules exited with #{status}")

      at ->
        {before, message} = Enum.split(lines, at)
        relay(before)
        Mix.raise(Enum.join(message, "\n"), exit_status: 2)
    end
  end

  defp error_line?(line) do
    String.starts_with?(line, "fetch-rules: ") and
      not String.starts_with?(line, ["fetch-rules: warning:", "fetch-rules: deleted "])
  end

  # A blank line stays: it is part of a message that shows a table.
  defp lines(out),
    do:
      out
      |> String.trim_trailing()
      |> String.split("\n")
      |> Enum.reject(&(out == "" and &1 == ""))

  defp relay(lines), do: Enum.each(lines, &Mix.shell().info(&1))

  # Every failure but drift is exit 2, so that CI can tell them apart.
  @spec fail(String.t()) :: no_return()
  defp fail(message), do: Mix.raise("#{@task}: #{message}. Nothing was written.", exit_status: 2)
end
