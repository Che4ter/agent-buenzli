defmodule Buenzli.Credo.ForbiddenLocalHelperTest do
  use Credo.Test.Case

  alias Buenzli.Credo.ForbiddenLocalHelper

  defp check(code), do: code |> to_source_file() |> run_check(ForbiddenLocalHelper)

  test "flags a local copy once per function, whatever the clause count" do
    """
    defmodule MyAppWeb.SomeLive do
      defp blank_to_nil(""), do: nil
      defp blank_to_nil(value), do: value
      defp time_text(t), do: Calendar.strftime(t, "%H:%M")
    end
    """
    |> check()
    |> assert_issues(fn issues -> assert length(issues) == 2 end)
  end

  test "accepts the owning module, nested modules named by their full name" do
    """
    defmodule MyApp do
      defmodule EctoHelpers do
        def blank_to_nil(value), do: value
      end
    end

    defmodule MyAppWeb.PubSubTopic do
      def schedule_reload(socket), do: socket
    end
    """
    |> check()
    |> refute_issues()
  end

  test "honours local-helper-ok" do
    """
    defmodule Sample do
      # local-helper-ok: trims a search box, never stored
      defp blank_to_nil(value), do: value
    end
    """
    |> check()
    |> refute_issues()
  end

  test "a function that only shares the name is not a copy" do
    """
    defmodule Sample do
      defp time_text(:waiting, session), do: gettext("starts %{t}", t: TimeFormat.clock(session.at))
      defp time_text(_screen, _session), do: ""
    end
    """
    |> check()
    |> refute_issues()
  end

  test "a copy in an except_paths prefix is not flagged" do
    """
    defmodule MyApp.Core.Live.Reference do
      defp time_text(%Time{} = t), do: Calendar.strftime(t, "%H:%M")
    end
    """
    |> to_source_file("lib/my_app/core/live/sample_reference.ex")
    |> run_check(ForbiddenLocalHelper)
    |> refute_issues()
  end

  describe "shapes (opt-in)" do
    @web "lib/my_app_web/live/sample_live.ex"

    defp shaped(code, shapes, file \\ @web) do
      code
      |> to_source_file(file)
      |> run_check(ForbiddenLocalHelper, names: [], shapes: shapes, placeholders: :allow)
    end

    @blank_to_nil """
    defmodule MyAppWeb.SampleLive do
      defp norm(value) do
        if String.trim(value) == "", do: nil, else: value
      end
    end
    """

    @trim_params """
    defmodule MyAppWeb.SampleLive do
      def handle_event("save", %{"title" => title}, socket) do
        {:noreply, assign(socket, :title, String.trim(title))}
      end
    end
    """

    test "default params: blank_to_nil is not reported" do
      @blank_to_nil
      |> to_source_file(@web)
      |> run_check(ForbiddenLocalHelper, names: [])
      |> refute_issues()
    end

    test "default params: trim_params is not reported" do
      @trim_params
      |> to_source_file(@web)
      |> run_check(ForbiddenLocalHelper, names: [])
      |> refute_issues()
    end

    test "default params: a strange AST in a web file does not crash" do
      """
      defmodule MyAppWeb.SampleLive do
        def unquote(:x)(a), do: a
        defmacro m(a), do: quote(do: unquote(a))
      end
      """
      |> to_source_file(@web)
      |> run_check(ForbiddenLocalHelper, names: [])
      |> refute_issues()
    end

    test "blank_to_nil helper is reported" do
      @blank_to_nil
      |> shaped([:blank_to_nil])
      |> assert_issue(fn issue -> assert issue.line_no == 2 end)
    end

    test "a parse whose other clause returns no text is not a blank_to_nil copy" do
      """
      defmodule MyAppWeb.SampleLive do
        def seen_id("", _fallback), do: nil

        def seen_id(value, fallback) do
          case Integer.parse(value) do
            {id, ""} -> id
            _ -> fallback
          end
        end
      end
      """
      |> shaped([:blank_to_nil])
      |> refute_issues()
    end

    test "a blank clause whose sibling returns the trimmed text is reported" do
      """
      defmodule MyAppWeb.SampleLive do
        defp norm(""), do: nil
        defp norm(value) when is_binary(value), do: String.trim(value)
      end
      """
      |> shaped([:blank_to_nil])
      |> assert_issue()
    end

    test "a blank_to_nil clause pair is reported once" do
      """
      defmodule MyAppWeb.SampleLive do
        defp norm(""), do: nil
        defp norm(value), do: value
      end
      """
      |> shaped([:blank_to_nil])
      |> assert_issue()
    end

    test "case on the trimmed value is reported" do
      """
      defmodule MyAppWeb.SampleLive do
        defp norm(value) do
          case String.trim(value) do
            "" -> nil
            other -> other
          end
        end
      end
      """
      |> shaped([:blank_to_nil])
      |> assert_issue()
    end

    test "a function that maps \"\" to a default other than nil is not reported" do
      """
      defmodule MyAppWeb.SampleLive do
        defp norm(""), do: "n/a"
        defp norm(value), do: value

        defp other(value) do
          if String.trim(value) == "", do: "n/a", else: value
        end
      end
      """
      |> shaped([:blank_to_nil])
      |> refute_issues()
    end

    test "shapes with web_path at the placeholder give one placeholder issue" do
      for shapes <- [[:blank_to_nil], [:trim_params, :blank_to_nil]] do
        assert [issue] =
                 @blank_to_nil
                 |> to_source_file(@web)
                 |> run_check(ForbiddenLocalHelper, names: [], shapes: shapes)

        assert issue.line_no == 1
        assert issue.message =~ ":web_path"
        assert issue.message =~ "placeholder"
      end
    end

    test "the names: hits stay when shapes: is on and web_path is at the placeholder" do
      issues =
        """
        defmodule MyAppWeb.SomeLive do
          defp blank_to_nil(value), do: value
        end
        """
        |> to_source_file(@web)
        |> run_check(ForbiddenLocalHelper, shapes: [:blank_to_nil])

      assert Enum.any?(issues, &(&1.line_no == 1 and &1.message =~ "placeholder"))

      assert Enum.any?(
               issues,
               &(&1.message =~ "blank_to_nil" and not (&1.message =~ "placeholder"))
             )
    end

    test "a configured web_path reports the shape itself; no shapes give no placeholder issue" do
      assert [%{message: message}] =
               @blank_to_nil
               |> to_source_file("apps/shop/lib/shop_web/live/x.ex")
               |> run_check(ForbiddenLocalHelper,
                 names: [],
                 shapes: [:blank_to_nil],
                 web_path: "apps/shop/lib/shop_web/"
               )

      refute message =~ "placeholder"

      @blank_to_nil
      |> to_source_file(@web)
      |> run_check(ForbiddenLocalHelper, names: [])
      |> refute_issues()
    end

    test "web_path moves the web layer (umbrella path)" do
      umbrella = "apps/my_app/lib/my_app_web/live/x.ex"

      @blank_to_nil
      |> to_source_file(umbrella)
      |> run_check(ForbiddenLocalHelper, names: [], shapes: [:blank_to_nil], placeholders: :allow)
      |> refute_issues()

      @blank_to_nil
      |> to_source_file(umbrella)
      |> run_check(ForbiddenLocalHelper,
        names: [],
        shapes: [:blank_to_nil],
        placeholders: :allow,
        web_path: "apps/my_app/lib/my_app_web/"
      )
      |> assert_issue()
    end

    test "both shapes on: one issue per def, trim_params wins" do
      """
      defmodule MyAppWeb.SampleLive do
        def handle_event("save", %{"title" => title}, socket) do
          if String.trim(title) == "", do: nil, else: title
          {:noreply, assign(socket, :title, String.trim(title))}
        end
      end
      """
      |> shaped([:blank_to_nil, :trim_params])
      |> assert_issue(fn issue -> assert issue.message =~ "trims a param" end)
    end

    test "blank_to_nil is only read in the web layer" do
      @blank_to_nil
      |> shaped([:blank_to_nil], "lib/my_app/core/sample.ex")
      |> refute_issues()
    end

    test "the blank_to_nil shape does not report the trim_params shape" do
      @trim_params
      |> shaped([:blank_to_nil])
      |> refute_issues()
    end

    test "trim of params in handle_event is reported" do
      @trim_params
      |> shaped([:trim_params])
      |> assert_issue(fn issue -> assert issue.line_no == 2 end)
    end

    test "trim of the params map itself and a piped trim are reported" do
      """
      defmodule MyAppWeb.SampleLive do
        def handle_event("a", params, socket) do
          {:noreply, assign(socket, :a, params["a"] |> String.trim())}
        end

        def handle_event("b", %{"b" => b}, socket) do
          {:noreply, assign(socket, :b, b |> to_string() |> String.trim())}
        end
      end
      """
      |> shaped([:trim_params])
      |> assert_issues(fn issues -> assert length(issues) == 2 end)
    end

    test "trim of a local literal is not reported" do
      """
      defmodule MyAppWeb.SampleLive do
        def handle_event("save", %{"title" => _title}, socket) do
          {:noreply, assign(socket, :label, String.trim("  fixed  "))}
        end
      end
      """
      |> shaped([:trim_params])
      |> refute_issues()
    end

    test "a trim that is only compared or parsed is not reported" do
      """
      defmodule MyAppWeb.SampleLive do
        def handle_event("save", %{"n" => n, "t" => t}, socket) do
          if String.trim(t) == "", do: :ok
          {num, _} = Integer.parse(String.trim(n))
          {:noreply, assign(socket, :n, num)}
        end
      end
      """
      |> shaped([:trim_params])
      |> refute_issues()
    end

    test "trim in a function other than handle_event is not reported" do
      """
      defmodule MyAppWeb.SampleLive do
        defp clean(text), do: String.trim(text)
      end
      """
      |> shaped([:trim_params])
      |> refute_issues()
    end

    test "local-helper-ok silences blank_to_nil" do
      """
      defmodule MyAppWeb.SampleLive do
        # local-helper-ok: search box, never stored
        defp norm(value) do
          if String.trim(value) == "", do: nil, else: value
        end
      end
      """
      |> shaped([:blank_to_nil])
      |> refute_issues()
    end

    test "local-helper-ok silences trim_params" do
      """
      defmodule MyAppWeb.SampleLive do
        # local-helper-ok: search box, never stored
        def handle_event("save", %{"title" => title}, socket) do
          {:noreply, assign(socket, :title, String.trim(title))}
        end
      end
      """
      |> shaped([:trim_params])
      |> refute_issues()
    end
  end
end
