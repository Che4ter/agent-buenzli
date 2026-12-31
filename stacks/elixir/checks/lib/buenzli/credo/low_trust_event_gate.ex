defmodule Buenzli.Credo.LowTrustEventGate do
  use Credo.Check,
    base_priority: :high,
    category: :warning,
    param_defaults: [depth: 4, optional_mounts: ["mount_current_*"]],
    explanations: [
      check: """
      A low-trust LiveView (a guest, an invite link) re-checks the actor on every event
      through a fail-closed `handle_event` hook that its `on_mount` attaches. A branch
      that continues without the hook (an invalid or expired link that still renders)
      leaves every `handle_event` of the view open. A delegated role (a signed-in account
      acting for someone) is not this check's case: `HelperWriteRecheck` covers it.

      Point `files:` only at the modules whose mounts serve nothing but a visitor without
      an account (a guest, an invite or share link, an app password), never at a regular
      mount (session auth, a registration toggle, the main auth hook): every `{:cont, _}`
      of such a mount without the hook is reported, and none of those reports is a
      finding. The check sees that a `handle_event` hook is attached, not what it checks.

      In each `on_mount/4` clause, every `{:cont, socket}` or `{:cont, socket, opts}` return
      must be on a path that calls `attach_hook(_, _, :handle_event, _)` (directly, in the
      returned expression, or in a local function on the path). An attach in one branch of an
      `if` or a `case` counts for that branch only, except in `if connected?(socket)`: the
      first render without a connection gets no event. `{:halt, _}` is fine.
      An optional-identity mount (`optional_mounts:`, the phx.gen.auth
      `mount_current_*` convention) only assigns who is there, for pages that serve
      visitors before any identity (a join page); it is not flagged. A module whose
      writes are re-checked per write instead (`HelperWriteRecheck`)
      is left out of the scope in the config.
      Marker: `# event-gate-ok: <reason>` on the on_mount line (a mount that only
      assigns and is always followed by a gated one).
      """,
      params: [
        depth: "How many local call levels to follow.",
        optional_mounts: "Name globs of on_mount names that only assign an optional identity."
      ]
    ]

  alias Buenzli.Credo.Common
  alias Buenzli.Credo.Common.Aliases
  alias Buenzli.Credo.Common.Calls
  alias Buenzli.Credo.Common.Paths
  alias Buenzli.Credo.Common.Render
  alias Credo.IssueMeta

  @impl true
  def run(%Credo.SourceFile{} = source_file, params \\ []) do
    issue_meta = IssueMeta.for(source_file, params)
    depth = Params.get(params, :depth, __MODULE__)
    optional = Params.get(params, :optional_mounts, __MODULE__)
    lines = Credo.SourceFile.lines(source_file)
    ast = source_file |> Credo.SourceFile.ast() |> Calls.unpipe()

    c = %{
      funs: Calls.functions(ast),
      aliases: Aliases.aliases(ast),
      depth: depth,
      required?: &attach_call?/1,
      wanted: &continues/1,
      # The function of a hook continues too (`{:cont, socket}`); that is no return of the mount.
      closures: false,
      # The first, dead render gets no event, so a hook is needed only on a connected socket.
      only_when: &match?({_, :connected?}, called(&1))
    }

    issues =
      for clause <- Map.get(c.funs, {:on_mount, 4}, []),
          not optional_mount?(clause, optional),
          not Common.marked?(lines, clause.line, ["event-gate"]),
          Paths.before(clause.body, c) != [] do
        Common.issue(
          issue_meta,
          __MODULE__,
          "on_mount(#{inspect(hd(clause.args))}) continues on a path without a fail-closed handle_event hook: " <>
            "attach_hook(socket, _, :handle_event, _) on every {:cont, _} branch.",
          clause.line,
          "on_mount"
        )
      end

    Common.finish(issues, __MODULE__, source_file, issue_meta)
  end

  defp optional_mount?(%{args: [name | _]}, globs) when is_atom(name),
    do: Render.name_matches?(name, globs)

  defp optional_mount?(_clause, _globs), do: false

  defp called({{:., _, [mod, fun]}, _, [_socket]}), do: {mod, fun}
  defp called({fun, _, [_socket]}) when is_atom(fun), do: {nil, fun}
  defp called(_condition), do: nil

  defp continues({:cont, _socket}), do: true
  defp continues({:{}, _, [:cont, _socket, _opts]}), do: true
  defp continues(_node), do: nil

  defp attach_call?({:attach_hook, _, [_, _, :handle_event, _]}), do: true
  defp attach_call?({{:., _, [_mod, :attach_hook]}, _, [_, _, :handle_event, _]}), do: true
  defp attach_call?(_), do: false
end
