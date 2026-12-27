---
paths:
  - "**/src/{main,*Main}/**/{auth,login,lock,unlock,vault}/**/*.kt"
  - "**/*{Pin,Password,Passphrase,Lock,Unlock,Recovery}{Screen,Route,Dialog,Sheet,ViewModel}.kt"
  - "**/*{Biometric,Keystore,KeyStore,Clipboard}*.kt"
  - "**/*Activity.kt"
  - "**/AndroidManifest.xml"
---
<!-- stacks/android/modules/sensitive-screens.md · screens for sign-in, lock and secrets, activities and the manifest (opt-in) -->

# Sensitive screens

**Use when:** the app shows or asks for secrets, such as passwords, PINs, recovery codes or decrypted text. Skip it for an app whose only secret is the sign-in through Credential Manager.

`(policy)` marks a rule that rests on a project decision, not on an official doc. Secrets in the saved state and in autofill: ANDSEC-23 and ANDSEC-24 in `android-security.md`; in a `StateFlow`: ANDUI-72 in `android-ui-layer.md`.

## On the screen

- **ANDSEC-26** While a screen that shows or asks for a secret is visible, its window has `FLAG_SECURE`; in an app with one activity one place sets it before such a screen is first drawn and clears it only when none is composed any more, transitions and the predictive back preview included. *prevents* the secret in a screenshot, a screen share or the overview of recent apps
- **ANDSEC-27** A dialog or popup that alone holds the secret uses `SecureFlagPolicy.SecureOn`; none above such a screen uses `SecureOff`. *prevents* a dialog window without the flag
- **ANDSEC-28** Such a screen hides foreign overlays: `Window.setHideOverlayWindows(true)` with the permission `HIDE_OVERLAY_WINDOWS` (API 31 and later; without the permission it throws), set in the same place as `FLAG_SECURE` (ANDSEC-26); only below API 31 `filterTouchesWhenObscured = true` on the view that confirms, in Compose on the `ComposeView` or `window.decorView`, not on `LocalView.current`. *prevents* tapjacking
- **ANDSEC-29** A secret copied to the clipboard carries `ClipDescription.EXTRA_IS_SENSITIVE`. *prevents* the secret in the preview that Android 13 and later shows after a copy
- **ANDSEC-30** An element that shows a secret sets `isSensitiveData = true` in its semantics (Compose UI 1.9, Android 14 and later). *prevents* a malicious accessibility service that reads it; real accessibility tools still can

## Locking and unlocking

- **ANDSEC-31** `(policy)` A security deadline (lock after 45 seconds) compares `SystemClock.elapsedRealtime()` when the app comes back, before it shows anything, besides any timer; the unlocked state and its time live only in memory, so a new process starts locked. *prevents* an app that stays unlocked because its timer stood still, or after a restart
- **ANDSEC-32** Biometrics that protect stored data unlock a Keystore key that requires user authentication: through `BiometricPrompt.CryptoObject` for a key per use, or a key with a validity period; never only a flag in the app. *prevents* a check that a modified or hooked app skips
- **ANDSEC-33** Data under a Keystore key that requires user authentication keeps a second way in (password, recovery code, new download): the key is lost for good when the user removes the screen lock and, by default, when a new fingerprint is enrolled and only biometrics unlock it. *prevents* data nobody can open again
