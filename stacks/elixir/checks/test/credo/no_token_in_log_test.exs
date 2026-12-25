defmodule Buenzli.Credo.NoTokenInLogTest do
  use Credo.Test.Case

  alias Buenzli.Credo.NoTokenInLog

  defp check(code), do: code |> to_source_file() |> run_check(NoTokenInLog)

  test "flags a token variable, a secret field and an attachment token field" do
    ~S'''
    defmodule Sample do
      require Logger
      def a(token), do: Logger.info("lookup #{token}")
      def b(link), do: Logger.warning("bad link #{inspect(link.secret)}")
      def c(a), do: Logger.warning("attachment #{a.token} missing")
    end
    '''
    |> check()
    |> assert_issues(fn issues -> assert length(issues) == 3 end)
  end

  # every Logger function the check reads, listed again so that a dropped one fails
  for call <- [
        "debug(token)",
        "info(token)",
        "notice(token)",
        "warning(token)",
        "warn(token)",
        "error(token)",
        "critical(token)",
        "alert(token)",
        "emergency(token)",
        "log(:info, token)",
        "metadata(token: token)"
      ] do
    test "flags Logger.#{call}" do
      "defmodule Sample do\n  require Logger\n  def a(token), do: Logger.#{unquote(call)}\nend\n"
      |> check()
      |> assert_issue()
    end
  end

  test "share codes are not secrets by default, unless configured" do
    code = ~S'''
    defmodule Sample do
      require Logger
      def a(state), do: Logger.error("NoteServer #{state.note.share_code}: boot failed")
      def b(share_code), do: Logger.warning("resume #{share_code}", share_code: share_code)
    end
    '''

    code |> check() |> refute_issues()

    code
    |> to_source_file()
    |> run_check(NoTokenInLog, patterns: ["token", "^share_code$"])
    |> assert_issues(fn issues -> assert length(issues) == 2 end)
  end

  test "accepts ids of tokens and keys, idempotency keys and unrelated names" do
    ~S'''
    defmodule Sample do
      require Logger
      def a(token_id, api_key_id, idempotency_key, note_id) do
        Logger.info("token #{token_id} key #{api_key_id} #{idempotency_key} #{note_id}")
      end
    end
    '''
    |> check()
    |> refute_issues()
  end

  test "honours token-log-ok" do
    ~S'''
    defmodule Sample do
      require Logger
      # token-log-ok: `token_kind` is an enum name, not a token
      def a(token_kind), do: Logger.info("kind #{token_kind}")
    end
    '''
    |> check()
    |> refute_issues()
  end

  test "a piped value logged is read like an argument" do
    """
    defmodule Sample do
      require Logger
      def a(token), do: token |> Logger.info()
    end
    """
    |> check()
    |> assert_issue()
  end

  # one log call per row, so a lost hit and an extra one both show
  defp logged(body) do
    "defmodule Sample do\n  require Logger\n  def a(api_key, user, conn, secret), do: #{body}\nend\n"
    |> check()
    |> Enum.map(& &1.trigger)
    |> Enum.sort()
  end

  test "the last field decides: an id or an except: name of a secret value is no secret" do
    assert logged("Logger.info(api_key.id)") == []
    assert logged("Logger.info(\"\#{conn.assigns.api_key.id} \#{secret.token_id}\")") == []
    assert logged("Logger.info(secret.api_key_id)") == []
  end

  test "a secret last field, the whole variable and an unknown field of it stay hits" do
    assert logged("Logger.info(user.api_key)") == ["api_key"]
    assert logged("Logger.info(inspect(api_key))") == ["api_key"]
    assert logged("Logger.info(api_key.value)") == ["api_key"]
    assert logged("Logger.info(api_key.user.password)") == ["password"]
    assert logged("Logger.info(inspect(%{id: api_key.id, raw: api_key}))") == ["api_key"]
    assert logged("Logger.info(secret.token)") == ["token"]
  end

  test "a module attribute holding a literal string is a name, not a secret" do
    ~S'''
    defmodule Sample do
      require Logger
      @bucket_key "org_names.csv"
      def a, do: Logger.info("Published #{@bucket_key}")
    end
    '''
    |> check()
    |> refute_issues()
  end

  test "an attribute that holds anything else, or is not defined here, stays a hit" do
    ~S'''
    defmodule Sample do
      require Logger
      @api_token System.fetch_env!("API_TOKEN")
      @signing_secret "placeholder"
      @signing_secret Application.compile_env(:app, :secret)
      @webhook_secret System.fetch_env!("WEBHOOK_SECRET")
      @webhook_secret "placeholder"
      def a, do: Logger.info(@api_token)
      def b, do: Logger.info(@signing_secret)
      def c, do: Logger.info(@injected_token)
      def d, do: Logger.info(@webhook_secret)
    end
    '''
    |> check()
    |> assert_issues(fn issues -> assert length(issues) == 4 end)
  end
end
