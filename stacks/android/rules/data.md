---
paths:
  - "**/src/{main,*Main}/**/data/**"
  - "**/data/src/{main,*Main}/**"
  - "**/database/**"
  - "**/network/**"
  - "**/domain/**"
  - "**/sync/**"
  - "**/*Repository.kt"
---
<!-- stacks/android/rules/data.md · loads on data, database, network, domain, sync and repository code -->

# Data layer and offline-first

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision. Visibility of data internals: ANDARCH-06. Wire models: `android-serialization.md`. Room: module `android-room.md`.

- **KT-12** `(policy)` Expected failures (offline, not found, validation) are values: a sealed result type at the data and domain boundary. Exceptions are for bugs and for the platform.
- **KT-15** Domain time comes from an injected `kotlin.time.Clock` (stable from Kotlin 2.3; a constructor parameter; `Clock.System` only in the container); tests pass a fixed or test clock (TIME-03; TIME-01 and TIME-02 draw the line to real-world time). *(check: structure test NoClockSystemOutsideContainer)*
- **ANDDATA-01** The local data source is the single source of truth: repository reads come from it, network results are written into it first.
- **ANDDATA-02** Repository reads are observable, so the UI follows the local source as it changes (shape: KTCORO-04).
- **ANDDATA-03** Choose a write strategy per data type (online-only, queued, or lazy) and state it in the repository's KDoc.
- **ANDDATA-04** Sync survives process death and retries with backoff once the network is back (WorkManager form: ANDDATA-14 in module `android-background-work.md`).
- **ANDDATA-05** Conflicts are resolved by a stated policy (for example last write wins on server timestamps); the server is the final truth.
- **ANDDATA-06** A repository that holds mutable state (a `Mutex`, an in-memory cache, a connection flow) exists once per app: it is a shared value on the container, never built per screen.
- **ANDDATA-07** `(policy)` When a time belongs to a place (travel, events), it is stored as an instant plus that place's zone id, never as a fixed offset or a local time alone.
- **ANDDATA-08** `(policy)` App-wide sync is app-scoped: an object in the data layer started once from the Application or app container on the application scope, never from a ViewModel's `init`.
- **ANDDATA-22** A value computed from the stored one (a counter, a toggle, a list with one more entry) is read and written in one step: `updateData` (or `edit`) in DataStore, in Room one `UPDATE` statement or one transaction (`@Transaction` DAO method, `withWriteTransaction`, in Room 2 `withTransaction`); never from a value read earlier, such as the one on screen. *prevents* two quick changes of which one is lost. *(review)*
