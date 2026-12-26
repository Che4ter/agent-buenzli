defmodule Buenzli.SchemaAssertQueryTest do
  # The catalog query of `Buenzli.SchemaAssert` against a PostgreSQL of its own, without a TCP
  # port, in a temp folder. Skipped where no `initdb` is installed, and for root, which PostgreSQL
  # refuses.
  use ExUnit.Case, async: true

  @bin (System.find_executable("initdb") ||
          "/usr/lib/postgresql/*/bin/initdb" |> Path.wildcard() |> List.last() || "")
       |> Path.dirname()
  @root? match?({"0\n", 0}, System.cmd("id", ["-u"]))

  @skip (cond do
           @bin == "." -> "no PostgreSQL (initdb) on this machine"
           @root? -> "PostgreSQL does not start as root"
           true -> false
         end)
  @moduletag skip: @skip
  @moduletag timeout: 120_000

  # One table per case; the name of its key says what the query must answer.
  @schema """
  -- It defines a second @> for arrays of int. Not every installation has it.
  DO $$ BEGIN
    IF EXISTS (SELECT FROM pg_available_extensions WHERE name = 'intarray') THEN
      CREATE EXTENSION intarray;
    END IF;
  END $$;
  CREATE TABLE p (id int PRIMARY KEY, a int, b int, UNIQUE (a, b));
  CREATE TABLE q (code text PRIMARY KEY);

  CREATE TABLE t01 (p_id int CONSTRAINT no_index REFERENCES p);
  CREATE TABLE t02 (p_id int CONSTRAINT ok_plain REFERENCES p);
  CREATE INDEX ON t02 (p_id);
  CREATE TABLE t03 (p_id int PRIMARY KEY CONSTRAINT ok_primary_key REFERENCES p);
  CREATE TABLE t04 (x int, p_id int CONSTRAINT no_second_column REFERENCES p);
  CREATE INDEX ON t04 (x, p_id);
  CREATE TABLE t05 (x int, p_id int CONSTRAINT no_only_included REFERENCES p);
  CREATE INDEX ON t05 (x) INCLUDE (p_id);
  CREATE TABLE t06 (p_id int CONSTRAINT no_expression REFERENCES p);
  CREATE INDEX ON t06 ((p_id + 1));
  CREATE TABLE t07 (p_id int CONSTRAINT ok_hash REFERENCES p);
  CREATE INDEX ON t07 USING hash (p_id);
  CREATE TABLE t08 (p_id int CONSTRAINT no_brin REFERENCES p);
  CREATE INDEX ON t08 USING brin (p_id);
  CREATE TABLE t09 (id int PRIMARY KEY, up int CONSTRAINT no_self_reference REFERENCES t09);

  CREATE TABLE t10 (a int, b int, c int, CONSTRAINT ok_other_order FOREIGN KEY (a, b) REFERENCES p (a, b));
  CREATE INDEX ON t10 (b, a, c);
  CREATE TABLE t11 (a int, b int, c int, CONSTRAINT no_column_between FOREIGN KEY (a, b) REFERENCES p (a, b));
  CREATE INDEX ON t11 (a, c, b);
  CREATE TABLE t12 (a int, b int, CONSTRAINT no_half FOREIGN KEY (a, b) REFERENCES p (a, b));
  CREATE INDEX ON t12 (a) INCLUDE (b);

  CREATE TABLE t13 (x int, p_id int CONSTRAINT no_partial REFERENCES p);
  CREATE INDEX ON t13 (p_id) WHERE x IS NOT NULL;
  CREATE TABLE t14 ("pId" int CONSTRAINT ok_partial_without_nulls REFERENCES p);
  CREATE INDEX ON t14 ("pId") WHERE "pId" IS NOT NULL;
  CREATE TABLE t15 (a int, b int, CONSTRAINT ok_partial_two FOREIGN KEY (a, b) REFERENCES p (a, b));
  CREATE INDEX ON t15 (a, b) WHERE a IS NOT NULL AND b IS NOT NULL;
  CREATE TABLE t16 (p_id int CONSTRAINT no_partial_null REFERENCES p);
  CREATE INDEX ON t16 (p_id) WHERE p_id IS NULL;

  CREATE TABLE t17 (id int, p_id int CONSTRAINT no_partitioned REFERENCES p) PARTITION BY RANGE (id);
  CREATE TABLE t17a PARTITION OF t17 FOR VALUES FROM (0) TO (9);
  CREATE TABLE t18 (id int, p_id int CONSTRAINT ok_partitioned REFERENCES p) PARTITION BY RANGE (id);
  CREATE TABLE t18a PARTITION OF t18 FOR VALUES FROM (0) TO (9);
  CREATE INDEX ON t18 (p_id);
  CREATE SCHEMA other;
  CREATE TABLE other.t19 (p_id int CONSTRAINT no_other_schema REFERENCES p);

  CREATE TABLE t20 (code text CONSTRAINT no_other_collation REFERENCES q);
  CREATE INDEX ON t20 (code COLLATE "POSIX");
  CREATE TABLE t21 (code text CONSTRAINT ok_text REFERENCES q);
  CREATE INDEX ON t21 (code);
  CREATE TABLE t22 (b int, a int, CONSTRAINT ok_reversed_table FOREIGN KEY (a, b) REFERENCES p (a, b));
  CREATE INDEX ON t22 (a, b) WHERE a IS NOT NULL AND b IS NOT NULL;
  CREATE TABLE t23 (p_id int CONSTRAINT no_invalid REFERENCES p);
  CREATE INDEX t23_idx ON t23 (p_id);
  UPDATE pg_index SET indisvalid = false WHERE indexrelid = 't23_idx'::regclass;

  -- A column that references a unique one finds the rows of one parent without the other columns.
  CREATE UNIQUE INDEX ON p (id, a);
  CREATE UNIQUE INDEX ON p (id, a, b);
  CREATE TABLE t24 (p_id int, a int, CONSTRAINT ok_unique_first FOREIGN KEY (p_id, a) REFERENCES p (id, a));
  CREATE INDEX ON t24 (p_id);
  CREATE TABLE t25 (p_id int, a int, CONSTRAINT no_other_column_first FOREIGN KEY (p_id, a) REFERENCES p (id, a));
  CREATE INDEX ON t25 (a) INCLUDE (p_id);
  CREATE TABLE t26 (p_id int, a int, b int, CONSTRAINT ok_unique_second FOREIGN KEY (b, a, p_id) REFERENCES p (b, a, id));
  CREATE INDEX ON t26 (b, p_id);
  CREATE TABLE t27 (p_id int, a int, x int, CONSTRAINT no_unique_behind_other FOREIGN KEY (p_id, a) REFERENCES p (id, a));
  CREATE INDEX ON t27 (x, p_id);
  CREATE TABLE r (a int, b int, UNIQUE (a, b));
  CREATE UNIQUE INDEX ON r (a) WHERE b = 1;
  CREATE TABLE t28 (a int, b int, CONSTRAINT no_partly_unique FOREIGN KEY (a, b) REFERENCES r (a, b));
  CREATE INDEX ON t28 (a);
  CREATE TABLE t29 (p_id int, a int, CONSTRAINT no_unique_partial FOREIGN KEY (p_id, a) REFERENCES p (id, a));
  CREATE INDEX ON t29 (p_id) WHERE a = 1;
  """

  setup_all do
    # A socket path may have about 100 bytes, so not the project's tmp folder.
    dir = Path.join(System.tmp_dir!(), "buenzli-pg-#{System.unique_integer([:positive])}")
    File.mkdir_p!(dir)
    data = Path.join(dir, "data")
    options = "-k #{dir} -c listen_addresses='' -c fsync=off -c shared_buffers=16MB"

    on_exit(fn ->
      System.cmd(bin("pg_ctl"), ["-D", data, "-m", "immediate", "-w", "stop"],
        stderr_to_stdout: true
      )

      File.rm_rf!(dir)
    end)

    run!("initdb", ["-D", data, "-U", "postgres", "-A", "trust", "--no-sync"])
    log = Path.join(dir, "log")
    run!("pg_ctl", ["-D", data, "-o", options, "-l", log, "-w", "start"])
    %{dir: dir}
  end

  test "which index serves a foreign key", %{dir: dir} do
    psql!(dir, @schema)
    rows = dir |> psql!(Buenzli.SchemaAssert.query()) |> String.split("\n", trim: true)

    answers =
      Map.new(rows, &(&1 |> String.split("|") |> then(fn [_, name, _, ok] -> {name, ok} end)))

    assert map_size(answers) == 29
    # One row per key: a partition's copy is left out.
    assert length(rows) == 29

    expected =
      Map.new(answers, fn {name, _} -> {name, if(name =~ ~r/^ok_/, do: "t", else: "f")} end)

    assert answers == expected

    assert "t22|ok_reversed_table|{a,b}|t" in rows
    assert "t10|ok_other_order|{a,b}|t" in rows
    assert "other.t19|no_other_schema|{p_id}|f" in rows
  end

  defp psql!(dir, sql) do
    file = Path.join(dir, "in.sql")
    File.write!(file, sql)
    run!("psql", ["-h", dir, "-U", "postgres", "-qAtX", "-v", "ON_ERROR_STOP=1", "-f", file])
  end

  defp run!(program, args) do
    {out, status} = System.cmd(bin(program), args, stderr_to_stdout: true, env: [{"LC_ALL", "C"}])
    assert status == 0, "#{program}: #{out}"
    out
  end

  defp bin(program), do: Path.join(@bin, program)
end
