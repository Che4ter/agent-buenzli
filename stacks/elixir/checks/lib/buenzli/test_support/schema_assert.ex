defmodule Buenzli.SchemaAssert do
  @moduledoc """
  Reads the schema of the test database, for rules that hold for every table (MIG-08):
  a foreign key without an index makes each delete of the referenced row scan the whole table.

      test "every foreign key has an index" do
        SchemaAssert.assert_foreign_keys_indexed(MyApp.Repo,
          except: [{"audit_logs_user_id_fkey", "users are never deleted"}]
        )
      end

  A new table is covered without a new test: the list of keys comes from the database.
  PostgreSQL only. The test needs a database connection of `repo` (with the sandbox, a
  checked-out one, as every `DataCase` has).
  """

  @type foreign_key :: %{table: String.t(), columns: [String.t()], constraint: String.t()}

  # An index serves the key when its first columns are the key's columns, in any order. It must
  # be valid, of a kind that finds a row by equality, and hold every row that has a key: no
  # `WHERE`, or one that leaves out only NULLs of the key (`WHERE user_id IS NOT NULL`), which
  # PostgreSQL uses for the lookup of a delete. For a key of several columns that is one of the
  # columns, or all of them in the order of the key.
  # Of a key of several columns, fewer do when one of them references a column that is unique by
  # itself: `(post_id, org_id)` on `posts (id, org_id)` is served by an index on `post_id`, which
  # finds the rows of that one post. An index on `org_id` finds those of the whole org.
  # An index in another collation than the column's does not serve it either. `@>` is named with
  # its schema: the extension intarray has one of its own.
  # `INCLUDE` columns are in `indkey` too, after `indnkeyatts`. A partition's copy of a key
  # (`conparentid`) is left out: its parent stands for it. `indkey` counts from 0.
  @query """
  SELECT c.conrelid::regclass::text,
         c.conname::text,
         key.cols,
         EXISTS (SELECT 1
                   FROM pg_index i
                   JOIN pg_class ic ON ic.oid = i.indexrelid
                   JOIN pg_am am ON am.oid = ic.relam
                  WHERE i.indrelid = c.conrelid
                    AND i.indisvalid
                    AND (i.indpred IS NULL
                         OR pg_get_expr(i.indpred, i.indrelid) = ANY (
                              SELECT format('(%I IS NOT NULL)', col) FROM unnest(key.cols) AS col
                              UNION ALL
                              SELECT '(' || string_agg(format('(%I IS NOT NULL)', col), ' AND '
                                                       ORDER BY pos) || ')'
                                FROM unnest(key.cols) WITH ORDINALITY AS u(col, pos)))
                    AND am.amname IN ('btree', 'hash')
                    AND (i.indnkeyatts >= cardinality(c.conkey)
                         AND (i.indkey::int2[])[0:cardinality(c.conkey) - 1]
                             OPERATOR(pg_catalog.@>) c.conkey
                         OR EXISTS (SELECT 1
                                      FROM unnest(c.conkey, c.confkey) AS k(num, ref)
                                      JOIN pg_index u ON u.indrelid = c.confrelid AND u.indkey[0] = k.ref
                                     WHERE u.indisunique
                                       AND u.indisvalid
                                       AND u.indnkeyatts = 1
                                       AND u.indpred IS NULL
                                       AND array_position(i.indkey::int2[], k.num) < i.indnkeyatts
                                       AND c.conkey OPERATOR(pg_catalog.@>)
                                           (i.indkey::int2[])[0:array_position(i.indkey::int2[], k.num)]))
                    AND NOT EXISTS (SELECT 1
                                      FROM unnest(i.indkey::int2[], i.indcollation::oid[]) AS x(num, coll)
                                      JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = x.num
                                     WHERE a.attnum = ANY (c.conkey) AND x.coll <> a.attcollation))
    FROM pg_constraint c
    JOIN pg_namespace n ON n.oid = c.connamespace
   CROSS JOIN LATERAL (
         SELECT ARRAY(SELECT a.attname::text
                        FROM unnest(c.conkey) WITH ORDINALITY AS k(num, pos)
                        JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = k.num
                       ORDER BY k.pos) AS cols) AS key
   WHERE c.contype = 'f'
     AND c.conparentid = 0
     AND n.nspname NOT IN ('pg_catalog', 'information_schema')
   ORDER BY 1, 2
  """

  @doc false
  def query, do: @query

  @doc """
  The foreign keys of the database that no index serves. An index serves a key when it starts
  with the key's columns, in any order, and holds every row that has a key. It may stop at a
  column that references a unique one: an index on `post_id` serves the key `(post_id, org_id)`
  on `posts (id, org_id)`. That is less than MIG-08 asks for, but no delete scans the table.
  Raises when the database has no foreign key at all: then nothing was checked (an empty
  database, or the wrong repo).
  """
  @spec foreign_keys_without_index(module()) :: [foreign_key()]
  def foreign_keys_without_index(repo), do: for({key, false} <- foreign_keys(repo), do: key)

  @doc """
  Fails when a foreign key has no index and stands in no `except:` entry.

  `except:` is a list of `{constraint name, reason}`. An entry without a reason, one that names no
  foreign key, and one whose key has an index by now fail too, so the list holds only what it
  has to.
  """
  @spec assert_foreign_keys_indexed(module(), except: [{String.t(), String.t()}]) :: :ok
  def assert_foreign_keys_indexed(repo, opts \\ []) do
    except = opts |> Keyword.validate!(except: []) |> Keyword.fetch!(:except)
    keys = foreign_keys(repo)
    names = for {name, _reason} <- except, do: name

    missing =
      for {%{constraint: name} = key, false} <- keys, name not in names do
        "#{key.table} (#{Enum.join(key.columns, ", ")}): #{name} has no index (MIG-08)"
      end

    case missing ++ Enum.flat_map(except, &entry_problem(&1, keys)) do
      [] -> :ok
      problems -> flunk(Enum.join(problems, "\n"))
    end
  end

  defp entry_problem({name, reason}, keys) do
    indexed = for {%{constraint: ^name}, indexed?} <- keys, do: indexed?

    cond do
      not (is_binary(reason) and String.trim(reason) != "") ->
        ["except: #{name} has no reason"]

      indexed == [] ->
        ["except: #{name} is no foreign key of this database"]

      Enum.all?(indexed) ->
        ["except: #{name} has an index, remove the entry"]

      true ->
        []
    end
  end

  # `{foreign key, has an index?}` of every foreign key.
  defp foreign_keys(repo) do
    postgres!(repo)

    case repo.query!(query(), []).rows do
      [] ->
        flunk(
          "#{inspect(repo)} has no foreign key, so nothing was checked: is the test database migrated?"
        )

      rows ->
        for [table, name, columns, indexed?] <- rows,
            do: {%{table: table, columns: columns, constraint: name}, indexed?}
    end
  end

  defp postgres!(repo) do
    adapter = repo.__adapter__()

    if adapter != Ecto.Adapters.Postgres do
      raise ArgumentError,
            "Buenzli.SchemaAssert reads the catalogs of PostgreSQL, #{inspect(repo)} uses #{inspect(adapter)}"
    end
  end

  @spec flunk(String.t()) :: no_return()
  defp flunk(message), do: raise(ExUnit.AssertionError, message: message)
end
