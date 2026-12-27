# modules

Opt-in rule files. A project lists the modules it takes and copies those into `.claude/rules/` like the stack's `rules/` files, renamed to `android-<file>.md` (procedure: `../rules/README.md`). Each file opens with a **Use when** paragraph: read it to decide. Ids come from the stack's prefixes like in `rules/`; a module mixes them by subject (a test rule is `KTTEST-`). House overlays live in the project.

| File | Loads on (`paths:`) | Take when |
|---|---|---|
| `background-work.md` | `**/work/**`, `**/sync/**`, `**/service/**`, `**/*Worker*.kt`, `**/*Service.kt`, `**/AndroidManifest.xml` | the app syncs, uploads, or runs foreground services or WorkManager workers |
| `di-manual.md` | `**/di/**`, `**/navigation/**`, `**/*Container.kt`, `**/*Application.kt`, `**/*Activity.kt`, `**/*EntryProvider*.kt`, `**/*Worker*.kt` | the project chose manual DI (constructor injection plus hand-written containers; criteria: ../README.md, "Choosing dependency injection"); ANDARCH-13, ANDARCH-14 and ANDARCH-15 (in [`architecture.md`](../rules/architecture.md)) hold with Hilt, Metro or Koin too |
| `kmp.md` | `**/src/commonMain/**`, `**/src/*Main/**`, `**/src/commonTest/**`, `**/{model,domain}/src/main/**/*.kt`, `**/build.gradle.kts` | some modules are Kotlin Multiplatform, or pure-Kotlin modules are meant to become KMP later |
| `navigation3.md` | `**/navigation/**`, `**/*EntryProvider*.kt`, `**/*Route.kt`, `**/*NavKey*.kt` | the app navigates with `androidx.navigation3` (`NavDisplay`, `NavKey`, `entryProvider`) |
| `room.md` | `**/database/**`, `**/data/**/db/**`, `**/schemas/**`, `**/*Dao*.kt`, `**/*Entity.kt`, `**/*Database*.kt`, `**/*Migration*.kt` | the app persists with Room 3 (`androidx.room3`, KSP, `SQLiteDriver`) |
| `screenshots-roborazzi.md` | `**/*Screenshot*.kt`, `**/screenshots/**`, `**/src/test/**/ui/**` | the project records and verifies Compose screenshots with Roborazzi on Robolectric |
| `sensitive-screens.md` | `**/src/{main,*Main}/**/{auth,login,lock,unlock,vault}/**/*.kt`, `**/*{Pin,Password,Passphrase,Lock,Unlock,Recovery}{Screen,Route,Dialog,Sheet,ViewModel}.kt`, `**/*{Biometric,Keystore,KeyStore,Clipboard}*.kt`, `**/*Activity.kt`, `**/AndroidManifest.xml` | the app shows or asks for secrets (passwords, PINs, recovery codes, decrypted text) beyond a sign-in through Credential Manager |
| `sensors-position.md` | `**/*{Sensor,Position,Location,Compass,Wifi}*.kt` | the app reads motion or position sensors, scans Wi-Fi or shows where somebody is |
