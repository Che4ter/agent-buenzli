defmodule Mix.Tasks.Guardrails.GenTest do
  @moduledoc """
  The generators and the guardrail checks must agree: generated code passes every
  guardrail check in scope (`config.credo.exs.example`) with zero issues.
  """
  use Credo.Test.Case, async: false

  alias Mix.Tasks.Guardrails.Gen.ContextWrite
  alias Mix.Tasks.Guardrails.Gen.Form
  alias Mix.Tasks.Guardrails.Gen.LiveList

  alias PhoenixGuardrails.CredoConfig

  # The guardrail checks with the example scopes and params.
  @checks CredoConfig.checks("config.credo.exs.example")

  setup do
    dir = Path.join(System.tmp_dir!(), "guardrails_gen_#{System.unique_integer([:positive])}")
    on_exit(fn -> File.rm_rf!(dir) end)
    Mix.shell(Mix.Shell.Process)
    on_exit(fn -> Mix.shell(Mix.Shell.IO) end)
    %{dir: dir}
  end

  defp assert_clean(dir) do
    files = Path.wildcard(Path.join(dir, "**/*.{ex,exs}"))
    assert length(files) == 2
    assert length(@checks) >= 20

    for file <- files,
        {check, params} <- @checks,
        CredoConfig.in_scope?(Path.relative_to(file, dir), params[:files]) do
      source = File.read!(file)
      assert {:ok, _} = Code.string_to_quoted(source), "#{file} does not parse"

      source
      |> to_source_file(file)
      # the example config's `MyApp` values are the generators' own names here
      |> run_check(check, params |> Keyword.delete(:files) |> Keyword.put(:placeholders, :allow))
      |> refute_issues()
    end
  end

  test "guardrails.gen.live_list output passes the guardrail checks", %{dir: dir} do
    LiveList.run(~w(MyAppWeb.NoteLive.Index MyApp.Notes notes --path #{dir}))

    assert File.read!(Path.join(dir, "lib/my_app_web/note_live/index.ex")) =~
             "stream(:notes, rows, reset: true)"

    assert_clean(dir)
  end

  test "guardrails.gen.live_list calls the shared helper and writes no private copy", %{dir: dir} do
    LiveList.run(~w(MyAppWeb.NoteLive.Index MyApp.Notes notes --path #{dir}))
    source = File.read!(Path.join(dir, "lib/my_app_web/note_live/index.ex"))

    assert source =~
             "def handle_info(message, socket), do: MyApp.Messages.ignore(message, socket)"

    refute source =~ "defp ignore"
    refute source =~ "Logger"
  end

  test "guardrails.gen.live_list --helper names the shared helper", %{dir: dir} do
    LiveList.run(
      ~w(MyAppWeb.NoteLive.Index MyApp.Notes notes --path #{dir} --helper MyApp.Strays.drop)
    )

    source = File.read!(Path.join(dir, "lib/my_app_web/note_live/index.ex"))
    assert source =~ "do: MyApp.Strays.drop(message, socket)"

    check = PhoenixGuardrails.Credo.HandleInfoCatchAllViaHelper
    assert [_] = source |> to_source_file() |> run_check(check)

    source
    |> to_source_file()
    |> run_check(check, helper: {MyApp.Strays, :drop})
    |> refute_issues()
  end

  test "guardrails.gen.form output passes the guardrail checks", %{dir: dir} do
    Form.run(~w(MyAppWeb.NoteLive.Edit MyApp.Notes note --path #{dir}))

    assert File.read!(Path.join(dir, "lib/my_app_web/note_live/edit.ex")) =~
             "{:error, %Changeset{} = changeset}"

    assert_clean(dir)
  end

  test "guardrails.gen.context_write output passes the guardrail checks", %{dir: dir} do
    ContextWrite.run(~w(MyApp.Notes.Archive archive_note --path #{dir}))
    assert File.read!(Path.join(dir, "lib/my_app/notes/archive.ex")) =~ "Repo.transact(fn ->"
    assert_clean(dir)
  end

  describe "arguments" do
    @bad_runs [
      {LiveList, []},
      {LiveList, ~w(MyAppWeb.NoteLive.Index MyApp.Notes)},
      {LiveList, ~w(MyAppWeb.NoteLive.Index MyApp.Notes notes extra)},
      {LiveList, ~w(MyAppWeb.NoteLive.Index MyApp.Notes notes --bogus 1)},
      {Form, ~w(MyAppWeb.NoteLive.Edit MyApp.Notes)},
      {ContextWrite, ~w(MyApp.Notes.Archive)},
      {ContextWrite, ~w(../Evil archive_note)},
      {ContextWrite, ~w(myapp.Notes archive_note)},
      {ContextWrite, ~w(MyApp..Notes archive_note)},
      {ContextWrite, ~w(MyApp.Notes.Archive Archive_Note)},
      {Form, ~w(MyAppWeb.NoteLive.Edit MyApp.Notes ../x)},
      {Form, ~w(MyAppWeb.NoteLive.Edit My/App note)},
      {LiveList, ~w(MyAppWeb.NoteLive.Index MyApp.Notes notes --helper not-a-module)}
    ]

    for {{mod, args}, n} <- Enum.with_index(@bad_runs) do
      test "bad arguments #{n} print usage, exit 2 and write nothing", %{dir: dir} do
        error =
          assert_raise Mix.Error, fn -> unquote(mod).run(unquote(args) ++ ["--path", dir]) end

        assert error.mix == 2
        assert error.message =~ "usage: mix guardrails.gen."
        refute File.exists?(dir)
      end
    end

    test "the prefix comes from the module arguments", %{dir: dir} do
      ContextWrite.run(~w(Acme.Notes.Archive archive_note --path #{dir}))
      Form.run(~w(AcmeWeb.NoteLive.Edit Acme.Notes note --path #{dir}))
      LiveList.run(~w(AcmeWeb.NoteLive.Index Acme.Notes notes --path #{dir}))

      sources =
        for file <- Path.wildcard(Path.join(dir, "**/*.ex*")), do: {file, File.read!(file)}

      assert length(sources) == 6
      for {file, source} <- sources, do: refute(source =~ "MyApp", "#{file} keeps MyApp")

      all = Enum.map_join(sources, "\n", &elem(&1, 1))
      assert all =~ "alias Acme.Repo"
      assert all =~ "use Acme.DataCase"
      assert all =~ "use AcmeWeb, :live_view"
      assert all =~ "use AcmeWeb.ConnCase"
      assert all =~ "alias AcmeWeb.LiveAssert"
      assert all =~ "do: Acme.Messages.ignore(message, socket)"
    end
  end
end
