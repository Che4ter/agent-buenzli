defmodule Buenzli.Binary.DownloadTest do
  use ExUnit.Case, async: true
  import ExUnit.CaptureLog

  alias Buenzli.Binary.Download
  alias Buenzli.ReleaseServer

  @hosts ["127.0.0.1"]

  defp serve(routes, opts \\ []) do
    pid = start_supervised!({ReleaseServer, {routes, opts}})
    {pid, ReleaseServer.port(pid)}
  end

  defp url(port, path), do: "http://127.0.0.1:#{port}#{path}"

  defp get(port, path, opts \\ []) do
    Download.get(url(port, path), Keyword.merge([allowed_hosts: @hosts, env: %{}], opts))
  end

  describe "get/2" do
    test "returns the body of a 200" do
      {_, port} = serve(%{"/a" => {200, [], "hello"}})
      assert {:ok, "hello"} = get(port, "/a")
    end

    test "a non-2xx status is an error carrying the code" do
      {_, port} = serve(%{})
      assert {:error, {:http_status, 404}} = get(port, "/nope")
    end

    test "follows a redirect to another path on the same host" do
      {_, port} =
        serve(%{"/a" => {302, [{"location", "/b"}], ""}, "/b" => {200, [], "target"}})

      assert {:ok, "target"} = get(port, "/a")
    end

    test "follows an absolute redirect to an allowed host" do
      {_, port} = serve(%{"/b" => {200, [], "target"}})
      {_, port2} = serve(%{"/a" => {301, [{"location", url(port, "/b")}], ""}})
      assert {:ok, "target"} = get(port2, "/a")
    end

    test "refuses a redirect to a host outside the allow-list" do
      {_, port} = serve(%{"/a" => {302, [{"location", "http://evil.invalid/x"}], ""}})
      assert {:error, {:redirect_refused, "evil.invalid"}} = get(port, "/a")
    end

    test "refuses a start URL outside the allow-list" do
      assert {:error, {:redirect_refused, "evil.invalid"}} =
               Download.get("https://evil.invalid/x", allowed_hosts: @hosts, env: %{})
    end

    test "refuses the sixth chained redirect" do
      routes =
        for n <- 1..6, into: %{}, do: {"/r#{n}", {302, [{"location", "/r#{n + 1}"}], ""}}

      {_, port} = serve(Map.put(routes, "/r7", {200, [], "end"}))
      assert {:error, {:redirect_refused, "too many redirects"}} = get(port, "/r1")
    end

    test "five redirects are followed" do
      routes =
        for n <- 1..5, into: %{}, do: {"/r#{n}", {302, [{"location", "/r#{n + 1}"}], ""}}

      {_, port} = serve(Map.put(routes, "/r6", {200, [], "end"}))
      assert {:ok, "end"} = get(port, "/r1")
    end

    test "max_redirects is honoured" do
      {_, port} =
        serve(%{"/a" => {302, [{"location", "/b"}], ""}, "/b" => {200, [], "x"}})

      assert {:error, {:redirect_refused, "too many redirects"}} =
               get(port, "/a", max_redirects: 0)
    end

    test "a redirect without a location is a plain status error" do
      {_, port} = serve(%{"/a" => {302, [], ""}})
      assert {:error, {:http_status, 302}} = get(port, "/a")
    end

    test "content-length above max_bytes is refused and the client hangs up before the body" do
      {srv, port} = serve(%{"/big" => {200, [], {:await_hangup, String.duplicate("x", 100)}}})
      assert {:error, {:too_large, 100}} = get(port, "/big", max_bytes: 10)
      assert :ok = ReleaseServer.await(srv, {:hangup, "/big"})
    end

    test "a chunked body above max_bytes cancels the request before the last chunk" do
      chunks = List.duplicate(String.duplicate("x", 100), 10)
      {srv, port} = serve(%{"/chunky" => {200, [], {:chunked_await_hangup, chunks}}})
      assert {:error, {:too_large, n}} = get(port, "/chunky", max_bytes: 10)
      assert n > 10
      assert :ok = ReleaseServer.await(srv, {:hangup, "/chunky"})
    end

    test "a body exactly at max_bytes is accepted" do
      {_, port} = serve(%{"/a" => {200, [], "0123456789"}})
      assert {:ok, "0123456789"} = get(port, "/a", max_bytes: 10)
    end

    test "a closed port is a network error with a summary string" do
      {:ok, l} = :gen_tcp.listen(0, ip: {127, 0, 0, 1})
      {:ok, {_, port}} = :inet.sockname(l)
      :gen_tcp.close(l)

      assert {:error, {:network, text}} = get(port, "/a")
      assert is_binary(text)
      refute text =~ "{"
    end

    test "an untrusted certificate is a tls error (verify_peer is on)" do
      {_, port} = serve(%{"/a" => {200, [], "secret"}}, tls: true)

      capture_log(fn ->
        send(
          self(),
          {:result, Download.get("https://127.0.0.1:#{port}/a", allowed_hosts: @hosts, env: %{})}
        )
      end)

      assert_received {:result, {:error, {:tls, "TLS failure: unknown ca"}}}
    end

    test "a hostname mismatch is a tls error even when the CA is trusted" do
      {srv, port} = serve(%{"/a" => {200, [], "secret"}}, tls: true, san: "other.test")
      cacerts = ReleaseServer.cacerts(srv)

      capture_log(fn ->
        send(
          self(),
          {:result,
           Download.get("https://localhost:#{port}/a",
             allowed_hosts: ["localhost"],
             env: %{},
             cacerts: cacerts
           )}
        )
      end)

      assert_received {:result, {:error, {:tls, "TLS failure: " <> _}}}
    end

    test "the same trusted CA with a matching name is accepted (the mismatch test is not vacuous)" do
      {srv, port} = serve(%{"/a" => {200, [], "fine"}}, tls: true, san: "localhost")

      assert {:ok, "fine"} =
               Download.get("https://localhost:#{port}/a",
                 allowed_hosts: ["localhost"],
                 env: %{},
                 cacerts: ReleaseServer.cacerts(srv)
               )
    end

    test "a request that outlives the timeout is a network error and is cancelled" do
      {srv, port} = serve(%{"/slow" => {200, [], {:await_hangup, "late"}}})
      # the deadline must leave time to send the request: a client that gives up before the server
      # has read it leaves no hangup to record. Under the server's 5 s wait for that close.
      assert {:error, {:network, "timed out"}} = get(port, "/slow", timeout: 2_000)
      assert :ok = ReleaseServer.await(srv, {:hangup, "/slow"})
    end
  end

  describe "next_url/3 (the redirect decision)" do
    test "https to http is refused" do
      assert {:error, {:redirect_refused, "https to http"}} =
               Download.next_url("https://github.com/a", "http://github.com/b", ["github.com"])
    end

    test "a relative location keeps the scheme and host" do
      assert {:ok, "https://github.com/b"} =
               Download.next_url("https://github.com/a", "/b", ["github.com"])
    end

    test "host comparison ignores case" do
      assert {:ok, "https://Github.com/b"} =
               Download.next_url("https://github.com/a", "https://Github.com/b", ["github.com"])
    end

    test "a foreign host is refused by name" do
      assert {:error, {:redirect_refused, "evil.invalid"}} =
               Download.next_url("https://github.com/a", "https://evil.invalid/", ["github.com"])
    end

    test "a non-http scheme is refused" do
      assert {:error, {:redirect_refused, _}} =
               Download.next_url("https://github.com/a", "ftp://github.com/b", ["github.com"])
    end

    test "http to https is allowed" do
      assert {:ok, "https://github.com/b"} =
               Download.next_url("http://github.com/a", "https://github.com/b", ["github.com"])
    end
  end

  describe "proxy_options/1" do
    defp proxy(env), do: Download.proxy_options(env)

    test "unset means no proxy" do
      assert {:ok, []} = proxy(%{})
      assert {:ok, []} = proxy(%{"HTTPS_PROXY" => ""})
    end

    test "upper case variable" do
      assert {:ok, [https_proxy: {{~c"proxy.example", 3128}, []}]} =
               proxy(%{"HTTPS_PROXY" => "http://proxy.example:3128"})
    end

    test "lower case wins when both are set" do
      assert {:ok, [https_proxy: {{~c"lower.example", 8080}, []}]} =
               proxy(%{
                 "HTTPS_PROXY" => "http://upper.example:1",
                 "https_proxy" => "http://lower.example:8080"
               })
    end

    test "a missing port defaults to 80" do
      assert {:ok, [https_proxy: {{~c"p.example", 80}, []}]} =
               proxy(%{"https_proxy" => "http://p.example"})
    end

    test "an https:// proxy URL is refused (httpc speaks plain TCP to its proxy)" do
      assert {:error, text} = proxy(%{"https_proxy" => "https://p.example:3128"})
      assert text =~ "https://"
      assert {:error, _} = proxy(%{"https_proxy" => "https://p.example/"})
    end

    test "a scheme-less value is read as http" do
      assert {:ok, [https_proxy: {{~c"p.example", 3128}, []}]} =
               proxy(%{"https_proxy" => "p.example:3128"})
    end

    test "NO_PROXY: exact hosts, .dom and *.dom both become *.dom" do
      env = %{
        "https_proxy" => "http://p.example:1",
        "NO_PROXY" => "localhost, .corp.example,*.lan.example , 10.0"
      }

      assert {:ok, [https_proxy: {{~c"p.example", 1}, no_proxy}]} = proxy(env)

      assert no_proxy == [
               ~c"localhost",
               ~c"*.corp.example",
               ~c"*.lan.example",
               ~c"10.0"
             ]
    end

    test "NO_PROXY CIDR entries are dropped with one log line each" do
      env = %{
        "https_proxy" => "http://p.example:1",
        "NO_PROXY" => "localhost,192.0.2.0/24, 2001:db8::/32"
      }

      output =
        ExUnit.CaptureIO.capture_io(fn ->
          send(self(), {:result, proxy(env)})
        end)

      assert_received {:result, {:ok, [https_proxy: {_, [~c"localhost"]}]}}
      assert [first, second] = String.split(output, "\n", trim: true)
      assert first =~ "192.0.2.0/24"
      assert second =~ "2001:db8::/32"
    end

    test "lower case no_proxy wins over upper case" do
      env = %{
        "https_proxy" => "http://p.example:1",
        "NO_PROXY" => "upper.example",
        "no_proxy" => "lower.example"
      }

      assert {:ok, [https_proxy: {_, [~c"lower.example"]}]} = proxy(env)
    end

    test "NO_PROXY=* means no proxy at all" do
      assert {:ok, []} = proxy(%{"https_proxy" => "http://p.example:1", "NO_PROXY" => "*"})
    end

    test "credentials in the proxy URL are refused without echoing them" do
      assert {:error, text} = proxy(%{"https_proxy" => "http://user:secret@p.example:3128"})
      assert is_binary(text)
      refute text =~ "secret"
      refute text =~ "user"
    end

    test "an unusable proxy URL is an error" do
      assert {:error, _} = proxy(%{"https_proxy" => "http://:3128"})
      assert {:error, _} = proxy(%{"https_proxy" => "http://p.example:notaport"})
      assert {:error, _} = proxy(%{"https_proxy" => "socks5://p.example:1080"})
    end
  end

  describe "the CA store (:cacerts_fun)" do
    defp https_get(fun) do
      Download.get("https://localhost:1/a",
        allowed_hosts: ["localhost"],
        env: %{},
        timeout: 5_000,
        cacerts_fun: fun
      )
    end

    test "an :undef (public_key not on the code path) is a missing OTP application" do
      assert {:error, {:missing_app, :public_key}} = https_get(fn -> :erlang.error(:undef) end)
    end

    test "a failing OS CA store keeps the CA message" do
      fun = fn -> :erlang.error({:failed_load_cacerts, :enoent}) end
      assert {:error, {:tls, "no CA certificates in the OS store"}} = https_get(fun)
    end

    test "another error of the CA function is not reported as a CA problem" do
      assert_raise ArgumentError, fn -> https_get(fn -> raise ArgumentError, "x" end) end
    end
  end

  describe "error_text/1" do
    test "one short phrase per reason" do
      for reason <- [
            {:http_status, 404},
            {:redirect_refused, "evil.invalid"},
            {:too_large, 99},
            {:network, "connection refused"},
            {:tls, "unknown_ca"},
            {:missing_app, :public_key}
          ] do
        text = Download.error_text(reason)
        assert text != ""
        refute text =~ "{"
      end

      assert Download.error_text({:http_status, 404}) =~ "404"
      assert Download.error_text({:redirect_refused, "evil.invalid"}) =~ "evil.invalid"
      assert Download.error_text({:network, "connection refused"}) =~ "connection refused"

      missing = Download.error_text({:missing_app, :public_key})
      assert missing =~ "OTP application public_key"
      refute missing =~ "CA"
    end
  end
end

defmodule Buenzli.Binary.DownloadProxyStateTest do
  # The httpc profile is shared state: this module runs after the async ones.
  use ExUnit.Case, async: false

  alias Buenzli.Binary.Download
  alias Buenzli.ReleaseServer

  test "get/2 applies the proxy of its env and clears it again when the env has none" do
    pid = start_supervised!({ReleaseServer, {%{"/a" => {200, [], "ok"}}, []}})
    url = "http://127.0.0.1:#{ReleaseServer.port(pid)}/a"
    base = [allowed_hosts: ["127.0.0.1"]]

    assert {:ok, "ok"} =
             Download.get(url, base ++ [env: %{"https_proxy" => "http://p.example:3128"}])

    assert {:ok, [https_proxy: {{~c"p.example", 3128}, []}]} =
             :httpc.get_options([:https_proxy], :buenzli)

    assert {:ok, "ok"} = Download.get(url, base ++ [env: %{}])

    assert {:ok, [https_proxy: {:undefined, []}]} =
             :httpc.get_options([:https_proxy], :buenzli)
  end

  test "a bad proxy env is a network error before any request" do
    assert {:error, {:network, text}} =
             Download.get("http://127.0.0.1:1/a",
               allowed_hosts: ["127.0.0.1"],
               env: %{"https_proxy" => "http://" <> "u:p" <> "@h:1"}
             )

    assert text =~ "proxy"
  end

  test "concurrent calls without a proxy restart the profile once and all succeed" do
    pid = start_supervised!({ReleaseServer, {%{"/a" => {200, [], "ok"}}, []}})
    url = "http://127.0.0.1:#{ReleaseServer.port(pid)}/a"
    base = [allowed_hosts: ["127.0.0.1"]]

    assert {:ok, "ok"} =
             Download.get(url, base ++ [env: %{"https_proxy" => "http://p.example:3128"}])

    results =
      1..8
      |> Task.async_stream(fn _ -> Download.get(url, base ++ [env: %{}]) end, timeout: 30_000)
      |> Enum.map(fn {:ok, result} -> result end)

    assert results == List.duplicate({:ok, "ok"}, 8)
  end
end
