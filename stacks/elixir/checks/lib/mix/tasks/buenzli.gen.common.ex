defmodule Mix.Tasks.Buenzli.Gen.Common do
  @moduledoc false
  # Shared argument parsing, validation and path helpers of the buenzli.gen.* generators.

  @module_regex ~r/\A[A-Z]\w*(\.[A-Z]\w*)*\z/
  @name_regex ~r/\A[a-z][a-z0-9_]*\z/
  @route "--edit takes a route without parameters, such as /notes"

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

        cond do
          not route?(opts[:edit]) -> usage_error(usage <> "\n" <> @route)
          valid? and valid_switches?(opts) -> {opts, positional}
          true -> usage_error(usage)
        end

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
      {:order, value} -> value in ~w(dmy ymd)
      _ -> true
    end)
  end

  defp route?(nil), do: true
  defp route?(value), do: Regex.match?(~r{\A/[\w/-]*\z}, value)

  defp usage_error(usage), do: Mix.raise("usage: " <> usage, exit_status: 2)

  @doc """
  What the context needs to compare the version a form sends. Without it the view compiles and the
  version protects nothing.
  """
  def version_steps(context, name) do
    """

    The form sends the version it was drawn from. The context has to compare it (ECTO-17):

      1. a migration, unless the table has the column:
           add :lock_version, :integer, null: false, default: 1

      2. the schema of #{name}, with the version cast like a field of the form:
           field :lock_version, :integer, default: 1

           |> cast(attrs, [..., :lock_version])
           |> validate_required([..., :lock_version])
           |> optimistic_lock(:lock_version)

      3. #{context}.update_#{name}/3, so that an old version is an error of the form and no crash:
           Repo.update(changeset, stale_error_field: :lock_version)

    Then fill the skipped tests; the one about another user's change proves the three.

    Every other form that calls update_#{name}/3 (`mix phx.gen.live` writes one) now needs the
    hidden input and the message too: without them its save is refused without a word.
    """
  end

  @doc "Writes a generated Elixir file, formatted: the length of the names decides where lines break."
  def create(path, source) do
    Mix.Generator.create_file(path, [Code.format_string!(source), ?\n])
  end

  @doc "The `alias` lines of `modules` for a template, in the order of Credo's AliasOrder."
  def aliases(modules),
    do: modules |> Enum.sort_by(&String.downcase/1) |> Enum.map_join("\n", &"  alias #{&1}")

  @doc "What the project needs for the shared `helper` (`Mod.fun`) of a generated catch-all."
  def helper_steps(helper) do
    {module, [fun]} = helper |> String.split(".") |> Enum.split(-1)

    """

    The catch-all handle_info/2 calls #{helper}/2, one function for all views (OTP-17). A project
    without it writes it once, or passes its own with --helper:

        defmodule #{Enum.join(module, ".")} do
          @moduledoc "What a view does with a message it does not know."
          require Logger

          @doc "Logs the kind of the message, never its content, and leaves the socket as it is."
          def #{fun}(message, socket) do
            Logger.debug("unhandled message \#{inspect(kind(message))} in \#{inspect(socket.view)}")
            {:noreply, socket}
          end

          defp kind(message) when is_tuple(message) and tuple_size(message) > 0, do: elem(message, 0)
          defp kind(message) when is_atom(message), do: message
          defp kind(_message), do: :other
        end
    """
  end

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
