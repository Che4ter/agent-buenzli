---
paths:
  - "**/AndroidManifest.xml"
  - "**/settings.gradle.kts"
  - "**/gradle/*.versions.toml"
---
<!-- stacks/android/rules/agent.md · loads on the manifest, settings.gradle.kts and the version catalog; otherwise read on demand (the digest points here for the skill table) · AND-12 and AND-13 are repeated in the digest, which has no paths -->

# Agent tools for Android

Done, test evidence and ratchets: the project's CLAUDE.md.

## Docs and skills

- **AND-12** Look up Android and Jetpack APIs with `android docs search "<topic>"`, then `android docs fetch <url>`, and cite the developer.android.com URL in the task report. Without the Android CLI, read the developer.android.com page directly and cite its URL.
- **AND-13** Load the area's official skill before the first edit (table below); a conflict with a rule resolves in favour of the rule, and the agent states the override (known conflicts below the table). Without the Android CLI, read the skill in https://github.com/android/skills.
- **AND-14** Use the `android` CLI for SDK management (`sdk`), emulators (`emulator`), screen captures (`screen`), APK/AAB analysis (`analyze`) and Compose preview rendering (`preview`); do not hand-roll adb scripts. Without the CLI, call the SDK's own tools (`sdkmanager`, `emulator`, `adb`, `apkanalyzer`) one command at a time, and check previews in the IDE or through the project's screenshot tests.

| Skill (official `android-skills`) | Load when | Rule ids |
|---|---|---|
| `navigation-3` | adding or changing destinations, scenes, deep links, back stacks | ANDUI-63, ANDUI-65, ANDUI-67, ANDUI-51, ANDUI-55 |
| `navigation-event` | only for a custom back handler | ANDUI-59, ANDUI-60 |
| `adaptive` | layout branches by window size, multi-pane, state across configuration changes | ANDUI-32, ANDUI-33, ANDUI-34, ANDUI-37 |
| `edge-to-edge` | new activity, text fields and IME, lists or FABs near system bars, dialogs | ANDUI-57, ANDUI-58, ANDUI-20 |
| `testing-setup` | auditing the test setup (analysis step only; setup follows the project's test rules) | KTTEST-03, ANDUI-35 |
| `jetpack-compose-performance` | jank or recomposition diagnosis, perf review of a screen | ANDUI-22, ANDUI-24, ANDUI-27, ANDUI-28, ANDUI-29, ANDUI-30, AND-10 |
| `android-cli` | device or emulator work, `analyze`, `preview`, `screen`, docs lookup | AND-12, AND-14, GRADLE-15 |
| `r8-analyzer` | before the first release build, after adding a reflective library | GRADLE-11, GRADLE-12, GRADLE-15, GRADLE-17 |
| `android-intent-security` | manifest component or intent-handling changes | ANDSEC-05, ANDSEC-06, ANDSEC-07 |
| `android-permissions-security` | adding any permission or exported component | ANDSEC-01, ANDSEC-03, ANDSEC-04, ANDSEC-05 |
| `anr-audit-and-fix` | pre-release audit, or an ANR trace | KTCORO-02, AND-09 |
| `restore-credentials` | implementing sign-in restore on a new device | ANDSEC-11 |
| `agp-9-upgrade` | an AGP major upgrade; not for Kotlin Multiplatform projects | GRADLE-04 |
| `android-profiler` | a measurement is needed (Perfetto, heap) | GRADLE-18, KTTEST-13, AND-09, AND-10, AND-11 |
| `play-policy-insights` | once before the first Play upload (Data safety, restricted permissions) | ANDSEC-19, ANDSEC-01 |

Known conflicts, each resolved in favour of the rule: `testing-setup` installs JUnit 4, JaCoCo, Compose Preview Screenshot Testing and permits Mockk (see KTTEST-03 and module `android-screenshots-roborazzi.md`); `navigation-3` offers "results as events" (`ResultEffect`; UI rules prefer state, see ANDUI-70); `restore-credentials` advises leaving `allowBackup` alone (ANDSEC-11 requires an explicit decision first).
