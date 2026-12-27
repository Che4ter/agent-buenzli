---
paths:
  - "**/src/test/**"
  - "**/src/androidTest/**"
  - "**/src/*Test/**"
---
<!-- stacks/android/rules/testing.md · loads on test sources (unit, instrumented, commonTest, host tests) -->

# Testing

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision. Screenshot tests: module `android-screenshots-roborazzi.md`. Minimum test set and coverage floor (KTTEST-01, KTTEST-02): `android-gradle.md`.

- **KTTEST-03** Fakes over mocks: no mocking framework for your own types.
- **KTTEST-04** Assert a `StateFlow` through `.value`; with `WhileSubscribed`, collect it in `backgroundScope` first.
- **KTTEST-05** No real-time waits: no `Thread.sleep`, no real-time `delay`, no `waitUntil` without a condition; use `runTest`, test dispatchers and `mainClock`. *(check: structure test NoSleepInTests)*
- **KTTEST-29** In `runTest`, code under test gets test dispatchers in place of `Dispatchers.IO` and `Dispatchers.Default`; where real threads are unavoidable (database, socket), no `withTimeout` on virtual time wraps the call. *prevents* a timeout that fires at once
- **KTTEST-06** Share one `TestDispatcher` scheduler across a test; call `Dispatchers.setMain` for ViewModel tests.
- **KTTEST-07** UI tests check wiring; business rules are tested in the domain and data layers.
- **KTTEST-08** A test that would still pass with its change reverted is a defect.
- **KTTEST-09** Use the lowest pyramid layer that answers the question: unit, then Robolectric component test, then device.
- **KTTEST-10** Name a test class `<Subject>Test` and a test double `Fake<Type>`.
- **KTTEST-11** Robolectric tests do not run an `Application` that opens native libraries the host lacks (a bundled SQLite driver): point Robolectric at a plain or test `Application` and build the container in the test; check the real `onCreate` on an emulator.
- **KTTEST-12** `(policy)` Test function names contain no spaces or backticks (instrumented tests on Android runtimes before API 30 reject them, and one style serves host and device tests); underscores separate the parts: `pop_emptyStack_throws`. *(check: structure test NoBacktickTestNames)*
