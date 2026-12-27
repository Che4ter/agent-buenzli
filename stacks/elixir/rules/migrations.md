---
paths:
  - "priv/repo/migrations/**"
---
<!-- stacks/elixir/rules/migrations.md · loads on migrations -->

# Migrations

MIG-01, 02 and 04–07 protect a live database. A project without production data may record that they apply from its first production deployment.

- **MIG-01** Create an index on a big live table with `concurrently: true` in its own migration with `@disable_ddl_transaction true`, and either `migration_lock: :pg_advisory_lock` in the repo config or `@disable_migration_lock true`. *prevents* writes blocked while the index builds.
- **MIG-02** Add a constraint to an existing big table with `validate: false`, then `VALIDATE CONSTRAINT` in a later migration. For a null or default change on an unchanged type use `execute/2`, not `modify/3` (which rewrites the type).
- **MIG-03** Edit a migration in place only before it has run on any shared database; afterwards write a new one.
- **MIG-04** Drop or rename a column in two deploys: first stop reading and writing it (and remove it from the schema), then drop it.
- **MIG-05** Make an existing column `NOT NULL` through a `CHECK (col IS NOT NULL)` constraint added `NOT VALID`, validated, then `SET NOT NULL` and drop the check.
- **MIG-06** Backfill data outside the schema migration (a separate data migration or task), in batches, idempotently.
- **MIG-07** Every migration is reversible: `change/0` with reversible commands, or explicit `up/0` and `down/0`.
- **MIG-08** Every foreign key states `on_delete:` and has an index whose leading columns are the foreign key's columns (in any order), also for composite keys, `on_delete: :nilify_all` and self references. For a composite key an index that starts with a column referencing a unique column is enough: `(post_id)` for `(post_id, org_id)` on `posts (id, org_id)`, not `(org_id)`. *prevents* a table scan on every delete of a referenced row. *(test helper: `Buenzli.SchemaAssert.assert_foreign_keys_indexed/2`)*
- **MIG-09** Migrations do not use schema modules or context functions; use table names and `execute`, so later schema changes cannot break old migrations.
- **MIG-10** A migration that takes a strong lock on a live table sets `lock_timeout` so it fails fast instead of queueing every query behind it.

Enum columns get a `CHECK` constraint (ECTO-03).
