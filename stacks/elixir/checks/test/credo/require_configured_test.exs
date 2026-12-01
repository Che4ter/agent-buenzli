defmodule PhoenixGuardrails.Credo.RequireConfiguredTest do
  # A check whose app-specific param is still at its `MyApp` placeholder default would
  # match nothing in a real app. It reports one clear issue per file instead
  # (Common.when_configured/5): the run fails, and the message appears once per file rather
  # than as a crash trace (a raise inside a check prints "Error while running ..." per file).
  # The per-check `placeholders: :allow` param is the escape hatch for an app really named MyApp.
  use Credo.Test.Case, async: true

  alias PhoenixGuardrails.Credo.Common

  @prefix_checks [
    PhoenixGuardrails.Credo.BangInEvent,
    PhoenixGuardrails.Credo.HelperWriteRecheck,
    PhoenixGuardrails.Credo.NoContextCallInComponent,
    PhoenixGuardrails.Credo.NoContextReadInUpdate,
    PhoenixGuardrails.Credo.NoWorkInRender,
    PhoenixGuardrails.Credo.OneWritePerEvent,
    PhoenixGuardrails.Credo.SwallowedChangesetError
  ]

  # Checks whose `forbidden:` list is what the check is for.
  @forbidden_checks [
    PhoenixGuardrails.Credo.NoIoInInit,
    PhoenixGuardrails.Credo.NoReadInBroadcastHandler
  ]

  @code """
  defmodule Sample do
    def a, do: :ok
  end
  """

  describe "Common.unconfigured/3" do
    test "names check, param and config for a param at its placeholder default" do
      message =
        Common.unconfigured([], PhoenixGuardrails.Credo.OneWritePerEvent, [:context_prefix])

      assert message =~ "OneWritePerEvent"
      assert message =~ ":context_prefix"
      assert message =~ "\"MyApp.\""
      assert message =~ "config/.credo.exs"
    end

    test "an explicit placeholder value (the example config's own) counts too" do
      assert Common.unconfigured(
               [context_prefix: "MyApp."],
               PhoenixGuardrails.Credo.OneWritePerEvent,
               [:context_prefix]
             )
    end

    test "a configured value passes" do
      refute Common.unconfigured(
               [context_prefix: "Acme."],
               PhoenixGuardrails.Credo.OneWritePerEvent,
               [:context_prefix]
             )
    end

    test "placeholders: :allow (the per-check param) skips it" do
      refute Common.unconfigured(
               [placeholders: :allow],
               PhoenixGuardrails.Credo.OneWritePerEvent,
               [:context_prefix]
             )
    end

    test "no application env switch silences it" do
      Application.put_env(:phoenix_guardrails, :placeholders, :allow)

      try do
        assert Common.unconfigured([], PhoenixGuardrails.Credo.OneWritePerEvent, [
                 :context_prefix
               ])
      after
        Application.delete_env(:phoenix_guardrails, :placeholders)
      end
    end

    test "placeholder?/1 sees MyApp and my_app in strings, atoms and nested terms" do
      assert Common.placeholder?("MyApp.")
      assert Common.placeholder?("lib/my_app_web/")
      assert Common.placeholder?("MyAppWeb")
      assert Common.placeholder?({MyApp.Messages, :ignore})
      assert Common.placeholder?(["File.*", "MyApp.Repo.*"])
      refute Common.placeholder?("Acme.")
      refute Common.placeholder?(["File.*"])
    end

    test "placeholder?/1 is word-bounded: an app named MyAppointments or my_application is real" do
      refute Common.placeholder?("MyAppointments.")
      refute Common.placeholder?("lib/my_application/")
      refute Common.placeholder?("MyAppointmentsWeb")
      refute Common.placeholder?(["MyAppointments.Repo.*"])
    end
  end

  for check <- @prefix_checks do
    test "#{inspect(check)} reports one issue on the placeholder context_prefix" do
      check = unquote(check)

      @code
      |> to_source_file()
      |> run_check(check)
      |> assert_issue(fn issue ->
        assert issue.line_no == 1
        assert issue.message =~ "context_prefix"
      end)
    end

    test "#{inspect(check)} runs once context_prefix is configured" do
      check = unquote(check)
      @code |> to_source_file() |> run_check(check, context_prefix: "Acme.") |> refute_issues()
    end

    test "#{inspect(check)} declares its placeholders param (no unknown-param warning)" do
      assert Keyword.has_key?(unquote(check).param_defaults(), :placeholders)
    end
  end

  # NoReadInBroadcastHandler also needs its (required, placeholder-free) `messages:`.
  defp base(PhoenixGuardrails.Credo.NoReadInBroadcastHandler), do: [messages: [:entry_events]]
  defp base(_check), do: []

  for check <- @forbidden_checks do
    test "#{inspect(check)} reports one issue while forbidden: still holds a MyApp entry" do
      check = unquote(check)

      assert_issue(
        @code |> to_source_file() |> run_check(check, base(check)),
        fn issue -> assert issue.message =~ ":forbidden" end
      )

      assert_issue(
        @code
        |> to_source_file()
        |> run_check(check, base(check) ++ [forbidden: ["File.*", "MyApp.Repo.*"]])
      )
    end

    test "#{inspect(check)} runs once forbidden: names the app's own reads" do
      check = unquote(check)

      @code
      |> to_source_file()
      |> run_check(check, base(check) ++ [forbidden: ["Acme.Repo.*", "File.*"]])
      |> refute_issues()
    end

    test "#{inspect(check)} with the placeholder and placeholders: :allow keeps the generic defaults" do
      check = unquote(check)

      @code
      |> to_source_file()
      |> run_check(check, base(check) ++ [placeholders: :allow])
      |> refute_issues()
    end
  end

  test "SizeGuard reports each placeholder of web_path, context_path and web_module" do
    configured = [web_path: "lib/acme_web/", context_path: "lib/acme/", web_module: "AcmeWeb"]

    for param <- Keyword.keys(configured) do
      params = [allowlist: []] ++ Keyword.delete(configured, param)

      @code
      |> to_source_file("lib/sample.ex")
      |> run_check(PhoenixGuardrails.Credo.SizeGuard, params)
      |> assert_issue(fn issue -> assert issue.message =~ inspect(param) end)
    end
  end

  test "SizeGuard runs once its app-specific params are configured" do
    @code
    |> to_source_file("lib/sample.ex")
    |> run_check(PhoenixGuardrails.Credo.SizeGuard,
      allowlist: [],
      web_path: "lib/acme_web/",
      context_path: "lib/acme/",
      web_module: "AcmeWeb"
    )
    |> refute_issues()
  end
end
