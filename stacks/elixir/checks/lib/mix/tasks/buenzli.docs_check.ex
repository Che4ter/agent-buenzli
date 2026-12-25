defmodule Mix.Tasks.Buenzli.DocsCheck do
  @shortdoc "Check the project's docs against the docs format (buenzli docs check)"
  @moduledoc """
  The docs guard of an Elixir project: runs the project-pinned `buenzli` binary as
  `buenzli docs check --root <Git root>` and exits with its code (0 no findings, 1 findings,
  2 usage or config error). Its stdout is printed; its stderr is inherited unchanged.

      mix buenzli.docs_check                 # the Git root of the working folder
      mix buenzli.docs_check --root PATH     # another root

  The one form for CI, a gate alias (`gate: [..., "buenzli.docs_check"]`) or a project's
  ExUnit test; a test can also call `Buenzli.Binary.run/2` directly.

  ## Arguments

  `--root PATH` only, passed to the binary as given; without it the root is the Git toplevel
  of the working folder (`git rev-parse --show-toplevel`); outside a Git repository, or
  without `git` on the PATH, the task stops with exit 2. Any other argument stops it with the usage line (exit 2).

  ## The binary

  Resolved through `Buenzli.Binary.run/2`, exactly as `mix buenzli.rules_sync` does it:
  `BUENZLI_BIN` checked against the `SHA256SUMS` of the pinned checkout, else the verified
  cache, else a verified download. `BUENZLI_BIN_UNVERIFIED=1` skips the check of a
  `BUENZLI_BIN` and prints one warning line to stderr. Without a usable binary the task stops
  with one line that names the cause and `BUENZLI_BIN` (exit 2) and runs nothing.
  """

  use Mix.Task

  @task "buenzli.docs_check"
  @usage "usage: mix buenzli.docs_check [--root PATH]"

  @impl Mix.Task
  def run(argv) do
    root = argv |> parse!() |> docs_root!()

    case Buenzli.Binary.run(["docs", "check", "--root", root], task: @task) do
      {out, 0} ->
        IO.write(out)
        :ok

      {out, code} ->
        IO.write(out)
        exit({:shutdown, code})
    end
  end

  defp parse!(argv) do
    case OptionParser.parse(argv, strict: [root: :string]) do
      {opts, [], []} -> Keyword.get(opts, :root)
      _ -> Mix.raise(@usage, exit_status: 2)
    end
  end

  defp docs_root!(root) when is_binary(root), do: root

  defp docs_root!(nil) do
    git =
      System.find_executable("git") ||
        Mix.raise(@task <> ": git is not on the PATH; pass --root PATH", exit_status: 2)

    # unsafe-ok: cmd: the `git` found on the PATH with literal arguments, no shell
    case System.cmd(git, ["rev-parse", "--show-toplevel"], stderr_to_stdout: true) do
      {out, 0} ->
        String.trim_trailing(out, "\n")

      _ ->
        Mix.raise(
          @task <> ": not inside a Git repository; pass --root PATH",
          exit_status: 2
        )
    end
  end
end
