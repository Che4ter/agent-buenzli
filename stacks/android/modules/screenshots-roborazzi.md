---
paths:
  - "**/*Screenshot*.kt"
  - "**/screenshots/**"
  - "**/src/test/**/ui/**"
---
<!-- stacks/android/modules/screenshots-roborazzi.md · screenshot tests and UI unit tests (opt-in) -->

# Screenshot tests (Roborazzi)

**Use when:** the project records and verifies Compose screenshots with Roborazzi on Robolectric. Skip it when screenshots use another tool; keep the matrix and ATF rules there.

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision. Matrix rules also appear as ANDUI-42, ANDA11Y-06 and ANDUI-36.

- **KTTEST-19** Screenshot tests render the stateless screen with a hand-built `UiState`; no container, no ViewModel, no fakes wired through the app graph.
- **KTTEST-20** `(policy)` Matrix per screen: light and dark at compact width, plus expanded width and a large font scale for screens with layout branches. Keep the matrix small enough for CI time.
- **KTTEST-21** Recorded images change only in a commit that explains why, and only after somebody looked at each new or changed one: a recording is green whatever it shows; `verifyRoborazziDebug` runs in the gate. *(check: Gradle verifyRoborazziDebug)*
- **KTTEST-22** Enable the Roborazzi accessibility (ATF) check at `Error` level for new screens; start existing screens at warning level. See ANDA11Y-07.
- **KTTEST-23** Take the shot after the UI is idle (`waitForIdle()`), or pause `mainClock` and advance it; show no indeterminate or infinite animation. See ANDUI-54.
- **KTTEST-24** A flaky screenshot is a defect: fix the cause (clock, animation, locale, font), never re-record to make it pass.
- **KTTEST-25** A shot that comes out as plain window background in a full run but renders alone has no drawn frame yet: invalidate the root view and `waitForIdle()` before the capture.
- **KTTEST-26** Prove the ATF gate with an element that fails a check by construction (an unlabeled clickable). Shrinking a child inside a Material 3 component does not fail `TouchTargetSizeCheck`, because the component keeps a 48 dp touch area.
