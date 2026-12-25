---
paths:
  - "**/src/**/*.rs"
  - "**/Cargo.toml"
---
<!-- stacks/rust/modules/library.md · loads on every Rust file below src/ and on manifests (opt-in) · rules for every Rust file: rust-code.md · dependencies and features: rust-dependencies.md -->

# Libraries

**Use when:** a crate of the project is a library that other code builds on: a published crate, or an internal one with more than one user. Skip it where no crate has callers but the program it belongs to. The lines on releases, `rust-version` and package metadata are for published crates.

- **RS-27** Every public type implements `Debug` and derives each std trait that fits its meaning (`Clone`, `PartialEq`, `Eq`, `Hash`, `Default`); `Copy` only when the type will stay `Copy`. *(check: rustc missing_debug_implementations)*
- **RS-28** A library reports through `log` or `tracing`, never with `println!` or `eprintln!`, and never installs a logger or subscriber; only a binary does. *(check: clippy print_stdout, print_stderr, first half)*
- **RS-29** A public enum that may gain variants and an all-public struct that may gain fields carry `#[non_exhaustive]` when they are first made public; types used only inside the workspace do not.
- **RS-30** A type of another crate stands in a public signature, field, bound, error variant or `impl From` only by a recorded decision; a library used by more than one crate has no `anyhow::Error` there.
- **RS-31** Before a release run `cargo semver-checks`, then check by hand what it cannot see: changed field or parameter types, generics, lifetimes, subsets of features. *(check: cargo-semver-checks)*
- **RS-32** No public signature shows `Arc<Mutex<T>>`, `Rc<RefCell<T>>` or another lock or cell; the type hides it and offers methods.
- **RS-33** Every type in a public signature can be named by callers through exactly one path: the module that defines a re-exported item is private or `pub(crate)`. *(planned check: rustc unnameable_types)*
- **RS-34** Re-export items one by one (`pub use foo::{A, B}`), never `pub use foo::*`, and none of third-party crates (crates of the same workspace are fine).
- **RS-35** A public trait that callers are not meant to implement is sealed (a supertrait in a private module), and its docs say so.
- **RS-36** Remove or rename a public item in two steps: `#[deprecated(note = "…")]` first, the removal in a major release. A renamed item keeps its old name as a forwarding function or a `pub type`, not as a `pub use`: there the attribute warns nobody.
- **RS-37** An optional dependency is enabled as `dep:name` from a named feature; then the dependency can change later, while removing the feature is a breaking change.
- **RS-38** A test asserts that the main public types, the error types and the futures of async entry points are `Send`: `fn assert_send<T: Send>(_: &T) {}`, called with `&entry()` for a future. *(test: it compiles)*
- **RS-39** A library keeps no `static` or thread-local state that correctness depends on: two linked versions of the crate get two copies. Such state is a field of a value the caller owns; a pure cache is fine.
- **RS-40** Every `pub` item has a doc comment, and `lib.rs` opens with `//!` docs that say what the crate is for, show one example and list its features; a published crate sets `#![warn(missing_docs)]`. *(check: rustc missing_docs, published crates)*
- **RS-41** A `pub fn` that returns `Result` has an `# Errors` section, and one whose caller can cause a panic has `# Panics`; a published crate sets `#![warn(clippy::missing_errors_doc)]`. *(check: clippy missing_errors_doc, published crates)*
- **RS-42** A published library verifies its `rust-version` in CI (`cargo hack check --rust-version --workspace --all-targets --ignore-private`) and raises it only in a minor release named in the changelog. *(check: cargo-hack)*
- **RS-43** A published crate sets `description`, `license`, `repository`, `keywords` and `categories`; before a release read `cargo package --list` and run `cargo publish --dry-run`. *(check: clippy cargo_common_metadata, published crates)*
- **RS-44** Main entry points have a doc example that runs under `cargo test --doc` and uses `?` with hidden `# ` lines; a block that must not run or must fail is `no_run`, `compile_fail`, `should_panic` or `ignore (reason)`. *(check: cargo test --doc)*
