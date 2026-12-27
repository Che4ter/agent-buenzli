---
paths:
  - "**/AndroidManifest.xml"
  - "**/notification/**"
  - "**/*Permission*.kt"
  - "**/*Notification*.kt"
---
<!-- stacks/android/rules/permissions.md · loads on the manifest and permission and notification code -->

# Permissions and notifications

Skill to load for permissions and exported components: `android-permissions-security` (`android-agent.md`).

- **ANDSEC-01** Request the minimum set of permissions; prefer permission-less alternatives (photo picker, one-time or approximate location, Location Button). Diff the manifest's permissions against a reviewed list. *(check: structure test ManifestPermissionAllowList)*
- **ANDSEC-02** Request a permission in context, at the user action that needs it; never at startup.
- **ANDSEC-03** Show a rationale when `shouldShowRequestPermissionRationale` is true. Denial degrades the feature gracefully; it never blocks the UI and never nags.
- **ANDSEC-04** Check the permission before every use (`checkSelfPermission`), and `areNotificationsEnabled()` before notifying. *(check: lint MissingPermission)*
- **AND-07** Create notification channels at startup, one per user-meaningful category.
- **AND-08** Request permissions from Compose with `rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission())`; the result updates state, it is not an event to the UI.
