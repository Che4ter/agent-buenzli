defmodule Buenzli.SchemaAssertTest do
  use ExUnit.Case, async: true

  alias Buenzli.SchemaAssert

  # A repo that answers the one query with the rows of the test.
  defmodule Repo do
    def __adapter__, do: Process.get(:adapter, Ecto.Adapters.Postgres)

    def query!(sql, []) do
      ^sql = SchemaAssert.query()
      %{rows: Process.get(:rows)}
    end
  end

  @indexed ["posts", "posts_author_id_fkey", ["author_id"], true]
  @bare ["posts", "posts_org_id_fkey", ["org_id", "id"], false]

  defp failure(opts \\ []) do
    assert_raise(ExUnit.AssertionError, fn ->
      SchemaAssert.assert_foreign_keys_indexed(Repo, opts)
    end).message
  end

  setup do
    Process.put(:rows, [@indexed, @bare])
    :ok
  end

  test "the keys without an index" do
    assert SchemaAssert.foreign_keys_without_index(Repo) ==
             [%{table: "posts", columns: ["org_id", "id"], constraint: "posts_org_id_fkey"}]
  end

  test "the assertion names table, columns, constraint and rule" do
    assert failure() == "posts (org_id, id): posts_org_id_fkey has no index (MIG-08)"

    Process.put(:rows, [@indexed])
    assert SchemaAssert.assert_foreign_keys_indexed(Repo) == :ok
  end

  test "an exception with a reason passes, every other entry fails" do
    good = {"posts_org_id_fkey", "orgs are never deleted"}
    assert SchemaAssert.assert_foreign_keys_indexed(Repo, except: [good]) == :ok

    for {name, reason} <- [
          {"posts_org_id_fkey", ""},
          {"posts_org_id_fkey", " "},
          {"posts_org_id_fkey", nil}
        ] do
      assert failure(except: [{name, reason}]) == "except: posts_org_id_fkey has no reason"
    end

    assert failure(except: [good, {"gone_fkey", "why"}]) ==
             "except: gone_fkey is no foreign key of this database"

    assert failure(except: [good, {"posts_author_id_fkey", "why"}]) ==
             "except: posts_author_id_fkey has an index, remove the entry"
  end

  test "a database without a foreign key fails, nothing was checked" do
    Process.put(:rows, [])
    assert failure() =~ "nothing was checked"

    assert_raise ExUnit.AssertionError, fn -> SchemaAssert.foreign_keys_without_index(Repo) end
  end

  test "another database and an unknown option are refused" do
    assert_raise ArgumentError, ~r/unknown keys \[:exept\]/, fn ->
      SchemaAssert.assert_foreign_keys_indexed(Repo, exept: [])
    end

    Process.put(:adapter, Ecto.Adapters.MyXQL)

    assert_raise ArgumentError, ~r/PostgreSQL.*Ecto.Adapters.MyXQL/, fn ->
      SchemaAssert.foreign_keys_without_index(Repo)
    end
  end
end
