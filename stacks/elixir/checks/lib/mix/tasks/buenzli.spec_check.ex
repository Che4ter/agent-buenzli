defmodule Mix.Tasks.Buenzli.SpecCheck do
  @shortdoc "Check specs and plans of the spec phase (SPEC-01, SPEC-02, SPEC-08, SPEC-09)"
  @moduledoc """
  The pre-commit front end of the spec phase: runs the project-pinned `buenzli` binary as
  `buenzli spec-check --root <Mix project root> <args>` and forwards its stdout, stderr and exit
  code unchanged (0 no findings, 1 findings, 2 usage or config error).

      mix buenzli.spec_check docs/superpowers/specs/2026-01-01-topic-design.md
      mix buenzli.spec_check --plan docs/superpowers/plans/2026-01-01-topic.md
      mix buenzli.spec_check --staged          # the gate: specs and plans of the staged commit

  ## Arguments

  The task reads none of its arguments. They go to the binary verbatim, after `--root`; the
  binary parses them strictly (ELX-05) and refuses an unknown flag with exit 2. The task itself
  refuses nothing it does not read. `--root` is added from the working folder (the Mix project
  root) unless you pass your own; `--staged` looks at the whole commit from the Git toplevel
  either way.

  ## The binary

  Resolved once per run through `Buenzli.Binary` exactly as `mix buenzli.rules_sync` does it:
  `BUENZLI_BIN` checked against the `SHA256SUMS` of the pinned checkout, else the verified
  cache, else a verified download. `BUENZLI_BIN_UNVERIFIED=1` skips the check of a
  `BUENZLI_BIN` and prints one warning line to stderr. Without a usable binary the task stops
  with one line that names the cause and `BUENZLI_BIN` (exit 2) and runs nothing.
  """

  use Mix.Task

  @task "buenzli.spec_check"

  alias Buenzli.RulesSync.Options

  @impl Mix.Task
  def run(argv) do
    root = File.cwd!()
    bin = resolve_binary!(root)
    args = ["spec-check" | root_args(root, argv)] ++ argv

    # stdout goes through the group leader; stderr is the child's own, inherited unchanged.
    case System.cmd(bin, args, into: IO.stream(:stdio, :line), cd: root) do
      {_, 0} -> :ok
      {_, code} -> exit({:shutdown, code})
    end
  end

  defp root_args(root, argv) do
    if Enum.any?(argv, &(&1 == "--root" or String.starts_with?(&1, "--root="))),
      do: [],
      else: ["--root", root]
  end

  # The one place the binary is resolved per run, and the one place the unverified warning is
  # printed (the same warnings as `mix buenzli.rules_sync`).
  defp resolve_binary!(root) do
    playbook = Options.playbook(root, Options.mix_deps_paths())

    case Buenzli.Binary.resolve(root, Path.expand(playbook, root), task: @task) do
      {:ok, %{path: path, source: source}} ->
        if source == :env_unverified, do: Buenzli.Binary.warn_unverified(@task)

        if source in [:download, :cache],
          do: Buenzli.Binary.warn_unpinned(root, Buenzli.Binary.version(), @task)

        path

      {:error, {:no_binary, message}} ->
        Mix.raise(message, exit_status: 2)
    end
  end
end
