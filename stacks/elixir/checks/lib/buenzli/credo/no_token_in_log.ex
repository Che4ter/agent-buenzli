defmodule Buenzli.Credo.NoTokenInLog do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [
      patterns: ["token", "secret", "password", "_key$"],
      except: ["_id$", "_ids$", "^idempotency_key$"]
    ],
    explanations: [
      check: """
      Capability tokens and secrets never go into logs: a log line is read by more
      people, for longer, than the data it describes. Share codes are not in the default
      `patterns:` (a project may accept them in logs when they are short-lived and the
      operator needs them to find a record); add `"^share_code$"` where they are secret.

      Flags a `Logger` call whose arguments (including string interpolation, `inspect`
      and metadata keywords) reference a variable, a field (`x.token`) or a keyword key
      whose name matches `patterns:` and not `except:`. In a field access the last field
      decides: `user.api_key` is reported, `api_key.id` and an `except:` name of it are not,
      any other field of a secret value (`api_key.value`) is. A module attribute that the file
      sets to a literal string only (`@bucket_key "names.csv"`) holds a name, not a secret.
      Marker: `# token-log-ok: <reason>` (e.g. a name that only looks like a secret).
      """,
      params: [
        patterns: "Regex sources of secret value names.",
        except: "Regex sources of names that are fine (ids of keys)."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Credo.IssueMeta

  @levels [
    :debug,
    :info,
    :notice,
    :warning,
    :warn,
    :error,
    :critical,
    :alert,
    :emergency,
    :log,
    :metadata
  ]

  @regex_keys [:patterns, :except]

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)

    case Common.regex_list_problem(params, __MODULE__, @regex_keys) do
      nil -> check(source_file, params, issue_meta)
      problem -> [Common.issue(issue_meta, __MODULE__, problem, 1)]
    end
  end

  @impl true
  def run_on_all_source_files(exec, source_files, params) do
    problem = Common.regex_list_problem(params, __MODULE__, @regex_keys)

    Common.once_per_run(
      exec,
      source_files,
      params,
      __MODULE__,
      problem,
      &super(exec, source_files, &1)
    )
  end

  defp check(source_file, params, issue_meta) do
    {:ok, patterns} = Common.regex_list(params, __MODULE__, :patterns)
    {:ok, except} = Common.regex_list(params, __MODULE__, :except)
    lines = Credo.SourceFile.lines(source_file)

    ast = source_file |> Credo.SourceFile.ast() |> Calls.unpipe()
    aliases = Aliases.aliases(ast)

    rules = %{
      patterns: patterns,
      except: except,
      names: name_attributes(ast),
      lines: lines,
      issue_meta: issue_meta
    }

    {_ast, issues} =
      Macro.prewalk(ast, [], fn
        {_, meta, args} = node, acc ->
          found = logged(Calls.target(node, aliases), args, meta[:line], rules)
          {node, found ++ acc}

        node, acc ->
          {node, acc}
      end)

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  defp logged({"Logger", level}, args, line, rules) when level in @levels do
    for name <- secret_names(args, rules),
        not Common.marked?(rules.lines, line, ["token-log"]) do
      Common.issue(
        rules.issue_meta,
        __MODULE__,
        "Logger.#{level} logs `#{name}`: never log tokens or secrets.",
        line,
        to_string(name)
      )
    end
  end

  defp logged(_target, _args, _line, _rules), do: []

  defp secret_names(args, rules) do
    {_ast, names} = Macro.prewalk(args, [], &named(&1, &2, rules))

    names |> Enum.uniq() |> Enum.filter(&secret?(&1, rules))
  end

  # A field access: the last field decides, else the receiver is read.
  defp named({{:., _, [_receiver, field]}, _, []} = node, acc, rules) when is_atom(field) do
    cond do
      secret?(field, rules) -> {nil, [field | acc]}
      field == :id or matches?(field, rules.except) -> {nil, acc}
      true -> {node, acc}
    end
  end

  defp named({:@, _, [{name, _, _}]} = node, acc, rules) do
    if MapSet.member?(rules.names, name), do: {nil, acc}, else: {node, acc}
  end

  defp named({name, _, ctx} = node, acc, _rules) when is_atom(name) and is_atom(ctx),
    do: {node, [name | acc]}

  defp named({key, _value} = node, acc, _rules) when is_atom(key), do: {node, [key | acc]}
  defp named(node, acc, _rules), do: {node, acc}

  defp secret?(name, rules),
    do: matches?(name, rules.patterns) and not matches?(name, rules.except)

  defp matches?(name, regexes) do
    text = Atom.to_string(name)
    Enum.any?(regexes, &Regex.match?(&1, text))
  end

  # The attributes that every definition in the file sets to a literal string.
  defp name_attributes(ast) do
    {_ast, literal} =
      Macro.prewalk(ast, %{}, fn
        {:@, _, [{name, _, [value]}]} = node, acc ->
          {node, Map.update(acc, name, is_binary(value), &(&1 and is_binary(value)))}

        node, acc ->
          {node, acc}
      end)

    for {name, true} <- literal, into: MapSet.new(), do: name
  end
end
