---
paths:
  - "**/database/**"
  - "**/data/**/db/**"
  - "**/schemas/**"
  - "**/*Dao*.kt"
  - "**/*Entity.kt"
  - "**/*Database*.kt"
  - "**/*Migration*.kt"
---
<!-- stacks/android/modules/room.md · database code, DAO and migration tests, exported schemas (opt-in) -->

# Room

**Use when:** the app persists with Room 3 (`androidx.room3`, KSP, `SQLiteDriver`). Skip it for apps on Room 2.x (`androidx.room`) or without a local database; the shapes carry over, the APIs do not.

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision. Data-layer rules: `android-data.md`.

- **ANDDATA-16** Apply the Room Gradle plugin with `room3 { schemaDirectory("$projectDir/schemas") }` and commit the exported schema JSON for every version. *(check: Room Gradle plugin, schemaDirectory required)*
- **ANDDATA-17** Every database version bump ships a migration (auto-migration or `Migration`) and a `MigrationTestHelper` test, plus one test that runs all migrations from version 1.
- **ANDDATA-18** No `fallbackToDestructiveMigration()` in release code, nor its forms `…From(…)` and `…OnDowngrade()`. *prevents* silent loss of unsynced user data. *(check: structure test NoDestructiveMigrationInMain)*
- **ANDDATA-19** `(policy)` Exception to ANDDATA-18: a database that is a rebuildable sync cache (nothing the user wrote, nothing unsynced) may use `fallbackToDestructiveMigration(dropAllTables = true)`, exempted by the check's own id with a reason, on its own line above the `Room.databaseBuilder(…)` expression or the enclosing `val`: `@Suppress("NoDestructiveMigrationInMain") // reason: <why>` (KT-11).
- **ANDDATA-20** DAO reads return `Flow`, one-shot DAO calls are `suspend`; a write that spans tables runs in one transaction (`@Transaction` DAO method or `withWriteTransaction`). *(review)*
- **ANDDATA-23** A write in `withWriteTransaction` or `useWriterConnection` whose caller can be cancelled (a ViewModel) runs in `withContext(NonCancellable) { … }`, or in the application scope (KTCORO-03): Room tells its flows only after the call has returned. *prevents* a saved change that other open screens do not show until the next write. *(review)*
- **ANDDATA-21** Room's data internals (ANDARCH-06) are the entities, the DAOs, the `RoomDatabase` class and, in KMP, the `@ConstructedBy` `expect object`.
- **KTTEST-18** DAO and repository tests run on a real in-memory database, never on mocked DAOs, with `BundledSQLiteDriver` (production uses it too): as local JVM tests where the module has a JVM target, else (an Android-only module) on a device; no Robolectric for database tests.
