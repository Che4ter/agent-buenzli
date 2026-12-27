---
paths:
  - "**/*Screen.kt"
  - "**/navigation/**"
  - "**/*Activity.kt"
  - "**/AndroidManifest.xml"
---
<!-- stacks/android/rules/adaptive.md · loads on screens, navigation and activity code and the manifest -->

# Adaptive and large screens

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision.

- **ANDUI-32** No orientation lock and no `resizeableActivity="false"`; from target SDK 36 both are ignored at 600 dp and wider anyway (the opt-out ends at target SDK 37). *(check: lint LockedOrientationActivity, SourceLockedOrientationActivity, NonResizeableActivity)*
- **ANDUI-33** Navigation chrome adapts to the window size class (`NavigationSuiteScaffold`); layouts branch on window size, never on device type. *(check: lint ConfigurationScreenWidthHeight)*
- **ANDUI-34** State survives rotation, fold and resize: scroll, text input and selection (`rememberSaveable`, ViewModel, saveable back stack). Not a secret: it may be typed again (ANDSEC-23).
- **ANDUI-35** `(policy)` Screens with input get a `StateRestorationTester` test. *(test: one StateRestorationTester test per input screen)*
- **ANDUI-36** `(policy)` Screens with layout branches get screenshots at compact, medium and expanded widths (for example 411, 673 and 840 dp). *(test: the screenshots at three widths)*
- **ANDUI-37** Keyboard and mouse basics work: text input with a hardware keyboard, every clickable reachable by focus.
- **ANDUI-38** `(policy)` Text lines on wide layouts stay at 45 to 75 characters (max width on text blocks).
