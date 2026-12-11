defmodule Buenzli.Credo.CommonSpecsTest do
  use ExUnit.Case, async: true

  alias Buenzli.Credo.Common.Specs

  defp collect(code), do: code |> Code.string_to_quoted!() |> Specs.collect()

  test "collect/1 keys specs and types by {module, name, arity}, nested modules resolved" do
    specs =
      collect("""
      defmodule MyApp.Projects do
        @type reason :: :not_found
        @spec delete(map()) :: :ok | {:error, reason()}
        def delete(_), do: :ok

        defmodule Inner do
          @spec run() :: :ok
          def run, do: :ok
        end
      end
      """)

    assert %{spec: [_], type: []} = specs[{"MyApp.Projects", :delete, 1}]
    assert %{spec: [], type: [_]} = specs[{"MyApp.Projects", :reason, 0}]
    assert %{spec: [_]} = specs[{"MyApp.Projects.Inner", :run, 0}]
  end

  test "may_return_changeset?/4: true without a spec, false for atom codes only" do
    specs =
      collect("""
      defmodule M do
        @spec a() :: :ok | {:error, :x}
        def a, do: :ok
        @spec b() :: {:error, Ecto.Changeset.t()}
        def b, do: :ok
      end
      """)

    refute Specs.may_return_changeset?(specs, "M", :a, 0)
    assert Specs.may_return_changeset?(specs, "M", :b, 0)
    assert Specs.may_return_changeset?(specs, "M", :none, 0)
  end

  test "merge/2 resolves a remote type defined in another file" do
    result =
      collect("""
      defmodule MyApp.Result do
        @type t :: :ok | {:error, :x}
        @type cs :: {:error, Ecto.Changeset.t()}
      end
      """)

    ctx =
      collect("""
      defmodule MyApp.Ctx do
        alias MyApp.Result
        @spec a() :: Result.t()
        def a, do: :ok
        @spec b() :: Result.cs()
        def b, do: :ok
        @spec c() :: Result.missing()
        def c, do: :ok
      end
      """)

    assert Specs.may_return_changeset?(ctx, "MyApp.Ctx", :a, 0)

    merged = Specs.merge(result, ctx)

    assert Specs.changeset_returns(merged) == %{
             {"MyApp.Ctx", :a, 0} => false,
             {"MyApp.Ctx", :b, 0} => true,
             {"MyApp.Ctx", :c, 0} => true
           }
  end

  test "a struct type is read by its module, not by its field types" do
    specs =
      collect("""
      defmodule MyApp.User do
        @type t :: %__MODULE__{settings: map(), meta: term()}
        @spec update(map()) :: {:ok, t()} | {:error, :not_found}
        def update(_), do: :ok
        @spec change(map()) :: %Ecto.Changeset{data: map()}
        def change(_), do: :ok
      end
      """)

    refute Specs.may_return_changeset?(specs, "MyApp.User", :update, 1)
    assert Specs.may_return_changeset?(specs, "MyApp.User", :change, 1)
  end

  describe "only the members that can match {:error, _} count" do
    defp may?(ret, extra \\ "") do
      """
      defmodule M do
        #{extra}
        @spec f() :: #{ret}
        def f, do: :ok
      end
      """
      |> collect()
      |> Specs.may_return_changeset?("M", :f, 0)
    end

    test "{:ok, map()} | {:error, :forbidden} is skipped" do
      refute may?("{:ok, map()} | {:error, :forbidden}")
      refute may?("{:ok, Oban.Job.t()} | {:error, :not_found}")
      refute may?(":ok | {:ok, term(), term()} | {:error, atom(), String.t()}")
    end

    test "{:ok, x} | {:error, term()} is flagged" do
      assert may?("{:ok, x} | {:error, term()} when x: var")
    end

    test "an unresolved result() is flagged" do
      assert may?("result()")
      assert may?("MyApp.Result.t()")
      assert may?("term()")
      assert may?("tuple()")
    end

    test "{:ok, t} | {:error, Ecto.Changeset.t()} is flagged; a bare changeset too" do
      assert may?("{:ok, t} | {:error, Ecto.Changeset.t()} when t: map()")
      assert may?("Ecto.Changeset.t()")
      assert may?("%Ecto.Changeset{}")
    end

    test "a named local type that expands to {:ok, _} | {:error, :a | :b} is skipped" do
      refute may?("result()", "@type result :: {:ok, map()} | {:error, :a | :b}")
      assert may?("result()", "@type result :: {:ok, map()} | {:error, map()}")
    end

    test "a when constraint is substituted into the members" do
      refute may?("{:ok, map()} | {:error, reason} when reason: :a | :b")
      assert may?("{:ok, map()} | {:error, reason} when reason: var")
      assert may?("result when result: {:error, Ecto.Changeset.t()}")
    end

    test "a variable or {atom(), x} member can be an error tuple" do
      assert may?("x when x: var")
      assert may?("{atom(), term()}")
    end
  end
end
