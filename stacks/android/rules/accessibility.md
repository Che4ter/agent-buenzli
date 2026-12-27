---
paths:
  - "**/src/{main,*Main}/**/ui/**/*.kt"
  - "**/ui/src/{main,*Main}/**/*.kt"
  - "**/*Screen.kt"
  - "**/*Route.kt"
  - "**/*Component*.kt"
  - "**/src/{main,*Main}/**/designsystem/**/*.kt"
  - "**/designsystem/src/{main,*Main}/**/*.kt"
---
<!-- stacks/android/rules/accessibility.md · loads on UI code (`ui/` Kotlin, screens, routes, components) and the design system -->

# Accessibility

Core, not a module: Core App Quality requires it. `(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision. ATF = Accessibility Test Framework, run through Roborazzi (module `android-screenshots-roborazzi.md`).

- **ANDA11Y-01** Touch targets are at least 48 dp; use `minimumInteractiveComponentSize` when the visual is smaller. *(check: ATF TouchTargetSizeCheck via Roborazzi)*
- **ANDA11Y-02** Every meaningful icon or image has a `contentDescription` from a string resource; decorative ones pass `null`. *(check: ATF SpeakableTextPresentCheck via Roborazzi)*
- **ANDA11Y-03** Custom `clickable` rows set `role` and `onClickLabel`; `toggleable` and `selectable` rows set `role` (they take no `onClickLabel`); for selection controls lift `toggleable` to the row and give the child's callback `null`.
- **ANDA11Y-04** Group related content with `semantics { }` or `mergeDescendants`, and check the traversal order. *(check: ATF TraversalOrderCheck via Roborazzi)*
- **ANDA11Y-05** Contrast is at least 4.5:1 for small text and 3:1 for large text and graphics. *(check: ATF TextContrastCheck, ImageContrastCheck via Roborazzi)*
- **ANDA11Y-06** `(policy)` Layouts survive 200 % font scale and display-size changes; one screenshot variant at `fontScale = 2f`, and one at the largest scale before a layout switches to another form. No fixed width or height in dp around text. *(test: the fontScale = 2f screenshots)*
- **ANDA11Y-07** Run ATF on every screenshot test; device tests call `enableAccessibilityChecks()` (API 34+, not under Robolectric). *(check: Roborazzi roborazzi-accessibility-check)*
- **ANDA11Y-08** Put the label on the clickable node (for example the `IconButton`), not on a child that clears its own semantics: ATF reads the child, so a label dropped from the button goes unnoticed. *(test: the button's content description is asserted)*
