defmodule PhoenixGuardrails.Credo.NoTokenInLogTest do
  use Credo.Test.Case

  alias PhoenixGuardrails.Credo.NoTokenInLog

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
end
