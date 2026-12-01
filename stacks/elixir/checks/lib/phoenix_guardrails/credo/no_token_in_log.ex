defmodule PhoenixGuardrails.Credo.NoTokenInLog do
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
      whose name matches `patterns:` and not `except:`.
      Marker: `# token-log-ok: <reason>` (e.g. a name that only looks like a secret).
      """,
      params: [
        patterns: "Regex sources of secret value names.",
        except: "Regex sources of names that are fine (ids of keys)."
      ]
    ]

  alias PhoenixGuardrails.Credo.Common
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

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    patterns = params |> Params.get(:patterns, __MODULE__) |> Enum.map(&Regex.compile!/1)
    except = params |> Params.get(:except, __MODULE__) |> Enum.map(&Regex.compile!/1)
    lines = Credo.SourceFile.lines(source_file)

    {_ast, issues} =
      source_file
      |> Credo.SourceFile.ast()
      |> Macro.prewalk([], fn
        {{:., _, [{:__aliases__, _, [:Logger]}, level]}, meta, args} = node, acc
        when level in @levels and is_list(args) ->
          found =
            for name <- secret_names(args, patterns, except),
                not Common.marked?(lines, meta[:line], ["token-log"]) do
              Common.issue(
                issue_meta,
                __MODULE__,
                "Logger.#{level} logs `#{name}`: never log tokens or secrets.",
                meta[:line],
                to_string(name)
              )
            end

          {node, found ++ acc}

        node, acc ->
          {node, acc}
      end)

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  defp secret_names(args, patterns, except) do
    {_ast, names} =
      Macro.prewalk(args, [], fn
        {{:., _, [_receiver, field]}, _, []} = node, acc when is_atom(field) ->
          {node, [field | acc]}

        {name, _, ctx} = node, acc when is_atom(name) and is_atom(ctx) ->
          {node, [name | acc]}

        {key, _value} = node, acc when is_atom(key) ->
          {node, [key | acc]}

        node, acc ->
          {node, acc}
      end)

    names
    |> Enum.uniq()
    |> Enum.filter(fn name ->
      text = Atom.to_string(name)

      Enum.any?(patterns, &Regex.match?(&1, text)) and
        not Enum.any?(except, &Regex.match?(&1, text))
    end)
  end
end
