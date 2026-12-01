defmodule PhoenixGuardrails.Credo.Common.Render do
  @moduledoc false
  # Work found in a render body: domain calls and event enumeration, in Elixir and in HEEx.

  alias PhoenixGuardrails.Credo.Common.Aliases
  alias PhoenixGuardrails.Credo.Common.Calls
  alias PhoenixGuardrails.Credo.Common.Heex

  @heex_call ~r/(?<![\w.@])([A-Z][A-Za-z0-9_]*(?:\.[A-Z][A-Za-z0-9_]*)*)\.([a-z_][A-Za-z0-9_]*[!?]?)\(/
  @heex_events ~r/\b(Enum|Stream)\.\w+[!?]?\(\s*@(\w*events)\b/

  @doc """
  Work found in a render body: `[{trigger, line}]` for domain calls (outside `allow`),
  `forbidden` calls and (unless `events: false`) `Enum`/`Stream` over an `@...events`
  assign, in the Elixir code and inside `~H` expressions.
  """
  def render_work(body, aliases, opts) do
    {_ast, acc} =
      body
      |> Calls.unpipe()
      |> Macro.prewalk([], fn
        {:sigil_H, meta, [{:<<>>, _, parts}, _mods]} = node, acc ->
          {node, heex_work(parts, meta, aliases, opts) ++ acc}

        node, acc ->
          {node, elixir_work(node, aliases, opts) ++ acc}
      end)

    Enum.reverse(acc)
  end

  defp elixir_work(node, aliases, opts) do
    case Calls.call_of(node, aliases) do
      {:remote, mod, fun, _arity, line} when is_binary(mod) ->
        cond do
          Map.get(opts, :events, true) and mod in ["Enum", "Stream"] and events_arg?(node) ->
            [{"#{mod}.#{fun} over an event log", line}]

          domain_call?(mod, fun, opts) ->
            [{"#{mod}.#{fun}", line}]

          true ->
            []
        end

      _ ->
        []
    end
  end

  defp events_arg?({_call, _meta, [{:@, _, [{name, _, _}]} | _]}) when is_atom(name),
    do: name |> Atom.to_string() |> String.ends_with?("events")

  defp events_arg?(_), do: false

  defp domain_call?(mod, fun, opts) do
    Calls.call_matches?(mod, fun, Map.get(opts, :forbidden, [])) or
      (String.starts_with?(mod <> ".", Map.get(opts, :context_prefix, "MyApp.")) and
         not Calls.call_matches?(mod, fun, Map.get(opts, :allow, [])) and
         not name_matches?(fun, Map.get(opts, :pure_names, [])))
  end

  @doc """
  True when the function name matches one of `globs` (`*` matches any run of
  characters: `"*?"`, `"max_*"`, `"*_label"`).
  """
  def name_matches?(fun, globs) when is_atom(fun) do
    name = Atom.to_string(fun)

    Enum.any?(globs, fn glob ->
      regex = glob |> String.split("*") |> Enum.map_join(".*", &Regex.escape/1)
      Regex.match?(Regex.compile!("\\A" <> regex <> "\\z"), name)
    end)
  end

  def name_matches?(_fun, _globs), do: false

  defp heex_work(parts, meta, aliases, opts) do
    text = Heex.sigil_text(parts)
    first = Heex.first_line(meta)

    text
    |> String.split("\n")
    |> Enum.with_index(first)
    |> Enum.flat_map(fn {line_text, line} ->
      calls =
        for [_, mod_text, fun] <- Regex.scan(@heex_call, line_text),
            mod = heex_module(mod_text, aliases, line),
            domain_call?(mod, String.to_atom(fun), opts),
            do: {"#{mod}.#{fun}", line}

      events =
        if Map.get(opts, :events, true),
          do:
            for(
              [_, mod, _name] <- Regex.scan(@heex_events, line_text),
              do: {"#{mod} over an event log", line}
            ),
          else: []

      calls ++ events
    end)
  end

  defp heex_module(text, aliases, line) do
    parts = text |> String.split(".") |> Enum.map(&String.to_atom/1)
    Aliases.full_name(parts, aliases, line)
  end
end
