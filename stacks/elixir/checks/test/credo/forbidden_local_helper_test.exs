defmodule PhoenixGuardrails.Credo.ForbiddenLocalHelperTest do
  use Credo.Test.Case

  alias PhoenixGuardrails.Credo.ForbiddenLocalHelper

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
end
