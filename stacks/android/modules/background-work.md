---
paths:
  - "**/work/**"
  - "**/sync/**"
  - "**/service/**"
  - "**/*Worker*.kt"
  - "**/*Service.kt"
  - "**/AndroidManifest.xml"
---
<!-- stacks/android/modules/background-work.md · worker, sync and service code and the manifest (opt-in) -->

# Background work

**Use when:** the app syncs, uploads, or runs foreground services or WorkManager workers. Skip it when the app does no work outside the foreground UI.

Sync starts from the application scope (ANDDATA-08 in `android-data.md`).

- **AND-15** Persistent deferrable work uses WorkManager; user-initiated transfers use user-initiated data transfer (UIDT) jobs (Android 14, API 34, and later; WorkManager below); a foreground service only when no specific API fits.
- **AND-16** Every foreground service and long-running worker declares its `foregroundServiceType` in the manifest and at `setForeground`. *(check: lint ForegroundServiceType, manifest side only)*
- **AND-19** A started service stops itself with `stopSelf(startId)`, with the id of the last start it received, once the work of all starts is done or cancelled; never with `stopSelf()`. In `onTimeout` it cancels the work and calls `stopSelf()` at once, the one place for it: the system crashes a service that is still there seconds later. *prevents* a crash when the next `startForegroundService` is already on its way
- **ANDDATA-14** Sync is unique work (`enqueueUniqueWork` / `enqueueUniquePeriodicWork`) with an explicit `ExistingWorkPolicy` / `ExistingPeriodicWorkPolicy` and network constraints. *(check: lint BadPeriodicWorkRequestEnqueue, periodic work only)*
- **ANDDATA-15** A worker is idempotent (safe to retry: a write with an unknown outcome, WRITE-01, WRITE-06) and returns `Result.retry()` only for transient errors.
- **KTTEST-14** Test workers with `TestListenableWorkerBuilder` and the WorkManager test helpers.
