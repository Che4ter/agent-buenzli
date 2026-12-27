---
paths:
  - "**/src/{main,*Main}/**/data/**"
  - "**/data/src/{main,*Main}/**"
  - "**/network/**"
  - "**/log/**"
  - "**/logging/**"
  - "**/*Logger*.kt"
  - "**/*Application.kt"
  - "**/AndroidManifest.xml"
  - "**/proguard-rules.pro"
  - "**/keepRules/*.keep"
---
<!-- stacks/android/rules/privacy.md · loads on data, network, logging and Application code, the manifest and keep rules -->

# Privacy and logging

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision.

- **ANDSEC-16** Log no PII, tokens or server payloads; log ids and error kinds only. *(check: lint LogInfoDisclosure from com.android.security.lint:lint, by suspicious words)*
- **ANDSEC-17** Log through one wrapper with levels; only the wrapper calls `android.util.Log`. Release builds strip verbose and debug output (an `-assumenosideeffects` keep rule on the wrapper). *(check: structure test NoDirectAndroidLog)*
- **ANDSEC-18** Never use device identifiers (IMEI, phone number, serial) as ids; generate app-scoped ids. *(check: lint HardwareIds)*
- **ANDSEC-19** Minimise data: do not store or send what the feature does not need, and know the permissions each dependency adds to the merged manifest.
- **ANDSEC-20** `(policy)` Crash reporting, if any, scrubs PII and is opt-in as the privacy policy states.
