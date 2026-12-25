defmodule Mix.Tasks.Buenzli.Gen.Common do
  @moduledoc false
  # Shared argument parsing, validation and path helpers of the buenzli.gen.* generators.

  @module_regex ~r/\A[A-Z]\w*(\.[A-Z]\w*)*\z/
  @name_regex ~r/\A[a-z][a-z0-9_]*\z/

  @doc """
  Parses `args` (strict `switches`) into `{opts, positional}`. Anything but exactly
  `length(kinds)` positional arguments of the given kinds (`:module`, `:view` (a module
  below the web namespace) or `:name`), an unknown switch or an invalid value raises `Mix.Error` with exit status 2 and the
  usage line; nothing is written.
  """
  def parse(args, switches, kinds, usage) do
    case OptionParser.parse(args, strict: switches) do
      {opts, positional, []} when length(positional) == length(kinds) ->
        valid? =
          Enum.zip(positional, kinds) |> Enum.all?(fn {value, kind} -> valid?(kind, value) end)

        if valid? and valid_switches?(opts), do: {opts, positional}, else: usage_error(usage)

      _ ->
        usage_error(usage)
    end
  end

  defp valid?(:module, value), do: Regex.match?(@module_regex, value)
  defp valid?(:view, value), do: valid?(:module, value) and String.contains?(value, ".")
  defp valid?(:name, value), do: Regex.match?(@name_regex, value)

  # `--helper Mod.fun`
  defp valid?(:helper, value) do
    case String.split(value, ".") |> Enum.split(-1) do
      {[_ | _] = mod, [fun]} ->
        Regex.match?(@module_regex, Enum.join(mod, ".")) and
          Regex.match?(~r/\A[a-z_][a-zA-Z0-9_]*[?!]?\z/, fun)

      _ ->
        false
    end
  end

  defp valid_switches?(opts) do
    Enum.all?(opts, fn
      {:helper, value} -> valid?(:helper, value)
      {:singular, value} -> valid?(:name, value)
      _ -> true
    end)
  end

  defp usage_error(usage), do: Mix.raise("usage: " <> usage, exit_status: 2)

  @doc "The last segment of a module name."
  def last(module), do: module |> String.split(".") |> List.last()

  @doc "The first segment of a module name: the app (or web) namespace."
  def prefix(module), do: module |> String.split(".") |> hd()

  def lib_path(root, module), do: Path.join([root, "lib", Macro.underscore(module) <> ".ex"])

  def test_path(root, module),
    do: Path.join([root, "test", Macro.underscore(module) <> "_test.exs"])

  @doc "The file of a LiveView: `lib/<app>_web/live/...`, where `phx.gen.live` writes."
  def live_path(root, module), do: Path.join([root, "lib", below_live(module) <> ".ex"])

  def live_test_path(root, module),
    do: Path.join([root, "test", below_live(module) <> "_test.exs"])

  defp below_live(module) do
    [web | rest] = module |> Macro.underscore() |> Path.split()
    Path.join([web, "live" | rest])
  end
end
