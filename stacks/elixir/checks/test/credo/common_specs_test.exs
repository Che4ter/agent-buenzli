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

  test "delegate_definitions/1 keeps the defaults each arity leaves out, filled from the left" do
    assert """
           defmodule MyApp.Projects do
             defdelegate update(a, b \\\\ 1, c \\\\ 2), to: MyApp.Links
           end
           """
           |> Code.string_to_quoted!()
           |> Specs.delegate_definitions() == %{
             {"MyApp.Projects", :update, 1} => {{"MyApp.Links", :update, 3}, [1, 2]},
             {"MyApp.Projects", :update, 2} => {{"MyApp.Links", :update, 3}, [2]},
             {"MyApp.Projects", :update, 3} => {{"MyApp.Links", :update, 3}, []}
           }
  end

  describe "delegates/1" do
    defp delegates(code), do: code |> Code.string_to_quoted!() |> Specs.delegates()

    test "keys each facade by {module, name, arity}, targets resolved through the aliases" do
      assert delegates("""
             defmodule MyApp.Projects do
               alias MyApp.Projects.Links
               defdelegate delete_link(params), to: Links
               defdelegate remove(params), to: Links, as: :delete_link
               defdelegate full(params), to: MyApp.Other
               defdelegate self_sub(params), to: __MODULE__.Sub
               defdelegate renamed(params), to: __MODULE__, as: :delete_link

               defmodule Inner do
                 defdelegate run(), to: Links
               end
             end
             """) == %{
               {"MyApp.Projects", :delete_link, 1} => {"MyApp.Projects.Links", :delete_link, 1},
               {"MyApp.Projects", :remove, 1} => {"MyApp.Projects.Links", :delete_link, 1},
               {"MyApp.Projects", :full, 1} => {"MyApp.Other", :full, 1},
               {"MyApp.Projects", :self_sub, 1} => {"MyApp.Projects.Sub", :self_sub, 1},
               {"MyApp.Projects", :renamed, 1} => {"MyApp.Projects", :delete_link, 1},
               {"MyApp.Projects.Inner", :run, 0} => {"MyApp.Projects.Links", :run, 0}
             }
    end

    test "each arity of a default maps to the target at the full arity" do
      assert delegates("""
             defmodule MyApp.Projects do
               defdelegate update(a, b \\\\ 1, c \\\\ 2), to: MyApp.Links
             end
             """) == %{
               {"MyApp.Projects", :update, 1} => {"MyApp.Links", :update, 3},
               {"MyApp.Projects", :update, 2} => {"MyApp.Links", :update, 3},
               {"MyApp.Projects", :update, 3} => {"MyApp.Links", :update, 3}
             }
    end

    test "the deprecated list form gives one entry per function" do
      assert delegates("""
             defmodule MyApp.Projects do
               defdelegate [first(x), second(x, y)], to: MyApp.Links
             end
             """) == %{
               {"MyApp.Projects", :first, 1} => {"MyApp.Links", :first, 1},
               {"MyApp.Projects", :second, 2} => {"MyApp.Links", :second, 2}
             }
    end

    test "of two defdelegates of one function, the first wins (Elixir runs the first clause)" do
      assert delegates("""
             defmodule MyApp.Projects do
               defdelegate f(x), to: MyApp.First
               defdelegate f(x), to: MyApp.Second
             end
             """) == %{{"MyApp.Projects", :f, 1} => {"MyApp.First", :f, 1}}
    end

    test "a target that is no alias or __MODULE__ form and a name that is no atom are left out" do
      assert delegates("""
             defmodule MyApp.Projects do
               defdelegate encode(term), to: :erlang, as: :term_to_binary
               defdelegate run(x), to: mod
               defdelegate unquote(name)(x), to: MyApp.Links
               defdelegate other(x), to: unquote(target)
               defdelegate bad_as(x), to: MyApp.Links, as: "string"
             end
             """) == %{}
    end
  end

  test "a nested module with an Erlang or unknown name keeps its specs to itself" do
    for name <- [":erl", "unquote(name)"] do
      specs =
        collect("""
        defmodule M do
          defmodule #{name} do
            @spec a() :: :ok
          end

          @spec b() :: :ok
        end
        """)

      refute Map.has_key?(specs, {"M", :a, 0})
      assert Map.has_key?(specs, {"M", :b, 0})
    end
  end
end
