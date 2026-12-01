---
paths:
  - "**/src/{main,*Main}/**/ui/**/*.kt"
  - "**/ui/src/{main,*Main}/**/*.kt"
  - "**/*Screen.kt"
  - "**/*Route.kt"
  - "**/*Component*.kt"
  - "**/src/{main,*Main}/**/designsystem/**/*.kt"
  - "**/designsystem/src/{main,*Main}/**/*.kt"
  - "**/theme/**"
  - "**/res/values*/**"
---
<!-- stacks/android/rules/theming.md · loads on UI code, the design system and theme, and value resources -->

# Theming (Material 3)

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision. Motion scheme: ANDUI-48. Contrast: ANDA11Y-05.

- **ANDUI-39** Use only Material 3 components (`androidx.compose.material3`); no Material 2 imports. *(check: ktlint compose:material-two (opt-in))*
- **ANDUI-40** Take colours from `MaterialTheme.colorScheme` roles, type from `MaterialTheme.typography` and shapes from `MaterialTheme.shapes`; no `Color(0x…)` outside the theme files. *(planned check: NoRawColorOutsideTheme)*
- **ANDUI-41** Pair colour roles correctly: `onPrimary` on `primary`, `onXContainer` on `xContainer`.
- **ANDUI-42** Light and dark schemes both exist and both appear in the screenshot matrix. *(planned check: ScreenshotMatrixHasDark)*
- **ANDUI-43** `(policy)` Text sizes are `sp` from the type scale, and body text is at least 12 sp (the `sp` unit is official; the floor is the playbook's). *(planned check: NoDpTextSize)*
- **ANDUI-44** Customise components through `XDefaults.xColors()` and the like, not by re-implementing wrappers.
- **ANDUI-45** Dynamic colour sits behind a version check with a fallback scheme. *(check: lint NewApi)*
