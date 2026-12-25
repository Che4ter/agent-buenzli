defmodule Buenzli.Credo.GenServerCallInOwner do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [server_uses: [GenServer, Phoenix.Channel]],
    explanations: [
      check: """
      `GenServer.call/cast` belongs in the module that implements the server: it
      owns the message protocol, the timeout and the `{:error, :timeout}` conversion.
      Other modules call the owner's public function.

      A module is an owner when its body has `use <module>` of a module in `server_uses:`
      (default `[GenServer, Phoenix.Channel]`: a channel is a GenServer; add a wrapper that itself does `use GenServer`, written with its
      full name) or `@behaviour GenServer`.
      """,
      params: [
        server_uses:
          "Modules whose `use` makes a module a server (default `[GenServer, Phoenix.Channel]`)."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Credo.IssueMeta

  @calls [:call, :cast, :multi_call]

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    uses = params |> Params.get(:server_uses, __MODULE__) |> Enum.map(&use_name/1)

    aliases = Aliases.aliases(Credo.SourceFile.ast(source_file))

    source_file
    |> Credo.Code.prewalk(&walk(&1, &2, issue_meta, {uses, aliases}))
    |> Common.finish(__MODULE__, source_file, issue_meta)
  end

  defp use_name(mod) when is_atom(mod),
    do: mod |> Atom.to_string() |> String.replace_prefix("Elixir.", "")

  defp use_name(name) when is_binary(name), do: name

  defp walk({:defmodule, _, [_name, [do: body]]} = ast, issues, issue_meta, owner) do
    if owner?(body, owner),
      do: {ast, issues},
      else: {ast, calls(body, issue_meta, elem(owner, 1)) ++ issues}
  end

  defp walk(ast, issues, _issue_meta, _owner), do: {ast, issues}

  defp owner?(body, {uses, aliases}) do
    {_, found?} =
      Macro.prewalk(body, false, fn
        {:defmodule, _, _}, acc ->
          {nil, acc}

        {:use, _, [mod | _]} = node, acc ->
          {node, acc or Calls.module_name(mod, aliases) in uses}

        {:@, _, [{:behaviour, _, [mod]}]} = node, acc ->
          {node, acc or Calls.module_name(mod, aliases) == "GenServer"}

        node, acc ->
          {node, acc}
      end)

    found?
  end

  defp calls(body, issue_meta, aliases) do
    {_, issues} =
      Macro.prewalk(body, [], fn
        {:defmodule, _, _}, acc ->
          {:skip, acc}

        {_, meta, _} = node, acc ->
          case Calls.target(node, aliases) do
            {"GenServer", fun} when fun in @calls ->
              {node, [issue(issue_meta, fun, meta[:line]) | acc]}

            _ ->
              {node, acc}
          end

        node, acc ->
          {node, acc}
      end)

    issues
  end

  defp issue(issue_meta, fun, line) do
    format_issue(issue_meta,
      message:
        "GenServer.#{fun} outside the server's own module: call the owner's public function.",
      trigger: "GenServer.#{fun}",
      line_no: line
    )
  end
end
