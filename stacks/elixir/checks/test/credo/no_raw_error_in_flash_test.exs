defmodule Buenzli.Credo.NoRawErrorInFlashTest do
  use Credo.Test.Case

  alias Buenzli.Credo.NoRawErrorInFlash

  defp check(code, params \\ []),
    do: code |> to_source_file() |> run_check(NoRawErrorInFlash, params)

  test "inspect in put_flash is reported" do
    """
    defmodule MyAppWeb.SampleLive do
      def handle_event("save", _, socket) do
        {:noreply, put_flash(socket, :error, "failed: \#{inspect(reason)}")}
      end
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.trigger == "inspect" end)
  end

  test "the remote and piped forms of put_flash are reported" do
    """
    defmodule MyAppWeb.SampleController do
      def a(conn, x), do: Phoenix.Controller.put_flash(conn, :error, inspect(x))
      def b(socket, x), do: socket |> Phoenix.LiveView.put_flash(:error, inspect(x))
      def c(socket, x), do: LiveView.put_flash(socket, :error, Exception.message(x))
    end
    """
    |> check()
    |> assert_issues(fn issues -> assert length(issues) == 3 end)
  end

  test "Exception.message in a gettext binding is reported" do
    """
    defmodule MyAppWeb.SampleLive do
      use Gettext, backend: MyAppWeb.Gettext
      def text(e), do: gettext("Save failed: %{why}", why: Exception.message(e))
      def other(e), do: dgettext("errors", "Failed: %{why}", why: inspect(e))
    end
    """
    |> check()
    |> assert_issues(fn issues ->
      assert Enum.map(issues, & &1.trigger) == ["Exception.message", "inspect"]
    end)
  end

  test "ngettext, dngettext, pgettext and a Gettext backend call are reported" do
    """
    defmodule MyAppWeb.SampleLive do
      def a(e, n), do: ngettext("one %{w}", "many %{w}", n, w: inspect(e))
      def b(e, n), do: dngettext("errors", "one %{w}", "many %{w}", n, w: Exception.message(e))
      def c(e), do: pgettext("ctx", "m %{w}", w: inspect(e))
      def d(e), do: MyAppWeb.Gettext.gettext(MyAppWeb.Gettext, "m %{w}", w: inspect(e))
      def f(e), do: Gettext.dgettext(MyAppWeb.Gettext, "errors", "m %{w}", w: inspect(e))
      def g(n), do: ngettext("one %{w}", "many %{w}", n, w: n)
    end
    """
    |> check()
    |> assert_issues(fn issues -> assert Enum.map(issues, & &1.line_no) == [2, 3, 4, 5, 6] end)
  end

  test "a plain gettext string is not reported" do
    """
    defmodule MyAppWeb.SampleLive do
      def a(socket), do: put_flash(socket, :error, gettext("Could not save"))
      def b(name), do: gettext("Hello %{name}", name: name)
      def c, do: inspect(self())
      def d(e), do: Exception.message(e)
    end
    """
    |> check()
    |> refute_issues()
  end

  test "a gettext inside put_flash is one issue, not two" do
    """
    defmodule MyAppWeb.SampleLive do
      def a(socket, e), do: put_flash(socket, :error, gettext("Failed: %{w}", w: inspect(e)))
    end
    """
    |> check()
    |> assert_issue()
  end

  test "atom-guarded reason passes" do
    """
    defmodule MyAppWeb.SampleLive do
      def a(socket, reason) when is_atom(reason),
        do: put_flash(socket, :error, "failed: \#{inspect(reason)}")

      def b(e) when is_atom(e), do: gettext("Failed: %{why}", why: Exception.message(e))

      def c(socket, reason) do
        case reason do
          :timeout -> put_flash(socket, :error, inspect(reason))
          _ -> socket
        end
      end

      def d(socket, reason), do: put_flash(socket, :error, inspect(reason))
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 14 end)
  end

  test "marker silences" do
    """
    defmodule MyAppWeb.SampleLive do
      def a(socket, x) do
        # raw-error-ok: developer-only page, shows the term on purpose
        put_flash(socket, :error, inspect(x))
      end

      def b(x), do: gettext("Dev: %{x}", x: inspect(x)) # raw-error-ok: developer-only page

      def c(socket, x), do: put_flash(socket, :error, inspect(x)) # raw-error-ok:
    end
    """
    |> check()
    |> assert_issue(fn issue -> assert issue.line_no == 9 end)
  end

  test "a marker above a multi-line call silences an inspect on a later line" do
    """
    defmodule MyAppWeb.SampleLive do
      def a(socket, x) do
        # raw-error-ok: developer-only page
        put_flash(
          socket,
          :error,
          inspect(x)
        )
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "flash_calls and gettext_calls params choose the calls" do
    code = """
    defmodule MyAppWeb.SampleLive do
      def a(socket, x), do: MyAppWeb.Flash.error(socket, inspect(x))
      def b(x), do: put_flash(x, :error, inspect(x))
      def c(x), do: gettext("a %{x}", x: inspect(x))
    end
    """

    code
    |> check(flash_calls: [{MyAppWeb.Flash, :error}], gettext_calls: [])
    |> assert_issue(fn issue -> assert issue.line_no == 2 end)

    code
    |> check(flash_calls: [], gettext_calls: [:gettext])
    |> assert_issue(fn issue -> assert issue.line_no == 4 end)
  end

  test "a File call's error reason passes; a listed module's too" do
    """
    defmodule MyAppWeb.SampleLive do
      def a(socket, path) do
        case File.read(path) do
          {:error, reason} -> put_flash(socket, :error, inspect(reason))
          _ -> socket
        end
      end

      def b(socket, doc, op) do
        case Doc.Editor.apply(doc, op) do
          {:error, reason} -> put_flash(socket, :error, inspect(reason))
          _ -> socket
        end
      end
    end
    """
    |> check(safe_reason_calls: ["File", "Doc.Editor"])
    |> refute_issues()
  end

  test "a Repo call's reason in a flash is still reported" do
    """
    defmodule MyAppWeb.SampleLive do
      def a(socket, cs) do
        case Repo.insert(cs) do
          {:error, reason} -> put_flash(socket, :error, inspect(reason))
          _ -> socket
        end
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "a rebinding by `=` in the clause body is reported in a flash too" do
    """
    defmodule MyAppWeb.SampleLive do
      def a(socket, p, cs) do
        case File.read(p) do
          {:error, reason} ->
            {:error, reason} = Repo.insert(cs)
            put_flash(socket, :error, inspect(reason))
        end
      end
    end
    """
    |> check()
    |> assert_issue()
  end

  test "a module atom entry works in the flash check" do
    """
    defmodule MyAppWeb.SampleLive do
      def b(socket, doc, op) do
        case Doc.Editor.apply(doc, op) do
          {:error, reason} -> put_flash(socket, :error, inspect(reason))
          _ -> socket
        end
      end
    end
    """
    |> check(safe_reason_calls: [Doc.Editor])
    |> refute_issues()
  end

  describe "describe:" do
    @code """
    defmodule MyAppWeb.SampleLive do
      def a(socket, x), do: put_flash(socket, :error, inspect(x))
      def b(e), do: gettext("Failed: %{why}", why: Exception.message(e))
    end
    """

    test "the default message is neutral, with no MyApp placeholder" do
      [flash, gettext] = check(@code)
      assert flash.message =~ "in a flash message: use the project's error-kind helper or show"

      assert gettext.message =~
               "in a gettext binding: use the project's error-kind helper or show"

      refute flash.message =~ "MyApp"
    end

    test "the describe param is the message's helper; the hit set is unchanged" do
      issues = check(@code, describe: "MyApp.ErrorText.describe_error/1")
      assert Enum.map(issues, & &1.trigger) == ["inspect", "Exception.message"]
      assert Enum.all?(issues, &(&1.message =~ "use MyApp.ErrorText.describe_error/1 or show"))
    end
  end

  test "a piped Exception.message of an atom-bound variable is accepted" do
    """
    defmodule MyAppWeb.SampleLive do
      def handle_event("save", _, socket) do
        case save() do
          {:error, reason} when is_atom(reason) ->
            {:noreply, put_flash(socket, :error, reason |> Exception.message())}
        end
      end
    end
    """
    |> check()
    |> refute_issues()
  end

  test "an Erlang module in flash_calls is matched and never crashes the check" do
    code = fn call ->
      "defmodule S do\n  def f(s, reason), do: #{call}(s, inspect(reason))\nend\n"
    end

    params = [flash_calls: [{:my_flash, :put}]]
    assert [_] = check(code.(":my_flash.put"), params)
    assert [] = check(code.("Other.put"), params)
  end
end
