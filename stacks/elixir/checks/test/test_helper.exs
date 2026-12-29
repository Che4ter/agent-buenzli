for {name, why} <- [
      {"BUENZLI_BIN", "a built buenzli binary: go build -o <path> ./core/go/cmd/buenzli"},
      {"BUENZLI_BIN_UNVERIFIED",
       "1: the suite runs a dev build, which no SHA256SUMS names (the binary is checked by default)"}
    ],
    System.get_env(name) in [nil, ""] or
      (name == "BUENZLI_BIN_UNVERIFIED" and System.get_env(name) != "1") do
  Mix.raise(
    "the suite needs BUENZLI_BIN and BUENZLI_BIN_UNVERIFIED=1; #{name} must be set to #{why} " <>
      "(scripts/check sets both)"
  )
end

# In a git hook these variables name the user's repository; the suite runs git in temporary ones.
# The two that only carry `-c` settings stay, as in scripts/git_env.py.
{hook_variables, 0} = System.cmd("git", ["rev-parse", "--local-env-vars"])

for name <- String.split(hook_variables),
    name not in ["GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT"] do
  System.delete_env(name)
end

ExUnit.start()

defmodule Buenzli.ReleaseServer do
  @moduledoc """
  A tiny HTTP(S) server on 127.0.0.1 for the download tests. `routes` maps a request path to
  `{status, headers, body}` with a `body` of

    * a binary: sent whole with a `content-length`;
    * `{:await_hangup, binary}`: the head (with the real `content-length`) goes out, then the
      server waits for the client to close before it sends the body;
    * `{:chunked_await_hangup, chunks}`: chunked encoding; all chunks but the last go out, then
      the server waits for the client to close before it sends the last chunk.

  Every connection answers one request and closes. The server records `{:hangup, path}` when
  the client closed while it was waiting and `{:completed, path}` when it sent everything;
  `await/3` blocks (no sleep) until an event arrives. With `tls: true` it serves a certificate
  from `:public_key.pkix_test_data/1` that no trusted CA signed; `cacerts/1` returns its root
  (hand it to `Download.get/2` as `:cacerts` to trust it), and `san: "name"` gives the
  certificate that one DNS name.
  """

  use GenServer

  @wait_ms 5_000
  # The server makes its certificates and listens before its first answer. No test is about how
  # long that takes, and on a loaded machine it took more than the default 5 s of a call.
  @ready_ms 60_000

  def child_spec({routes, opts}) do
    %{id: {__MODULE__, make_ref()}, start: {__MODULE__, :start_link, [routes, opts]}}
  end

  def start_link(routes, opts \\ []), do: GenServer.start_link(__MODULE__, {routes, opts})

  @doc "The port the server listens on."
  def port(pid), do: GenServer.call(pid, :port, @ready_ms)

  @doc "The root certificate (DER) that signed the TLS certificate."
  def cacerts(pid), do: GenServer.call(pid, :cacerts, @ready_ms)

  @doc "Waits until `event` was recorded; returns `:ok` or `:timeout`."
  def await(pid, event, timeout \\ @wait_ms) do
    GenServer.call(pid, {:await, event}, timeout + 1_000)
    |> case do
      :ok -> :ok
      :pending -> await_message(event, timeout)
    end
  end

  defp await_message(event, timeout) do
    receive do
      {:release_server_event, ^event} -> :ok
    after
      timeout -> :timeout
    end
  end

  @doc "All events recorded so far, oldest first."
  def events(pid), do: GenServer.call(pid, :events)

  @impl true
  def init({routes, opts}) do
    tls? = Keyword.get(opts, :tls, false)
    san = Keyword.get(opts, :san)

    {:ok, %{routes: routes, tls?: tls?, san: san, events: [], waiters: []}, {:continue, :listen}}
  end

  @impl true
  def handle_continue(:listen, state) do
    base = [:binary, active: false, ip: {127, 0, 0, 1}, reuseaddr: true]

    {transport, listen, cacerts} =
      if state.tls? do
        %{server_config: cfg, client_config: client} = pki(state.san)
        {:ssl, :ssl.listen(0, base ++ cfg), Keyword.fetch!(client, :cacerts)}
      else
        {:gen_tcp, :gen_tcp.listen(0, base), []}
      end

    {:ok, sock} = listen
    {:ok, {_, port}} = sockname(transport, sock)
    server = self()
    spawn_link(fn -> accept_loop(transport, sock, state.routes, server) end)
    {:noreply, Map.merge(state, %{port: port, transport: transport, cacerts: cacerts})}
  end

  defp sockname(:gen_tcp, sock), do: :inet.sockname(sock)
  defp sockname(:ssl, sock), do: :ssl.sockname(sock)

  defp pki(san) do
    digest = [{:digest, :sha256}, {:key, {:namedCurve, :secp256r1}}]
    peer = if san, do: [{:extensions, [san_extension(san)]} | digest], else: digest

    :public_key.pkix_test_data(%{
      server_chain: %{root: digest, peer: peer},
      client_chain: %{root: digest, peer: digest}
    })
  end

  # subjectAltName with one dNSName
  defp san_extension(name), do: {:Extension, {2, 5, 29, 17}, false, [{:dNSName, ~c"#{name}"}]}

  @impl true
  def handle_call(:port, _from, state), do: {:reply, state.port, state}
  def handle_call(:cacerts, _from, state), do: {:reply, state.cacerts, state}
  def handle_call(:events, _from, state), do: {:reply, Enum.reverse(state.events), state}

  def handle_call({:await, event}, {from, _}, state) do
    if event in state.events do
      {:reply, :ok, state}
    else
      {:reply, :pending, %{state | waiters: [{from, event} | state.waiters]}}
    end
  end

  @impl true
  def handle_cast({:event, event}, state) do
    {hit, rest} = Enum.split_with(state.waiters, fn {_, e} -> e == event end)
    Enum.each(hit, fn {pid, e} -> send(pid, {:release_server_event, e}) end)
    {:noreply, %{state | events: [event | state.events], waiters: rest}}
  end

  defp accept_loop(transport, sock, routes, server) do
    case accept(transport, sock) do
      {:ok, conn} ->
        pid = spawn(fn -> serve(transport, conn, routes, server) end)
        _ = transport.controlling_process(conn, pid)
        send(pid, :go)
        accept_loop(transport, sock, routes, server)

      {:error, _} ->
        :ok
    end
  end

  defp accept(:gen_tcp, sock), do: :gen_tcp.accept(sock)

  defp accept(:ssl, sock), do: :ssl.transport_accept(sock)

  defp serve(transport, conn, routes, server) do
    receive do
      :go -> :ok
    end

    with :ok <- handshake(transport, conn),
         {:ok, path} <- read_request(transport, conn, "") do
      respond(transport, conn, path, Map.get(routes, path, {404, [], "not found"}), server)
    end

    transport.close(conn)
  end

  defp handshake(:gen_tcp, _conn), do: :ok

  defp handshake(:ssl, conn) do
    case :ssl.handshake(conn, 5_000) do
      {:ok, _} -> :ok
      _ -> :error
    end
  end

  defp read_request(transport, conn, acc) do
    if String.contains?(acc, "\r\n\r\n") do
      ["GET", path | _] = acc |> String.split("\r\n", parts: 2) |> hd() |> String.split(" ")
      {:ok, path}
    else
      case transport.recv(conn, 0, 5_000) do
        {:ok, data} -> read_request(transport, conn, acc <> data)
        _ -> :error
      end
    end
  end

  defp respond(transport, conn, path, {status, headers, body}, server) do
    head = fn extra ->
      lines = for {k, v} <- headers ++ extra ++ [{"connection", "close"}], do: "#{k}: #{v}\r\n"
      "HTTP/1.1 #{status} X\r\n" <> Enum.join(lines) <> "\r\n"
    end

    event =
      case body do
        {:await_hangup, bin} ->
          transport.send(conn, head.([{"content-length", byte_size(bin)}]))
          finish(transport, conn, path, fn -> transport.send(conn, bin) end)

        {:chunked_await_hangup, chunks} ->
          transport.send(conn, head.([{"transfer-encoding", "chunked"}]))
          {init, [last]} = Enum.split(chunks, -1)
          Enum.each(init, &transport.send(conn, chunk(&1)))

          finish(transport, conn, path, fn -> transport.send(conn, chunk(last) <> "0\r\n\r\n") end)

        bin when is_binary(bin) ->
          transport.send(conn, head.([{"content-length", byte_size(bin)}]) <> bin)
          {:completed, path}
      end

    GenServer.cast(server, {:event, event})
  end

  defp finish(transport, conn, path, send_rest) do
    case transport.recv(conn, 0, @wait_ms) do
      # a client that closes with unread data resets the connection, so the error can be
      # more than :closed; only a wait that ran out means the client stayed connected
      {:error, reason} when reason != :timeout ->
        {:hangup, path}

      _ ->
        send_rest.()
        {:completed, path}
    end
  end

  defp chunk(data), do: Integer.to_string(byte_size(data), 16) <> "\r\n" <> data <> "\r\n"
end

defmodule Buenzli.TomlFixture do
  @moduledoc """
  Writes a `buenzli.toml` fixture and a playbook checkout (a folder with `core/`), so
  `Buenzli.RulesSync.Config.load/2` runs the real parser: the binary of `BUENZLI_BIN`.
  """

  @doc "Writes `body` as `<root>/buenzli.toml`; returns `root`."
  def write_toml!(root, body) do
    File.write!(Path.join(root, "buenzli.toml"), body)
    root
  end

  @doc "Creates `<playbook>/core/` (what a playbook checkout is told by); returns `playbook`."
  def checkout!(playbook) do
    File.mkdir_p!(Path.join(playbook, "core"))
    playbook
  end

  @doc """
  Writes a fake `buenzli` binary (a shell script) at `path`: it writes `stderr` to stderr and
  `stdout` to stdout, appends its arguments (one per line) to `<path>.args`, and exits
  `status`. Returns `path`.
  """
  def fake_bin!(path, stdout, status, stderr \\ "") do
    File.mkdir_p!(Path.dirname(path))

    File.write!(path, """
    #!/bin/sh
    printf '%s\\n' "$@" >> '#{path}.args'
    printf '%s' #{sh_quote(stderr)} >&2
    printf '%s' #{sh_quote(stdout)}
    exit #{status}
    """)

    File.chmod!(path, 0o755)
    path
  end

  @doc """
  Points `BUENZLI_BIN` at `path` (or unsets it for `nil`) until the test ends. The variable is
  process-global: a module that calls this is `async: false`.
  """
  def put_bin!(path) do
    old = System.get_env("BUENZLI_BIN")

    ExUnit.Callbacks.on_exit(fn ->
      if old, do: System.put_env("BUENZLI_BIN", old), else: System.delete_env("BUENZLI_BIN")
    end)

    if path, do: System.put_env("BUENZLI_BIN", path), else: System.delete_env("BUENZLI_BIN")
  end

  defp sh_quote(text), do: "'" <> String.replace(text, "'", ~S('\'')) <> "'"

  # Synthetic identity and dates: CI sets no git identity, and the user's global config
  # (signing, hooks) must not reach the fixture repo.
  @git_env [
    {"GIT_AUTHOR_NAME", "Demo Author"},
    {"GIT_AUTHOR_EMAIL", "demo@example.invalid"},
    {"GIT_COMMITTER_NAME", "Demo Author"},
    {"GIT_COMMITTER_EMAIL", "demo@example.invalid"},
    {"GIT_AUTHOR_DATE", "2026-01-01T00:00:00Z"},
    {"GIT_COMMITTER_DATE", "2026-01-01T00:00:00Z"},
    {"GIT_CONFIG_GLOBAL", "/dev/null"},
    {"GIT_CONFIG_NOSYSTEM", "1"}
  ]

  @doc """
  Makes `playbook` a git checkout of the playbook: `checkout!/1`, then `files` (relative
  path to content), committed
  with a synthetic identity. Returns the HEAD sha.
  """
  def checkout!(playbook, files) do
    checkout!(playbook)

    Enum.each(files, fn {rel, content} ->
      path = Path.join(playbook, rel)
      File.mkdir_p!(Path.dirname(path))
      File.write!(path, content)
    end)

    git!(playbook, ["init", "-q"])
    git!(playbook, ["add", "-A"])
    git!(playbook, ["-c", "commit.gpgsign=false", "commit", "-q", "--no-verify", "-m", "fixture"])
    playbook |> git!(["rev-parse", "HEAD"]) |> String.trim()
  end

  @doc "The files below `dir` as a map of relative path to content (for `checkout!/2`)."
  def tree(dir) do
    for path <- Path.wildcard(Path.join(dir, "**"), match_dot: true),
        File.regular?(path),
        into: %{},
        do: {Path.relative_to(path, dir), File.read!(path)}
  end

  @doc "Writes `<root>/mix.lock` locking `:buenzli_elixir` at `sha`; returns `root`."
  def lock!(root, sha) do
    File.write!(
      Path.join(root, "mix.lock"),
      ~s(%{\n  "buenzli_elixir": {:git, "u", "#{sha}", []},\n}\n)
    )

    root
  end

  defp git!(dir, args) do
    {out, 0} = System.cmd("git", args, cd: dir, env: @git_env, stderr_to_stdout: true)
    out
  end
end
