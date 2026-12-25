defmodule Buenzli.Credo.Common.Render do
  @moduledoc false
  # Work found in a render body: domain calls and event enumeration, in Elixir and in HEEx.
  # A domain call is work unless `Reads` knows that it only computes from its arguments.

  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.Heex
  alias Buenzli.Credo.Common.Reads

  @heex_call ~r/(?<![\w.@])([A-Z][A-Za-z0-9_]*(?:\.[A-Z][A-Za-z0-9_]*)*)\.([a-z_][A-Za-z0-9_]*[!?]?)\(/
  @heex_events ~r/\b(Enum|Stream)\.\w+[!?]?\(\s*@(\w*events)\b/

  @doc """
  Work found in a render body: `[{trigger, line}]` for domain calls (outside `allow` and
  `pure_names`, and not `:pure` in the run's `index`, see `Reads.effect/4`), `forbidden` calls
  and (unless `events: false`) `Enum`/`Stream` over an `@...events` assign, in the Elixir code
  and inside `~H` expressions.
  """
  def render_work(body, aliases, opts) do
    {_ast, acc} =
      body
      |> Calls.unpipe()
      |> Macro.prewalk([], fn
        {:sigil_H, meta, [{:<<>>, _, parts}, _mods]} = node, acc ->
          {node, heex_work(parts, meta, aliases, opts) ++ acc}

        node, acc ->
          call = Calls.named_call(node, aliases)
          {Calls.walk_into(node, call), elixir_work(node, call, opts) ++ acc}
      end)

    Enum.reverse(acc)
  end

  defp elixir_work(node, call, opts) do
    case call do
      {:remote, mod, fun, arity, line} when is_binary(mod) ->
        cond do
          Map.get(opts, :events, true) and mod in ["Enum", "Stream"] and events_arg?(node) ->
            [{"#{mod}.#{fun} over an event log", line}]

          domain_call?(mod, fun, opts, &Reads.effect(&1, mod, fun, arity)) ->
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

  # `effect` gives the callee's effect over an index; it is asked last, as it costs a walk.
  defp domain_call?(mod, fun, opts, effect) do
    Calls.call_matches?(mod, fun, Map.get(opts, :forbidden, [])) or
      (String.starts_with?(mod <> ".", Map.get(opts, :context_prefix, "MyApp.")) and
         not Calls.call_matches?(mod, fun, Map.get(opts, :allow, [])) and
         not name_matches?(fun, Map.get(opts, :pure_names, [])) and
         effect.(opts.index) != :pure)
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
    # a HEEx comment runs nothing
    text = parts |> Heex.sigil_text() |> Heex.blank_heex_comments()
    first = Heex.first_line(meta)

    # A template holds no `alias`, so its names are the ones in force where the sigil is: a
    # line inside it can lie past the last line of the branch around it.

    text
    |> String.split("\n")
    |> Enum.with_index(first)
    |> Enum.flat_map(fn {line_text, line} ->
      calls =
        for [_, mod_text, fun] <- Regex.scan(@heex_call, line_text),
            mod = heex_module(mod_text, aliases, meta[:line]),
            name = String.to_atom(fun),
            domain_call?(mod, name, opts, &Reads.effect(&1, mod, name)),
            do: {"#{mod}.#{fun}", line}

      calls ++ heex_events(line_text, line, Map.get(opts, :events, true))
    end)
  end

  defp heex_events(_line_text, _line, false), do: []

  defp heex_events(line_text, line, _enabled) do
    for [_, mod, _name] <- Regex.scan(@heex_events, line_text),
        do: {"#{mod} over an event log", line}
  end

  defp heex_module(text, aliases, line) do
    parts = text |> String.split(".") |> Enum.map(&String.to_atom/1)
    Aliases.full_name(parts, aliases, line)
  end
end
