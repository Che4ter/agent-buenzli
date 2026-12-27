---
paths:
  - "**/src/**/*{updater,self_update,autostart,auto_launch,credential,keyring,keychain,single_instance}*.rs"
  - "**/src/**/{updater,self_update,autostart,auto_launch,credential,credentials,keyring,keychain,single_instance}/**/*.rs"
  - "**/src/**/{paths,dirs}.rs"
---
<!-- stacks/rust/modules/desktop.md · loads on source files named after self-update, credentials, autostart and the single instance (opt-in) · secrets and outside data: rust-security.md; downloads: rust-http-client.md -->

# Desktop programs

**Use when:** the project ships a program that people install on their own computer and that updates itself, keeps a login, starts with the session or runs as one instance. The names are those of self_update 1.4, keyring 4.2, auto-launch 0.6 and directories 6. Skip it for servers and for tools that only a package manager installs.

The globs go by file name and miss such code elsewhere, most likely a self-update in `update.rs` or in a crate of its own (`crates/updater/src/lib.rs`). There, list the paths in `buenzli.toml` under `[overrides."rust-desktop.md"]` as `paths = [...]`: the list replaces the globs, so repeat those that still apply.

`(policy)` marks a rule that rests on a project decision, not on an official doc; a project overlay may record a different decision.

## Self-update

- **RS-69** `(policy)` Install an update only after its signature checks out against a public key compiled into the program; a checksum from the release host does not replace it. No key or no signature is an error: `self_update` checks no signature until its feature `signatures` is on and `verifying_keys` is not empty, and only a `.tar.gz` or `.zip` can carry one. *(test: a changed byte, no signature, another key)*
- **RS-70** Install only a version greater than the running one, and read it from signed data: the release list is not signed, and an old release has a valid signature too. `self_update` signs the archive's file name: put the version in it and compare it in `verify_archive`. Tauri's updater: `"requireSignedVersion": true` in `tauri.conf.json`. *(test: an old signed release offered under a higher number is refused)*
- **RS-71** Cap the bytes of an update download, and check the signature before unpacking: `self_update` has no cap until `max_download_size` is set. Tauri's updater has none: download with a limit of your own (RSSEC-01) and give the bytes to `Update::install`, which verifies them. *(test: one byte over)*
- **RS-72** Never write into the installed program: put the complete new one beside it, rename the old one aside, rename the new one into place, and undo that on an error (Windows cannot replace a running `.exe`; `self_replace` does this). On macOS swap the whole `.app`: its signature covers every file in it.
- **RS-73** `(policy)` Keep a copy of the old version until the new one has started once (`self_update` keeps none). The old process releases the lock of RS-82, starts the new one, waits for its sign of life and puts the copy back when none comes. *(test: a new version that exits at once)*
- **RS-74** `(policy)` Update only what your own installer or archive put there, known from a mark set in that build; without the mark show at most a notice. The file to replace is `current_exe()`, read before the swap (on Linux it names the old file afterwards), or `$APPIMAGE` when `current_exe()` lies below `$APPDIR`: a program started from another AppImage inherits both variables.

## Credentials

- **RS-75** `(policy)` Keep a login in the system's credential store. When there is none, say so and keep the secret in memory for this run; never write it to a file unasked.
- **RS-76** Only `keyring::Error::NoEntry` means "not signed in"; any other error (a locked store, no store) is shown and leaves the entry alone. A sign-out whose delete fails with anything but `NoEntry` is not a sign-out. *(test: a store behind a trait of your own that fails)*
- **RS-77** Call the store off the UI thread and outside async tasks: it blocks, on Linux for as long as the unlock prompt is open. Handle `Error::TooLong`: Windows takes 2560 bytes per entry, which is 1280 characters with `set_password` (UTF-16); `set_secret` stores the bytes as they are.

## Autostart

- **RS-78** `(policy)` Autostart is off until the user switches it on, and the setting shows the system's state, not a flag of your own. `is_enabled()` sees the user's "off" on Windows and with `MacOSLaunchMode::SMAppService` (macOS 13); the default macOS mode and Linux only look whether the file exists, so on Linux read `Hidden=true` too. Never call `enable()` at each start: it overwrites the user's "off".
- **RS-79** `(policy)` On Windows register for the current user only, with `WindowsEnableMode::CurrentUser`: the default of `auto-launch` writes for all users when it has the rights.
- **RS-80** Let `auto-launch` 0.6.1 quote the stored command line (not in `LinuxLaunchMode::Systemd`, which quotes nothing), and give it the path from RS-74: the folder an AppImage runs from is gone at the next login. A `Run` value holds at most 260 characters. When the program has moved, write it again only while autostart is on; the uninstaller removes it. *(test: a path with a space and a `%`)*

## Files and instances

- **RS-81** Take the folders for config, data and cache from `directories::ProjectDirs`, never from the program's or the current folder; `None` (no home) is an error to show. What belongs to this computer only goes to `data_local_dir()`, and the cache holds only what the program can make again. Loading and saving: FS-01 to FS-03.
- **RS-82** For one running instance hold `File::try_lock()` (Rust 1.89) on a file in `data_local_dir()`, in a variable that lives until exit, and never delete that file. `WouldBlock` means one is running, any other error does not. The system frees the lock after a crash, which a PID file does not survive. *(test: a second start; a start after a kill)*
- **RS-83** A second start makes its paths absolute against its own current folder before it hands them to the first, over a pipe or a socket file in a folder only this user can open; an abstract Linux socket is open to every user. The first limits the size (RSSEC-01) and treats a link (`myapp://…`) as outside data: any web page can send one.
