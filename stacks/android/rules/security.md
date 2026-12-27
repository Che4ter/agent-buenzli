---
paths:
  - "**/AndroidManifest.xml"
  - "**/res/xml/**"
  - "**/src/{main,*Main}/**/data/**"
  - "**/data/src/{main,*Main}/**"
  - "**/network/**"
  - "**/auth/**"
  - "**/notification/**"
  - "**/*WebView*.kt"
  - "**/*Activity.kt"
  - "**/*Service.kt"
  - "**/*Receiver.kt"
  - "**/app/build.gradle.kts"
  - "**/gradle.properties"
---
<!-- stacks/android/rules/security.md · loads on manifests, XML configs, data, network, auth, notification, WebView and component code, the app build script and gradle.properties -->

# Security

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision. Skill to load for components and intents: `android-intent-security` (`android-agent.md`).

## Components and IPC

- **ANDSEC-05** Set `android:exported="false"` unless another app must start the component; an exported component validates every incoming intent. *(check: lint ExportedService, ExportedReceiver, ExportedContentProvider)*
- **ANDSEC-25** A receiver registered in code goes through `ContextCompat.registerReceiver` with `RECEIVER_NOT_EXPORTED`; only one that listens to other apps, or to system apps such as Bluetooth and telephony (their broadcasts never arrive otherwise), is `RECEIVER_EXPORTED`, and it validates what it receives. *prevents* another app that sends forged broadcasts to it. *(check: lint UnspecifiedRegisterReceiverFlag)*
- **ANDSEC-06** Use explicit intents for your own components; never bind a service with an implicit intent. *(check: lint UnsafeImplicitIntentLaunch)*
- **ANDSEC-07** A `PendingIntent` is `FLAG_IMMUTABLE` unless mutation is required. *(check: lint UnspecifiedImmutableFlag)*

## Network

- **ANDSEC-08** HTTPS only: a network security config with no cleartext base; user CAs only inside `<debug-overrides>`. *(check: lint InsecureBaseConfiguration, AcceptsUserCertificates)*
- **ANDSEC-09** No custom `TrustManager` or `HostnameVerifier` that accepts everything. *(check: lint TrustAllX509TrustManager, BadHostnameVerifier)*

## Data at rest

- **ANDSEC-10** Keep private data in internal storage, encrypt sensitive data at rest with a Keystore key, and put nothing sensitive on external storage. *(check: lint WorldReadableFiles)*
- **ANDSEC-21** Do not use `androidx.security:security-crypto` (`EncryptedSharedPreferences`, `EncryptedFile`, `MasterKey`; all deprecated since 1.1.0): generate the key with `KeyGenerator` on the `AndroidKeyStore` provider and encrypt the DataStore or file contents with it. *(check: structure test NoSecurityCrypto)*
- **ANDSEC-11** Backup rules exclude tokens and keys, and `allowBackup` is an explicit decision: `dataExtractionRules` (Android 12+) with both `<cloud-backup>` and `<device-transfer>`, and `fullBackupContent` too when minSdk is below 31. *(check: lint DataExtractionRules, FullBackupContent)*
- **ANDSEC-12** No secrets in source, resources or `BuildConfig`; signing keys never enter the repository. *(check: lint PackagedPrivateKey, SecretInSource, known forms only)*
- **ANDSEC-23** `(policy)` A secret (password, PIN, passphrase, decrypted text) never enters the saved state: not `rememberSaveable`, `rememberTextFieldState()`, `SavedStateHandle` or a navigation key. It lives in `remember` or, where it must survive a rotation, in the ViewModel, and is cleared after use. *prevents* a password that Android keeps readable outside the app's process

## Web and identity

- **ANDSEC-13** WebView: JavaScript off unless needed, file and content access off, Safe Browsing on, URLs checked against an allow-list. *(check: lint SetJavaScriptEnabled)*
- **ANDSEC-14** If the app signs users in, it does so through Credential Manager (passkeys); the app does not store the password of its own sign-in.
- **ANDSEC-24** A secret that is no account password (the app's own PIN, a passphrase, a recovery code) stays out of autofill: `Modifier.semantics { contentDataType = ContentDataType.None }` on the field, since a secure text field always says `ContentType.Password`. *prevents* a password manager that saves the PIN to a foreign account
- **ANDSEC-15** `(policy)` Use Play Integrity only when the server must trust the client binary.
