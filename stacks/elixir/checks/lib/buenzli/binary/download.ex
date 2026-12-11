defmodule Buenzli.Binary.Download do
  @moduledoc """
  A bounded, verified HTTPS GET on OTP's `:httpc`, for the release assets of the `buenzli`
  binary. No Hex dependency.

  What it keeps (each is a binding constraint of the binary delivery, tested in
  `test/binary/download_test.exs`):

    * **TLS** (CFG-04): `verify: :verify_peer`, the OS CA store (`:public_key.cacerts_get/0`)
      and the hostname check of `:public_key.pkix_verify_hostname_match_fun(:https)`. No CA
      store is `{:tls, "no CA certificates in the OS store"}`. `:public_key` missing from the
      code path (Mix prunes OTP applications no project application lists; the Mix tasks call
      `Buenzli.Binary.ensure_apps!/0` first) is `{:missing_app, :public_key}`, never a CA error.
    * **Redirects** (UNSAFE-13): followed by hand (`autoredirect: false`), at most 5, only to
      hosts in `:allowed_hosts`, never from `https` to `http`. The host of the start URL must
      be in the list too.
    * **Size cap** (INPUT-03): 64 MiB by default, in bytes. A `content-length` above the cap
      is refused before the body is read; while streaming (`sync: false`,
      `stream: {:self, :once}`, `:httpc.stream_next/1` per chunk) the bytes are counted and
      the request is cancelled at the cap, which makes `:httpc` close the connection. The
      same cap is passed as the request option `max_body_size` because `:httpc` does not
      stream every body (inets 9.8.2, OTP 29.1, `httpc_handler.erl`). What is bounded in
      memory:
        * a 200/206 body with a `content-length`: streamed and counted here;
        * a 200/206 body without a length (read until close): streamed and counted here;
        * a chunked body: chunks that arrive in a later socket read than the headers are
          streamed (lines 529-561), but data in the same read as the headers is not (984-989),
          and `max_body_size` makes `:httpc` fail the request with `body_too_long` and close
          the connection once the decoded body passes the cap (`http_chunk.erl`);
        * any body with a `content-length` (also a non-200 one): `body_too_big` at the head
          (`httpc_handler.erl` 1014).
      The `{:too_large, n}` of the `max_body_size` paths is `max_bytes + 1` (known to be
      above the cap, not the true size).
      **Residual case, not bounded:** a close-delimited body (no `content-length`, not
      chunked) on a status other than 200/206, for example an error page. `httpc` defaults
      the length to `-1` (`http_internal.hrl` 65), which passes the `max_body_size` check,
      `httpc_response:whole_body/2` keeps accumulating, and `stream/3` does not stream a
      non-200/206 body, so the handler holds it until the server closes or the 60 s request
      deadline fires. The peer is an allow-listed, TLS-verified host, and `:httpc` offers no
      option that closes this.
    * **Late messages:** `:httpc.cancel_request/2` is a cast. A chunk or a timeout message of
      a cancelled request can still reach the caller after `get/2` returned. Receives match
      the request id, so a later call ignores it, but it stays in the mailbox; a caller that
      cares runs `get/2` in its own process.
    * **Timeouts** (OTP-07): connect 10 s; the whole call, redirects included, 60 s; every
      receive waits at most the time left.
    * **Proxy**: `HTTPS_PROXY`/`https_proxy` and `NO_PROXY`/`no_proxy` are converted by
      `proxy_options/1` to the `:https_proxy` option of the private `:httpc` profile
      `:buenzli` (never the consumer's default profile), so `:httpc` decides every hop.
      `:httpc.set_options/2` cannot unset a proxy, so a call without one restarts the profile
      when an earlier call set one (profile start and restart run under a `:global` lock, and a
      restart happens only if the proxy is still set once the lock is held, so concurrent
      resets restart it once and do not kill each other's request). A restart still ends a
      request that another process has in flight on this profile when an earlier proxy is
      cleared, which a Mix task does not have. Credentials in the proxy URL and an `https://`
      proxy URL (`:httpc` speaks plain TCP to its proxy) are refused (not supported). `ALL_PROXY` is not
      read, and a proxy URL without a port defaults to 80 (curl uses 1080).

  ## Hosts GitHub redirects to

  Production allow-list (`default_allowed_hosts/0`): `github.com`, the host of a release
  download URL, and `release-assets.githubusercontent.com`, the host GitHub answers a
  release-asset download with. Observed 2026-12-09 with
  `curl -sI https://github.com/cli/cli/releases/download/v2.106.1/gh_2.106.1_checksums.txt`:
  `302` with `location: https://release-assets.githubusercontent.com/github-production-release-asset/...`.
  Older assets answered with `objects.githubusercontent.com`; it is not on the list because
  the current answer does not use it. When GitHub moves the host, a download fails with
  `{:redirect_refused, host}` naming it, and this list is the one place to change.
  """

  @type reason ::
          {:http_status, pos_integer()}
          | {:redirect_refused, String.t()}
          | {:too_large, non_neg_integer()}
          | {:network, String.t()}
          | {:tls, String.t()}
          | {:missing_app, atom()}

  @profile :buenzli
  @max_bytes 67_108_864
  @max_redirects 5
  @connect_timeout 10_000
  @timeout 60_000
  @allowed_hosts ["github.com", "release-assets.githubusercontent.com"]
  @redirect_statuses [301, 302, 303, 307, 308]
  @user_agent ~c"buenzli-mix"
  # The lock is per Erlang VM and held only for a profile start or restart. Waiting for it
  # is bounded by time, half of :timeout (30 s by default), so the refusal always comes
  # before the caller's own wait (:timeout plus 5 s) gives up.
  @lock_poll_ms 50
  @lock_text "another download in this Mix run holds the download lock"

  @doc "The hosts a production download may talk to."
  @spec default_allowed_hosts() :: [String.t()]
  def default_allowed_hosts, do: @allowed_hosts

  @doc """
  GETs `url` and returns the body.

  Options (defaults are the constraints above): `:allowed_hosts`, `:max_bytes`,
  `:max_redirects`, `:connect_timeout` (ms), `:timeout` (ms, whole call), `:env` (a map, default
  `System.get_env()`, read for the proxy). Tests only: `:cacerts` (DER list, default the OS
  store) and `:cacerts_fun` (the zero-arity function that reads the OS store, default
  `:public_key.cacerts_get/0`). The wait for the profile lock is half of `:timeout`, in milliseconds; when it
  runs out the call returns `{:error, {:network, "another download in this Mix run holds
  the download lock"}}`.
  """
  @spec get(String.t(), keyword()) :: {:ok, binary()} | {:error, reason()}
  def get(url, opts \\ []) when is_binary(url) do
    cfg = %{
      hosts: Keyword.get(opts, :allowed_hosts, @allowed_hosts),
      max_bytes: Keyword.get(opts, :max_bytes, @max_bytes),
      max_redirects: Keyword.get(opts, :max_redirects, @max_redirects),
      connect_timeout: Keyword.get(opts, :connect_timeout, @connect_timeout),
      deadline: now() + Keyword.get(opts, :timeout, @timeout),
      cacerts: Keyword.get(opts, :cacerts),
      cacerts_fun: Keyword.get(opts, :cacerts_fun, &:public_key.cacerts_get/0)
    }

    env = Keyword.get_lazy(opts, :env, &System.get_env/0)

    with :ok <- check_start(url, cfg.hosts),
         :ok <- prepare_profile(env, now() + div(Keyword.get(opts, :timeout, @timeout), 2)) do
      follow(url, cfg, 0)
    end
  end

  defp check_start(url, hosts) do
    case URI.parse(url) do
      %URI{scheme: scheme, host: host} when scheme in ["http", "https"] and is_binary(host) ->
        if allowed?(host, hosts), do: :ok, else: {:error, {:redirect_refused, host}}

      _ ->
        {:error, {:redirect_refused, "unsupported URL"}}
    end
  end

  defp follow(url, cfg, hops) do
    case request(url, cfg) do
      {:redirect, location} ->
        with {:ok, next} <- next_url(url, location, cfg.hosts),
             :ok <- within_hops(hops, cfg.max_redirects) do
          follow(next, cfg, hops + 1)
        end

      other ->
        other
    end
  end

  defp within_hops(hops, max) when hops < max, do: :ok
  defp within_hops(_hops, _max), do: {:error, {:redirect_refused, "too many redirects"}}

  @doc """
  Decides whether a redirect from `current` to `location` (absolute or relative) is followed:
  `{:ok, absolute_url}`, or `{:error, {:redirect_refused, why}}` for a host outside `hosts`
  (`why` is the host), a scheme other than `http`/`https`, or a downgrade (`"https to http"`).
  """
  @spec next_url(String.t(), String.t(), [String.t()]) ::
          {:ok, String.t()} | {:error, {:redirect_refused, String.t()}}
  def next_url(current, location, hosts) do
    from = URI.parse(current)

    case URI.new(location) do
      {:ok, _} ->
        target = URI.merge(from, location)

        cond do
          target.scheme not in ["http", "https"] or not is_binary(target.host) ->
            {:error, {:redirect_refused, "unsupported redirect target"}}

          from.scheme == "https" and target.scheme == "http" ->
            {:error, {:redirect_refused, "https to http"}}

          not allowed?(target.host, hosts) ->
            {:error, {:redirect_refused, target.host}}

          true ->
            {:ok, URI.to_string(target)}
        end

      {:error, _} ->
        {:error, {:redirect_refused, "unusable location"}}
    end
  end

  defp allowed?(host, hosts), do: String.downcase(host) in Enum.map(hosts, &String.downcase/1)

  # One request, streamed. Returns {:ok, body} | {:redirect, location} | {:error, reason}.
  defp request(url, cfg) do
    with {:ok, ssl} <- ssl_options(url, cfg.cacerts, cfg.cacerts_fun) do
      remaining = max(cfg.deadline - now(), 1)

      http_opts = [
        autoredirect: false,
        connect_timeout: min(cfg.connect_timeout, remaining),
        timeout: remaining,
        ssl: ssl
      ]

      headers = [{~c"user-agent", @user_agent}]

      opts = [
        sync: false,
        stream: {:self, :once},
        body_format: :binary,
        max_body_size: cfg.max_bytes
      ]

      # unsafe-ok: ssrf: the target is the release URL the package computes from its own
      # lock; the start host and every redirect hop must be in :allowed_hosts, and no hop
      # may downgrade to http
      case :httpc.request(:get, {String.to_charlist(url), headers}, http_opts, opts, @profile) do
        {:ok, id} -> receive_response(id, cfg)
        {:error, reason} -> {:error, classify(reason, cfg)}
      end
    end
  end

  defp ssl_options("https://" <> _, given, fun) do
    with {:ok, cacerts} <- if(given, do: {:ok, given}, else: cacerts(fun)) do
      {:ok,
       [
         verify: :verify_peer,
         cacerts: cacerts,
         customize_hostname_check: [
           match_fun: :public_key.pkix_verify_hostname_match_fun(:https)
         ]
       ]}
    end
  end

  defp ssl_options(_http_url, _cacerts, _fun), do: {:ok, []}

  # rescue-ok: boundary: two failures of the OS CA read get their own message: :undef is
  # :public_key missing from the code path (a missing OTP application, not a CA problem), and
  # {:failed_load_cacerts, _} is an OS without a readable CA store (a TLS failure); any other
  # error is a bug and is not caught
  defp cacerts(fun) do
    {:ok, fun.()}
  catch
    :error, :undef -> {:error, {:missing_app, :public_key}}
    :error, {:failed_load_cacerts, _} -> {:error, {:tls, "no CA certificates in the OS store"}}
  end

  defp receive_response(id, cfg) do
    receive do
      {:http, {^id, :stream_start, headers, pid}} ->
        start_stream(id, pid, headers, cfg)

      {:http, {^id, {{_version, status, _phrase}, headers, _body}}}
      when status in @redirect_statuses ->
        case header(headers, "location") do
          nil -> {:error, {:http_status, status}}
          location -> {:redirect, location}
        end

      {:http, {^id, {{_version, status, _phrase}, _headers, _body}}} ->
        {:error, {:http_status, status}}

      {:http, {^id, {:error, reason}}} ->
        {:error, classify(reason, cfg)}
    after
      remaining(cfg) -> abort(id, {:network, "timed out"})
    end
  end

  defp start_stream(id, pid, headers, cfg) do
    declared = headers |> header("content-length") |> parse_length()

    if declared && declared > cfg.max_bytes do
      abort(id, {:too_large, declared})
    else
      :ok = :httpc.stream_next(pid)
      stream(id, pid, cfg, [], 0)
    end
  end

  defp stream(id, pid, cfg, acc, size) do
    receive do
      {:http, {^id, :stream, chunk}} ->
        size = size + byte_size(chunk)

        if size > cfg.max_bytes do
          abort(id, {:too_large, size})
        else
          :ok = :httpc.stream_next(pid)
          stream(id, pid, cfg, [acc, chunk], size)
        end

      {:http, {^id, :stream_end, _headers}} ->
        {:ok, IO.iodata_to_binary(acc)}

      {:http, {^id, {:error, reason}}} ->
        {:error, classify(reason, cfg)}
    after
      remaining(cfg) -> abort(id, {:network, "timed out"})
    end
  end

  # Cancels the request (httpc closes the connection) and drops what is already queued.
  defp abort(id, reason) do
    :ok = :httpc.cancel_request(id, @profile)
    flush(id)
    {:error, reason}
  end

  defp flush(id) do
    receive do
      {:http, msg} when elem(msg, 0) == id -> flush(id)
    after
      0 -> :ok
    end
  end

  defp remaining(cfg), do: max(cfg.deadline - now(), 0)
  defp now, do: System.monotonic_time(:millisecond)

  defp header(headers, name) do
    Enum.find_value(headers, fn {k, v} ->
      if String.downcase(List.to_string(k)) == name, do: List.to_string(v)
    end)
  end

  defp parse_length(nil), do: nil

  defp parse_length(text) do
    case Integer.parse(text) do
      {n, ""} when n >= 0 -> n
      _ -> nil
    end
  end

  # httpc errors become a short summary, never an inspected term.
  defp classify({:failed_connect, parts}, _cfg) when is_list(parts) do
    cond do
      alert = Enum.find_value(parts, &tls_alert/1) -> {:tls, "TLS failure: #{alert}"}
      reason = Enum.find_value(parts, &inet_reason/1) -> {:network, reason}
      true -> {:network, "connection failed"}
    end
  end

  # httpc's own body cap (max_body_size): a content-length above it, or a chunked body that
  # grows past it. httpc has closed the connection by then, so the size is only known to be
  # above the cap: `max_bytes + 1`.
  defp classify(:body_too_big, cfg), do: {:too_large, cfg.max_bytes + 1}
  defp classify({:body_too_long, _max}, cfg), do: {:too_large, cfg.max_bytes + 1}
  defp classify(:timeout, _cfg), do: {:network, "timed out"}

  defp classify({:tls_alert, {alert, _}}, _cfg) when is_atom(alert),
    do: {:tls, "TLS failure: #{alert}"}

  defp classify(reason, _cfg) when is_atom(reason), do: {:network, humanize(reason)}
  defp classify(_reason, _cfg), do: {:network, "request failed"}

  defp tls_alert({:inet, _, {:tls_alert, {alert, _text}}}) when is_atom(alert),
    do: humanize(alert)

  defp tls_alert({:tls_alert, {alert, _text}}) when is_atom(alert), do: humanize(alert)
  defp tls_alert(_part), do: nil

  defp inet_reason({:inet, _, reason}) when is_atom(reason), do: humanize(reason)
  defp inet_reason(_part), do: nil

  defp humanize(atom), do: atom |> Atom.to_string() |> String.replace("_", " ")

  @doc """
  One short phrase per failure (the caller builds the line around it). `{:network, _}` and
  `{:tls, _}` carry a summary string, never a raw error term.
  """
  @spec error_text(reason()) :: String.t()
  def error_text({:http_status, status}), do: "the server answered HTTP #{status}"
  def error_text({:redirect_refused, why}), do: "refused a redirect (#{why})"
  def error_text({:too_large, bytes}), do: "the download exceeds the size limit (#{bytes} bytes)"
  def error_text({:network, summary}), do: "network error: #{summary}"
  def error_text({:tls, summary}), do: "TLS error: #{summary}"

  def error_text({:missing_app, app}),
    do: "the OTP application #{app} is not loaded (Buenzli.Binary.ensure_apps!/0 loads it)"

  # -- profile and proxy ----------------------------------------------------------------

  defp ensure_started do
    case Application.ensure_all_started([:inets, :ssl]) do
      {:ok, _apps} -> start_profile()
      {:error, _} -> {:error, {:network, "could not start the HTTP client"}}
    end
  end

  defp start_profile do
    case :inets.start(:httpc, profile: @profile) do
      {:ok, _pid} -> :ok
      {:error, {:already_started, _pid}} -> :ok
      {:error, _} -> {:error, {:network, "could not start the HTTP client"}}
    end
  end

  defp apply_proxy(env) do
    case proxy_options(env) do
      {:ok, []} -> reset_proxy()
      {:ok, options} -> set_proxy(options)
      {:error, message} -> {:error, {:network, "proxy setting refused: #{message}"}}
    end
  end

  defp set_proxy(options) do
    case :httpc.set_options(options, @profile) do
      :ok ->
        :ok

      {:error, _} ->
        {:error, {:network, "proxy setting refused: not accepted by the HTTP client"}}
    end
  end

  # set_options/2 rejects {:undefined, []}, so an earlier proxy is dropped by restarting the
  # profile (this also closes its idle connections).
  # Start, proxy setting and restart are one step under a :global lock, so a restart by one
  # caller cannot interleave with another caller's start.
  defp prepare_profile(env, lock_deadline) do
    id = {{__MODULE__, @profile}, self()}

    if acquire(id, lock_deadline) do
      try do
        with :ok <- ensure_started(), do: apply_proxy(env)
      after
        :global.del_lock(id, [node()])
      end
    else
      {:error, {:network, @lock_text}}
    end
  end

  defp acquire(id, deadline) do
    cond do
      :global.set_lock(id, [node()], 0) ->
        true

      now() >= deadline ->
        false

      true ->
        Process.sleep(@lock_poll_ms)
        acquire(id, deadline)
    end
  end

  defp reset_proxy do
    case :httpc.get_options([:https_proxy], @profile) do
      {:ok, [https_proxy: {:undefined, _}]} ->
        :ok

      _ ->
        _ = :inets.stop(:httpc, @profile)
        start_profile()
    end
  end

  @doc """
  The `:httpc.set_options/2` list for the proxy named in `env`: `{:ok, [https_proxy:
  {{host, port}, no_proxy}]}` (charlists), `{:ok, []}` for no proxy (unset, empty, or
  `NO_PROXY=*`), `{:error, message}` for a value that is not supported.

  The lower-case variable wins over the upper-case one, as in curl. A missing port is 80; a value without a scheme is read as
  `http://`. `NO_PROXY` is a comma list; `.dom` and `*.dom` both become httpc's `*.dom`.
  Credentials (`user:pass@`) are refused; the message does not repeat them.
  """
  @spec proxy_options(%{optional(String.t()) => String.t()}) ::
          {:ok, keyword()} | {:error, String.t()}
  def proxy_options(env) when is_map(env) do
    with value when is_binary(value) <- pick(env, "https_proxy", "HTTPS_PROXY"),
         {:ok, proxy} <- parse_proxy(value) do
      no_proxy = env |> pick("no_proxy", "NO_PROXY") |> no_proxy_list()

      if "*" in no_proxy do
        {:ok, []}
      else
        {:ok, [https_proxy: {proxy, no_proxy_entries(no_proxy)}]}
      end
    else
      nil -> {:ok, []}
      {:error, _} = error -> error
    end
  end

  defp pick(env, lower, upper) do
    case {env[lower], env[upper]} do
      {value, _} when is_binary(value) and value != "" -> String.trim(value)
      {_, value} when is_binary(value) and value != "" -> String.trim(value)
      _ -> nil
    end
  end

  defp parse_proxy(value) do
    text = if String.contains?(value, "://"), do: value, else: "http://" <> value

    case URI.new(text) do
      {:ok, %URI{userinfo: info}} when is_binary(info) ->
        {:error, "proxy credentials in the URL are not supported"}

      {:ok, %URI{scheme: scheme, host: host, port: port}}
      when scheme == "http" and is_binary(host) and host != "" and is_integer(port) ->
        {:ok, {String.to_charlist(host), port}}

      {:ok, %URI{scheme: "https"}} ->
        {:error, "an https:// proxy URL is not supported (use http://host:port)"}

      _ ->
        {:error, "the proxy URL is not usable (expected http://host:port)"}
    end
  end

  defp no_proxy_list(nil), do: []

  defp no_proxy_list(text) do
    text |> String.split(",") |> Enum.map(&String.trim/1) |> Enum.reject(&(&1 == ""))
  end

  # httpc matches host names and `*.dom` only; a CIDR range (`192.0.2.0/24`) would be compared
  # as a literal host and never match, so it is dropped, not passed on silently (INPUT-01).
  defp no_proxy_entries(entries) do
    {cidr, hosts} = Enum.split_with(entries, &String.contains?(&1, "/"))

    for entry <- cidr do
      Mix.shell().info(
        "buenzli: NO_PROXY entry #{entry} contains `/` (a CIDR range or a path), which the HTTP client cannot " <>
          "match; dropped (name the hosts instead)"
      )
    end

    Enum.map(hosts, &no_proxy_entry/1)
  end

  defp no_proxy_entry("*." <> _ = entry), do: String.to_charlist(entry)
  defp no_proxy_entry("." <> domain), do: String.to_charlist("*." <> domain)
  defp no_proxy_entry(entry), do: String.to_charlist(entry)
end
