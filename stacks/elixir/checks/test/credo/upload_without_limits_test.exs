defmodule Buenzli.Credo.UploadWithoutLimitsTest do
  use Credo.Test.Case

  alias Buenzli.Credo.UploadWithoutLimits

  @full "accept: ~w(.png), max_entries: 1, max_file_size: 1_000"

  defp issues(call, before \\ "") do
    """
    defmodule MyAppWeb.PhotoLive do
      use MyAppWeb, :live_view

      def mount(_params, _session, socket) do
        #{before}
        #{call}
      end
    end
    """
    |> to_source_file()
    |> run_check(UploadWithoutLimits)
  end

  test "one issue names every missing option, citing WEB-14" do
    [issue] = issues("allow_upload(socket, :photo, accept: ~w(.png))")
    assert issue.line_no == 6
    assert issue.message =~ "WEB-14"
    assert issue.message =~ "max_entries:"
    assert issue.message =~ "max_file_size:"
    refute issue.message =~ "without accept:"
  end

  test "each option is asked for, in every form of the call" do
    for option <- ["accept", "max_entries", "max_file_size"] do
      rest = Enum.reject(String.split(@full, ", "), &String.starts_with?(&1, option <> ":"))

      for call <- [
            "allow_upload(socket, :photo, #{Enum.join(rest, ", ")})",
            "socket |> allow_upload(:photo, #{Enum.join(rest, ", ")})",
            "Phoenix.LiveView.allow_upload(socket, :photo, [#{Enum.join(rest, ", ")}])"
          ] do
        assert [issue] = issues(call)
        assert issue.message =~ "without #{option}:", call
      end
    end
  end

  test "all three given is clean, without options is not" do
    assert issues("allow_upload(socket, :photo, #{@full})") == []
    assert issues("socket |> allow_upload(:photo, #{@full}, auto_upload: true)") == []
    assert [_] = issues("allow_upload(socket, :photo, [])")
  end

  test "accept: :any needs its reason" do
    any = "allow_upload(socket, :f, accept: :any, max_entries: 1, max_file_size: 1_000)"
    assert [issue] = issues(any)
    assert issue.message =~ "upload-any-ok"
    assert issues(any, "# upload-any-ok: evidence files, stored and never served") == []
    assert [_] = issues(any, "# upload-any-ok:")
    assert [_] = issues(any, "# evidence files")

    # Beside the option itself, where the formatter keeps a comment.
    inside =
      "allow_upload(socket, :f,\n # upload-any-ok: evidence\n accept: :any, max_entries: 1, max_file_size: 1)"

    assert issues(inside) == []

    # The reason is for :any, it does not stand for a missing limit.
    call = "allow_upload(socket, :f, accept: :any, max_entries: 1)"
    assert [issue] = issues(call, "# upload-any-ok: evidence files")
    assert issue.message =~ "max_file_size:"
    refute issue.message =~ "upload-any-ok"
  end

  test "options that are not all literal are not judged" do
    for call <- [
          "allow_upload(socket, :photo, opts)",
          "allow_upload(socket, :photo, [{:accept, :any} | opts])",
          "allow_upload(socket, :photo, Keyword.merge([accept: :any], opts))",
          "allow_upload(socket, :photo, @upload)"
        ] do
      assert issues(call) == [], call
    end
  end

  test "another module's function and a definition are not the call" do
    assert issues("Other.allow_upload(socket, :photo, accept: :any)") == []

    source = """
    defmodule MyApp.Uploads do
      def allow_upload(socket, name, opts), do: {socket, name, opts}
      def a(socket), do: allow_upload(socket, :photo, accept: :any)
    end
    """

    assert source |> to_source_file() |> run_check(UploadWithoutLimits) == []
  end

  test "an own allow_upload of another arity hides no call, an alias neither" do
    source = """
    defmodule MyAppWeb.PhotoLive do
      alias Phoenix.LiveView
      def allow_upload(user), do: user.admin?
      def a(socket), do: allow_upload(socket, :photo, accept: ~w(.png))
      def b(socket), do: LiveView.allow_upload(socket, :photo, accept: ~w(.png))
    end
    """

    assert [%{line_no: 4}, %{line_no: 5}] =
             source |> to_source_file() |> run_check(UploadWithoutLimits)
  end

  test "a trailing marker exempts its own call only" do
    options = "accept: :any, max_entries: 1, max_file_size: 1"
    marked = "allow_upload(socket, :a, #{options}) # upload-any-ok: evidence\n"
    assert [_] = issues(marked <> "allow_upload(socket, :b, #{options})")
  end
end
