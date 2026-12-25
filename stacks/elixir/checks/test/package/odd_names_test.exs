defmodule Buenzli.Package.OddNamesTest do
  # No check of the package may raise on a module name that is no plain alias: one led by
  # `__MODULE__`, an Erlang atom, or one a macro fills in (`unquote(n)`). A check that raises
  # reports nothing for the file. Every check module of the package runs on every fixture.
  use ExUnit.Case, async: true

  # Behaviour that a check has only with a param set; the other checks run on their defaults.
  @params %{
    Buenzli.Credo.BangInEvent => [helper_modules: ["Sample.State"]],
    Buenzli.Credo.ForbiddenCall => [
      rules: [%{id: "R-1", calls: ["Repo.transaction", "MyApp.Repo.*"], paths: ["lib/"]}]
    ],
    Buenzli.Credo.NoReadInBroadcastHandler => [
      messages: [:changed],
      page_behaviours: ["Sample.Page"],
      derive_modules: ["Sample.State"],
      remote_depth: 1
    ],
    Buenzli.Credo.SizeGuard => [allowlist: []],
    Buenzli.Credo.UnsafeApi => [
      categories: [%{id: "UNSAFE-03", name: "sql", locals: ["run_sql"], uses: "Sample.Base"}]
    ]
  }

  # Something for every kind of check to read: callbacks, events, writes, types, a delegate,
  # a rescue and calls through odd names.
  @body ~S'''
    @behaviour __MODULE__.Page
    @spec get_row(__MODULE__.State.t()) :: {:ok, __MODULE__.State.t()} | {:error, term()}
    defdelegate get_row(id), to: __MODULE__.Store
    alias __MODULE__.{Deep, Deep.Er}
    alias __MODULE__.Store, as: S, warn: false

    def init(id), do: {:ok, __MODULE__.Store.get_row(id)}
    def update(assigns, socket), do: {:ok, assign(socket, :row, S.get_row(assigns.id))}
    def derive(socket), do: Er.list_rows(socket)
    def handle_info({:changed, id}, socket), do: {:noreply, assign(socket, :row, @store.Rows.get(id))}

    def handle_event("save", %{"id" => id}, socket) do
      {:ok, _} = __MODULE__.Store.update_row(id)
      with {:ok, row} <- unquote(store).create_row(id) do
        Enum.each([row], &__MODULE__.Store.delete_row/1)
        {:noreply, socket}
      else
        {:error, %__MODULE__.State{}} -> {:noreply, put_flash(socket, :error, inspect(id))}
        _ -> {:noreply, socket}
      end
    rescue
      e in __MODULE__.Error -> Logger.error("failed #{inspect(e)}")
    end

    def render(assigns), do: ~H"<div :for={r <- @rows} phx-click={@go}>{__MODULE__.Store.text(r)}</div>"
  '''

  @fixtures [
    {"defmodule __MODULE__.State in a module",
     "defmodule Sample do\n  defmodule __MODULE__.State do\n#{@body}\n  end\nend\n"},
    {"defmodule __MODULE__.State first in the file",
     "defmodule __MODULE__.State do\n#{@body}\nend\n"},
    {"use __MODULE__.Base", "defmodule Sample do\n  use __MODULE__.Base\n#{@body}\nend\n"},
    {"use __MODULE__.Base, :html",
     "defmodule Sample do\n  use __MODULE__.Base, :html\n#{@body}\nend\n"},
    {"defmodule :erl", "defmodule :erl do\n  use __MODULE__.Base\n#{@body}\nend\n"},
    {"defmodule :erl in a module",
     "defmodule Sample do\n  defmodule :erl do\n#{@body}\n  end\n#{@body}\nend\n"},
    {"defmodule unquote(n)",
     "defmodule unquote(n) do\n  use __MODULE__.Base, :html\n#{@body}\nend\n"},
    {"defmodule unquote(n) in a module",
     "defmodule Sample do\n  defmodule unquote(n) do\n    defmodule Inner do\n#{@body}\n    end\n  end\nend\n"}
  ]

  # The path decides which checks read the file.
  @files [
    "lib/my_app_web/live/sample_live.ex",
    "lib/my_app/sample.ex",
    "test/my_app/sample_test.exs"
  ]

  for {name, code} <- @fixtures do
    test "no check raises on `#{name}`" do
      code = unquote(code)
      assert {:ok, _ast} = Code.string_to_quoted(code)

      raised =
        for check <- check_modules(), file <- @files, error = raised(check, code, file) do
          "#{inspect(check)} on #{file}: #{error}"
        end

      assert raised == []
    end
  end

  defp raised(check, code, file) do
    # `run/2`, not Credo's runner: the runner turns an exception into "no issues".
    source_file = Credo.SourceFile.parse(code, file)
    check.run(source_file, [{:placeholders, :allow} | Map.get(@params, check, [])])
    nil
  rescue
    error -> error |> Exception.message() |> String.slice(0, 160)
  end

  defp check_modules do
    {:ok, modules} = :application.get_key(:buenzli_elixir, :modules)

    checks =
      for mod <- modules,
          match?(["Buenzli", "Credo", _], Module.split(mod)),
          Code.ensure_loaded?(mod) and function_exported?(mod, :run, 2),
          do: mod

    assert Map.keys(@params) -- checks == [], "@params names no check"
    checks
  end
end
