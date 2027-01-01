# stacks/rust (Rust)

Support for agent-written Rust: lint profile, rule files by kind of file, five modules, three advisory hooks and two setup items. Status: **early**: the rules rest on research and public sources, not yet on use in a project. There is no `checks/` package: the checks the rules name are rustc, Clippy, rustfmt, cargo and cargo-deny, or planned ones.

| Folder | What |
|---|---|
| `rules/` | path-scoped rule files (`paths:` frontmatter) and `digest.md`, always loaded; the file table with every file's globs is in [rules/README.md](rules/README.md) |
| `modules/` | opt-in rule files, each with a **Use when** paragraph (libraries, command-line tools, async code, HTTP clients, desktop programs, iced interfaces): [modules/README.md](modules/README.md) |
| `hooks/` | Go packages of the Rust hooks and setup items: [hooks/README.md](hooks/README.md) |

Changes are recorded in the root [CHANGELOG.md](../../CHANGELOG.md) under `### rust`.

## Ids and budget

- **Rule ids** (their prefixes: [rules/README.md](rules/README.md) and [modules/README.md](modules/README.md)) have two or three digits, are gap-free per prefix and permanent: a retired id is marked retired and never reused. File shape and rule-line grammar: [core/templates/rule-file-template.md](../../core/templates/rule-file-template.md).
- **Rule budget:** an edit of a source file below `src/` other than its tests (`tests.rs`, `tests/`), with no module, should load at most 24,000 characters (digest, core rules and the four files `code`, `api`, `errors`, `security`, which hold 28 rules). Measured on 2026-12-31 with the generated files (`go run ./scripts/ruleload -playbook rust src/lib.rs crates/app/src/main.rs crates/app/tests/it.rs Cargo.toml src/tests.rs`), in code points, with no module and with every module: `src/lib.rs` 23,998 (2 left: the next rule for every source file needs a shorter one first; a test holds the budget) and 33,570; the unit test file `src/tests.rs`, which the budget does not cover, 29,346 and 38,918; `crates/app/src/main.rs` 23,998 and 41,503; `crates/app/tests/it.rs` 13,558 either way; `Cargo.toml` 13,358 and 17,914.
- **What a module costs:** a module adds its whole file to every edit it matches, so with a module an edit of a source file below `src/` other than its tests (`tests.rs`, `tests/`) can pass the 24,000 characters. Claude Code loads the files by their globs. On Codex the plugin's hook sends at most 24,000 characters: whole files, `core-structure.md` first, then the project's own, then by name; from the first file that does not fit, the rest are only named. On an edit of such a source file, `rust-security.md` comes last by name, so it is dropped first. With `async` or `library` it is the one file only named on every such edit, with `http-client` on a client file (`src/http/client.rs`); `cli` alone drops nothing, with a few dozen characters to spare on `src/main.rs`: a longer line in a file of that edit drops `rust-security.md` there too. With every module `rust-library.md` is only named too, and on a binary or client file a third file: `rust-errors.md` (`src/main.rs`, where `rust-gui-iced.md` is a fourth) or `rust-http-client.md` (`src/http/client.rs`). A unit test file below `src/` also loads `rust-testing.md` and `core-time-tests.md`: on `src/parser/tests.rs` Codex only names `rust-testing.md`, also with no module, besides the files a module drops. The digest is not part of these 24,000 characters: it arrives at session start.
- **Globs:** a path tells apart a source file, a file of a test or bench target and a manifest, not the layers of a program. What a path cannot select is a module.

## Lint profile

Every default Clippy group is on, `pedantic` is on as a group, and a named list of `restriction` and `nursery` lints comes on top. A lint is off only by name, with the reason beside it. The gate fails on warnings.

**Which table.** Cargo lets no member override an inherited table, so each table is complete.

- **Table 1, library:** every target of the workspace is a library.
- **Table 2, binary:** the workspace has at least one binary. Each library target in it then gets the rest of table 1 by one line, below. A service takes table 2 and one line in its crate root, below.

An example is no binary here: with table 1, one that prints has `#[expect(clippy::print_stdout, reason = "…")]` on its `main`. A bench needs none: its test lines (below) cover it.

**Where it goes.** A single package takes a table as it is, at the end of `Cargo.toml`. A workspace writes `[workspace.lints.rust]` and `[workspace.lints.clippy]` in the root `Cargo.toml`, and every member has:

```toml
[lints]
workspace = true
```

### Table 1: library

```toml
[lints.rust]
unsafe_code = "deny"                     # not forbid: a test may need a reasoned expect (set_var)
unreachable_pub = "warn"                 # what nobody outside can reach is not marked pub
missing_debug_implementations = "warn"   # a caller cannot add Debug to your type
# missing_docs: not set, too often wrong; a published crate turns it on in lib.rs

[lints.clippy]
correctness = { level = "deny", priority = -1 }
suspicious = { level = "warn", priority = -1 }
style = { level = "warn", priority = -1 }
complexity = { level = "warn", priority = -1 }
perf = { level = "warn", priority = -1 }
pedantic = { level = "warn", priority = -1 }  # holds too_many_lines, threshold in clippy.toml
# cargo_common_metadata: a published crate turns it on in lib.rs

# restriction and nursery lints, on by name
unwrap_used = "warn"                     # needs allow-unwrap-types in clippy.toml
expect_used = "warn"                     # an expect on outside data reads like an invariant and panics
let_underscore_must_use = "warn"         # a dropped result hides a failure; off in tests by attribute
unused_result_ok = "warn"                # as let_underscore_must_use
allow_attributes = "warn"                # an expect fails when it is no longer needed, an allow does not
allow_attributes_without_reason = "warn" # a suppression says why
undocumented_unsafe_blocks = "warn"      # an unsafe block says why it is sound
use_self = "warn"                        # one name for the type inside its impl
redundant_clone = "warn"                 # a clone nobody needs
dbg_macro = "warn"                       # debug output never ships
todo = "warn"                            # unfinished code never ships
print_stdout = "warn"                    # output belongs to the caller
print_stderr = "warn"                    # output belongs to the caller
exit = "warn"                            # ending the process belongs to the caller
# Not set, a review rule instead (too often wrong): indexing_slicing, string_slice, map_err_ignore,
# assertions_on_result_states. Not set, too little to judge it by: cfg_not_test.

# pedantic lints, off by name
cast_possible_truncation = "allow"       # bounded values and intended truncation; a parser module turns it on
cast_possible_wrap = "allow"             # arithmetic whose range is known
cast_precision_loss = "allow"            # values for display
cast_sign_loss = "allow"                 # values clamped or checked before
default_trait_access = "allow"           # wrong on a typed let and in struct fields
doc_markdown = "allow"                   # product names; backticks print in a parser's --help
enum_glob_use = "allow"                  # a function-local glob for a match is fine
explicit_into_iter_loop = "allow"        # taste
explicit_iter_loop = "allow"             # taste
float_cmp = "allow"                      # a stored value compared with itself is exact
format_push_string = "allow"             # its fix, write! into a String, returns a Result that cannot fail
if_not_else = "allow"                    # taste
ignored_unit_patterns = "allow"          # unit values in closure parameters
implicit_hasher = "allow"                # asks for a type parameter that no caller uses
items_after_statements = "allow"         # local helpers stand next to their use
large_stack_arrays = "allow"             # also reports a constant behind a reference, which is static memory
map_unwrap_or = "allow"                  # the suggested map_or_else puts the default first
match_same_arms = "allow"                # arms kept apart on purpose
match_wildcard_for_single_variants = "allow" # std enums and unreachable arms
missing_errors_doc = "allow"             # pass-through functions; a published crate turns it on
missing_panics_doc = "allow"             # internal invariants
must_use_candidate = "allow"             # getters, constructors and calls made for their effect
needless_for_each = "allow"              # taste
needless_pass_by_value = "allow"         # values moved in on purpose
needless_raw_string_hashes = "allow"     # harmless
range_plus_one = "allow"                 # the + 1 often says what is counted
redundant_closure_for_method_calls = "allow" # the path form reads worse
redundant_else = "allow"                 # taste
ref_as_ptr = "allow"                     # pointer identity in tests
semicolon_if_nothing_returned = "allow"  # delegation in the last line, taste
similar_names = "allow"                  # different words that are both clear
single_match_else = "allow"              # taste
struct_excessive_bools = "allow"         # flag and configuration structs
unnecessary_wraps = "allow"              # cfg twins and fixed signatures
unreadable_literal = "allow"             # timestamps
used_underscore_binding = "allow"        # a binding used only under a cfg
wildcard_imports = "allow"               # module splits inside a crate
```

### Table 2: binary

```toml
[lints.rust]
unsafe_code = "deny"                     # not forbid: a test may need a reasoned expect (set_var)
# unreachable_pub, missing_debug_implementations: not set, a binary has no API boundary
# missing_docs: not set, too often wrong

[lints.clippy]
correctness = { level = "deny", priority = -1 }
suspicious = { level = "warn", priority = -1 }
style = { level = "warn", priority = -1 }
complexity = { level = "warn", priority = -1 }
perf = { level = "warn", priority = -1 }
pedantic = { level = "warn", priority = -1 }  # holds too_many_lines, threshold in clippy.toml

# restriction and nursery lints, on by name
unwrap_used = "warn"                     # needs allow-unwrap-types in clippy.toml
expect_used = "warn"                     # an expect on outside data reads like an invariant and panics
let_underscore_must_use = "warn"         # a dropped result hides a failure; off in tests by attribute
unused_result_ok = "warn"                # as let_underscore_must_use
allow_attributes = "warn"                # an expect fails when it is no longer needed, an allow does not
allow_attributes_without_reason = "warn" # a suppression says why
undocumented_unsafe_blocks = "warn"      # an unsafe block says why it is sound
use_self = "warn"                        # one name for the type inside its impl
redundant_clone = "warn"                 # a clone nobody needs
dbg_macro = "warn"                       # debug output never ships
todo = "warn"                            # unfinished code never ships
# print_stdout, print_stderr, exit: not set, printing and exiting are a binary's job
# Not set, a review rule instead (too often wrong): indexing_slicing, string_slice, map_err_ignore,
# assertions_on_result_states. Not set, too little to judge it by: cfg_not_test.

# pedantic lints, off by name
cast_possible_truncation = "allow"       # bounded values and intended truncation; a parser module turns it on
cast_possible_wrap = "allow"             # arithmetic whose range is known
cast_precision_loss = "allow"            # values for display
cast_sign_loss = "allow"                 # values clamped or checked before
default_trait_access = "allow"           # wrong on a typed let and in struct fields
doc_markdown = "allow"                   # product names; backticks print in a parser's --help
enum_glob_use = "allow"                  # a function-local glob for a match is fine
explicit_into_iter_loop = "allow"        # taste
explicit_iter_loop = "allow"             # taste
float_cmp = "allow"                      # a stored value compared with itself is exact
format_push_string = "allow"             # its fix, write! into a String, returns a Result that cannot fail
if_not_else = "allow"                    # taste
ignored_unit_patterns = "allow"          # unit values in closure parameters
implicit_hasher = "allow"                # asks for a type parameter that no caller uses
items_after_statements = "allow"         # local helpers stand next to their use
large_stack_arrays = "allow"             # also reports a constant behind a reference, which is static memory
map_unwrap_or = "allow"                  # the suggested map_or_else puts the default first
match_same_arms = "allow"                # arms kept apart on purpose
match_wildcard_for_single_variants = "allow" # std enums and unreachable arms
missing_errors_doc = "allow"             # pass-through functions; a published crate turns it on
missing_panics_doc = "allow"             # internal invariants
must_use_candidate = "allow"             # getters, constructors and calls made for their effect
needless_for_each = "allow"              # taste
needless_pass_by_value = "allow"         # values moved in on purpose
needless_raw_string_hashes = "allow"     # harmless
range_plus_one = "allow"                 # the + 1 often says what is counted
redundant_closure_for_method_calls = "allow" # the path form reads worse
redundant_else = "allow"                 # taste
ref_as_ptr = "allow"                     # pointer identity in tests
semicolon_if_nothing_returned = "allow"  # delegation in the last line, taste
similar_names = "allow"                  # different words that are both clear
single_match_else = "allow"              # taste
struct_excessive_bools = "allow"         # flag and configuration structs
unnecessary_wraps = "allow"              # cfg twins and fixed signatures
unreadable_literal = "allow"             # timestamps
used_underscore_binding = "allow"        # a binding used only under a cfg
wildcard_imports = "allow"               # module splits inside a crate
```

### clippy.toml

One file at the workspace root, for both tables. Clippy reads the first file it finds and merges nothing: a member's own `clippy.toml` replaces this one, so it must repeat every key here.

```toml
allow-unwrap-in-tests = true
allow-expect-in-tests = true
allow-dbg-in-tests = true
allow-print-in-tests = true
allow-indexing-slicing-in-tests = true   # a unit test beside a parser may index
# Needed, not optional: without it unwrap_used reports every lock and thread join.
allow-unwrap-types = ["std::sync::LockResult", "std::thread::Result"]
too-many-lines-threshold = 150
# Only when no crate of the workspace has callers outside it: a published crate leaves this line out.
avoid-breaking-exported-api = false
```

- A project whose `too-many-lines-threshold` is stricter keeps its number.
- With `avoid-breaking-exported-api = false`, `trivially_copy_pass_by_ref` also reports a public method that serde's `skip_serializing_if` calls by reference: keep the signature, under `#[expect(clippy::trivially_copy_pass_by_ref, reason = "…")]`.

## Lines at the top of a crate

These are inner attributes: they stand first in the named file and reach that crate only. After copying them run `cargo fmt`, else the gate's first command fails.

### A library beside a binary

With table 2, each library target starts `src/lib.rs` with this line, which gives it the five lints that only table 1 has. It also serves the `lib.rs` of a package that has a `main.rs`: `[lints]` belongs to a package, not to a target. `clippy::exit` says nothing inside a method (an `impl` block or a trait): a review looks there.

```rust
#![warn(unreachable_pub, missing_debug_implementations, clippy::print_stdout, clippy::print_stderr, clippy::exit)]
```

### A service

A service logs, it does not print. Its crate root (`main.rs`, `src/bin/<name>.rs`) starts with:

```rust
#![warn(clippy::print_stdout, clippy::print_stderr)]
```

### A published crate

Its `lib.rs` starts with this line. The first two lints ask for docs on every public item and for `# Errors` sections. The third asks for the package metadata (`description`, `license`, `repository`, `keywords`, `categories`); it says nothing for a package with `publish = false`.

```rust
#![warn(missing_docs, clippy::missing_errors_doc, clippy::cargo_common_metadata)]
```

### A module that parses outside data

Its file starts with:

```rust
#![cfg_attr(not(test), warn(clippy::indexing_slicing, clippy::cast_possible_truncation))]
```

The test build stays silent, since test data is full of casts with known bounds. The build without tests still reports the code.

### No unsafe

A crate root without a named reason for `unsafe` starts with:

```rust
#![forbid(unsafe_code)]
```

### Tests

Each crate root below `tests/` or `benches/` (`x.rs` or `x/main.rs`) starts with both lines. The crate root (`lib.rs`, `main.rs`) starts with the second one, for its unit tests.

```rust
#![cfg(test)]
#![cfg_attr(test, allow(clippy::let_underscore_must_use, clippy::unused_result_ok, reason = "tests drop values on purpose"))]
```

Why both lines:

- The `allow-*-in-tests` keys of `clippy.toml` reach `#[test]` functions and `#[cfg(test)]` items. In the files below `tests/` and `benches/` of a workspace member they do not reach a helper function outside them. `#![cfg(test)]` makes the whole file test code.
- `let_underscore_must_use` and `unused_result_ok` have no key. Only the attribute switches them off.

## Bans per module

A module's rules name items that `clippy.toml` can ban. Copy the blocks of what the project takes into the one root `clippy.toml`. TOML takes a key once: put the entries of all blocks into one `disallowed-methods` array and one `await-holding-invalid-types` array. Each entry is the full path of one item and a reason; a wildcard or a module path bans nothing.

A ban for a crate that the project does not use does nothing and says nothing, so a misspelled crate name is silent too. A path that names no function of a crate that is there gets the warning `does not refer to a reachable function`, also where a feature is off. So an entry for an item behind a feature has `allow-invalid = true`, which silences a misspelled path as well: copy the blocks as they are.

A ban applies in tests too. A test that must call a banned item does so under its own `#[expect(clippy::disallowed_methods, reason = "…")]`.

A ban for a job with one owner (one module reads the clock, one saves files) needs a second half: Clippy accepts the same `#[expect]` in any other module. This test names the owners; it goes into `tests/` of every crate that must keep to the ban.

```rust
//! Each ban of `clippy.toml` is lifted by its owners only.
use std::{fs, path::Path};

/// What lifts a ban: the lints themselves, their group and all of Clippy.
const LIFTS: [&str; 3] = ["clippy::disallowed_", "clippy::style", "clippy::all"];
/// The files that may lift a ban, sorted.
const OWNERS: [&str; 1] = ["src/clock.rs"];

fn lifts(dir: &Path, found: &mut Vec<String>) {
    for entry in fs::read_dir(dir).expect("a readable source folder") {
        let path = entry.expect("a readable entry").path();
        if path.is_dir() {
            lifts(&path, found);
        } else if path.extension().is_some_and(|e| e == "rs")
            && let source = fs::read_to_string(&path).expect("UTF-8 source")
            && LIFTS.iter().any(|lint| source.contains(lint))
        {
            found.push(path.to_string_lossy().replace('\\', "/"));
        }
    }
}

#[test]
fn only_owners_lift_a_ban() {
    let mut found = Vec::new();
    lifts(Path::new("src"), &mut found);
    found.sort();
    assert_eq!(found, OWNERS, "a file outside the owners lifts a ban of clippy.toml");
}
```

- The test reads `src/`, so a file with a unit test that lifts a ban stands in the list too, or the test moves to `tests/`.
- An owner may lift every ban, not only its own: Clippy's lint does not say which item is meant. The `reason` of the `#[expect]` does; read it when the list grows.

### Long-running programs and libraries

For RS-23. A short-lived command may leave it out.

```toml
disallowed-methods = [
  { path = "std::mem::forget", reason = "the value is never dropped: end its scope or keep it" },
  { path = "std::boxed::Box::leak", reason = "memory that is never freed: use a static or a LazyLock" },
]
```

### Module `async`

```toml
disallowed-methods = [
  { path = "tokio::sync::mpsc::unbounded_channel", reason = "a channel has a capacity" },
]
await-holding-invalid-types = [
  { path = "tracing::span::Entered", reason = "use #[instrument] or .instrument(span)" },
  { path = "tracing::span::EnteredSpan", reason = "use #[instrument] or .instrument(span)" },
]
```

The ban of `unbounded_channel` holds in tests too: Clippy has no key that lifts `disallowed_methods` there. A test module that needs the same channel as the program takes one `#[expect(clippy::disallowed_methods, reason = "…")]`.

### Module `http-client`

`reqwest::Client::default` cannot be banned: an entry for it gets the warning above and reports no call, so a review looks for it.

```toml
disallowed-methods = [
  { path = "reqwest::get", reason = "no timeout: use a client from Client::builder()" },
  { path = "reqwest::Client::new", reason = "no timeout: use Client::builder()" },
  { path = "reqwest::blocking::get", reason = "use a client from Client::builder()", allow-invalid = true },
  { path = "reqwest::blocking::Client::new", reason = "use Client::builder() and set the timeouts", allow-invalid = true },
  { path = "reqwest::Response::bytes", reason = "no size limit: read with chunk()" },
  { path = "reqwest::Response::text", reason = "no size limit: read with chunk()" },
  { path = "reqwest::Response::text_with_charset", reason = "no size limit: read with chunk()", allow-invalid = true },
  { path = "reqwest::Response::json", reason = "no size limit: read with chunk()", allow-invalid = true },
  { path = "reqwest::blocking::Response::bytes", reason = "no size limit: read with take()", allow-invalid = true },
  { path = "reqwest::blocking::Response::text", reason = "no size limit: read with take()", allow-invalid = true },
  { path = "reqwest::blocking::Response::text_with_charset", reason = "no size limit: read with take()", allow-invalid = true },
  { path = "reqwest::blocking::Response::json", reason = "no size limit: read with take()", allow-invalid = true },
  { path = "reqwest::blocking::Response::copy_to", reason = "no size limit: read with take()", allow-invalid = true },
  { path = "reqwest::ClientBuilder::tls_danger_accept_invalid_certs", reason = "never accept invalid certificates", allow-invalid = true },
  { path = "reqwest::ClientBuilder::tls_danger_accept_invalid_hostnames", reason = "never accept invalid certificates", allow-invalid = true },
  { path = "reqwest::ClientBuilder::danger_accept_invalid_certs", reason = "never accept invalid certificates", allow-invalid = true },
  { path = "reqwest::ClientBuilder::danger_accept_invalid_hostnames", reason = "never accept invalid certificates", allow-invalid = true },
  { path = "reqwest::blocking::ClientBuilder::tls_danger_accept_invalid_certs", reason = "never accept invalid certificates", allow-invalid = true },
  { path = "reqwest::blocking::ClientBuilder::tls_danger_accept_invalid_hostnames", reason = "never accept invalid certificates", allow-invalid = true },
  { path = "reqwest::blocking::ClientBuilder::danger_accept_invalid_certs", reason = "never accept invalid certificates", allow-invalid = true },
  { path = "reqwest::blocking::ClientBuilder::danger_accept_invalid_hostnames", reason = "never accept invalid certificates", allow-invalid = true },
  { path = "rustls::ClientConfig::dangerous", reason = "never replace the certificate check" },
  { path = "rustls::ConfigBuilder::dangerous", reason = "never replace the certificate check" },
]
```

### deny.toml

For RS-62, `deny.toml` bans the native TLS crates ([cargo-deny, bans](https://embarkstudios.github.io/cargo-deny/checks/bans/cfg.html)). `check licenses` fails unless the accepted licences are listed there:

```toml
[bans]
deny = [
  { crate = "openssl-sys", reason = "TLS through rustls only" },
  { crate = "native-tls", reason = "TLS through rustls only" },
]

[licenses]
allow = ["MIT", "Apache-2.0"]
private = { ignore = true }             # own crates with publish = false need no licence
```

A dependency under another licence fails the check, which names it: add it after deciding (reqwest alone needs more than these two). A crate of your own that can be published needs `license` in its `Cargo.toml`.

## Suppressing a lint

Take the first form that fits. `expect` warns when its lint no longer fires, so it cannot go stale; a reason is always written.

1. `#[expect(<lint>, reason = "…")]` on the narrowest item.
2. The lint fires only in some builds and a `cfg` names them: `#[cfg_attr(<cfg>, expect(<lint>, reason = "…"))]`.
3. No `cfg` names the builds (it depends on a toolchain or a dependency version): `#[expect(clippy::allow_attributes, reason = "…")]` directly above `#[allow(<lint>, reason = "…")]`.
4. `#[allow(<lint>, reason = "…")]` alone only in generated code and in code a macro emits.
5. An inner `#![allow(…)]` for a whole crate or file only for the two test lints above. No lint reports another one; a review does.

An invariant is an `expect("why it cannot fail")` under form 1 with `clippy::expect_used`.

```rust
//! The forms.

/// Form 1: an invariant.
#[expect(clippy::expect_used, reason = "the text is a literal digit")]
pub fn one() -> u8 {
    "1".parse().expect("a literal digit")
}

// Form 2: only the tests call this function.
#[cfg_attr(not(test), expect(dead_code, reason = "only the tests call it"))]
fn helper() -> u8 {
    1
}

/// Form 3: some toolchains report this line, others do not.
#[expect(clippy::allow_attributes, reason = "the next lint fires only on some toolchains")]
#[allow(clippy::needless_return, reason = "kept for the older toolchain")]
pub fn three() -> u8 {
    return 3;
}

#[cfg(test)]
mod tests {
    #[test]
    fn helps() {
        assert_eq!(super::helper(), 1);
    }
}
```

## Existing code: the dated block

An existing project gets the same table, plus a block of the lints that have findings, set to `allow` with their count. TOML takes a key once, so a lint that is on by name moves from its line into the block. The block only shrinks: at 0 the line moves back. It stands at the end of the `clippy` table (a rustc lint: of the `rust` table). A lint that an inner line at the top of a crate turns on leaves that line too until its count is 0: the line beats the block.

```toml
# to clean, since <date> (only shrinks)
unwrap_used = "allow"                   # 12 findings
```

To count the findings per lint (with `jq`; a finding in a file that two builds compile counts once per build):

```sh
cargo clippy --workspace --all-targets --keep-going --message-format=json \
  | jq -r 'select(.reason == "compiler-message") | .message.code.code // empty' \
  | sort | uniq -c
```

## The gate

```sh
cargo fmt --check
CARGO_BUILD_WARNINGS=deny cargo clippy --workspace --all-targets
CARGO_BUILD_WARNINGS=deny cargo test --workspace
CARGO_BUILD_WARNINGS=deny cargo doc --workspace --no-deps
```

- `CARGO_BUILD_WARNINGS=deny` needs cargo 1.97. It is not `-- -D warnings`, which misses cargo's own lints.
- Cargo's own lints that RSDEP-07, RSDEP-16 and RSDEP-18 name are on by default with cargo 1.100: no `[workspace.lints.cargo]` table is needed.
- A check that a rule cites counts only when the project runs the tool with that check on.
- A gate must not use `--message-format=json`: Clippy then exits 0 although warnings are denied. With the normal format it exits 101.
- `cargo test --all-targets` and nextest skip doc tests: where one of them runs the tests, add `cargo test --workspace --doc` if the workspace has a library.
- In CI, Clippy, test and doc also take `--locked` (SUPPLY-01).
- With cargo-deny: `cargo deny --offline check bans licenses sources` in the local gate, `cargo deny check advisories` in CI. `cargo deny --offline` needs `cargo fetch` first: it also reads crates of other platforms. In a project with a `deny.toml` the plugin runs the same three checks when a commit changes a manifest, `Cargo.lock` or `deny.toml` ([hooks/README.md](hooks/README.md#rustdeny_commit)).

## Setup items

At the start of a session the setup check may offer the two items below. Each changes files only after a yes. When each is offered and how a no is remembered: [hooks/README.md](hooks/README.md#setup-items).

**`rust.lints_table`.** For a workspace with no lint table at all:

1. Pick the table by the targets: all libraries, table 1; at least one binary, table 2. Ask only whether a binary prints its result or is a service.
2. Write the table into the root `Cargo.toml` (`[lints.*]`, or `[workspace.lints.*]` with `[lints] workspace = true` in every member) and write `clippy.toml` at the workspace root. Leave out `avoid-breaking-exported-api` where a crate has callers outside the workspace. A member's own `clippy.toml` repeats the keys.
3. Add the line of each library beside a binary, the line of a service, the test lines and, with table 1, the `expect` of a printing example. Then run `cargo fmt`.
4. Run Clippy once, move every lint with findings into the dated block (one that an inner line turns on leaves that line too) and show the count per lint.

For a workspace with `[workspace.lints]` and a member that does not inherit it, the project's own table stays: the only change is `[lints] workspace = true` in those members.

**`rust.min_publish_age`** (cargo 1.100 or newer). First check that the manifests do not already ask for a version younger than 3 days. Run this in the folder of each Cargo workspace of the repository, which need not be the Git root. It needs the network and writes nothing but a missing `Cargo.lock`:

```sh
cargo update --dry-run --config 'registry.global-min-publish-age="3 days"'
```

If cargo says that a version `is too new`, name the crate and write nothing. If it fails for another reason, report that error and write nothing. Else write into `.cargo/config.toml` at the Git root, or without Git at the workspace root (where a file `.cargo/config` exists, cargo reads that one instead, so write there):

```toml
[registry]
global-min-publish-age = "3 days"
```

A plain number without a unit is an error. A security fix that must come sooner: `cargo update -p <crate> --precise <version> --config 'resolver.incompatible-publish-age="allow"'`. Cargo then takes the newest version of every other crate it has to change, however young, and marks each young one `published … ago`. Set such a one back with `cargo update -p <other> --precise <older version>`; where that fails, no older version fits.

## rust-analyzer (manual, optional)

Claude Code's plugin `rust-analyzer-lsp` (marketplace `claude-plugins-official`; needs `rustup component add rust-analyzer`) gives the agent compiler diagnostics after an edit. No setup item offers it: its own `cargo check` takes Cargo's build lock, so the agent's `cargo` runs can wait behind it. rust-analyzer's option `cargo.targetDir = true` removes that wait at the price of build artifacts kept twice ([configuration](https://rust-analyzer.github.io/book/configuration.html)).

## Migration

For a project that already has Rust rules. Do it by hand on a branch, before the generated rule files arrive.

**1. Own ids under the same prefixes.** The ids here are permanent and mean something else, so the project's ids give way. The commands below see only an id written in full: of `RSDEP-03, -08, -09` or `RSDESIGN-02 to -05` they rename the first one, and the rest then points to other rules. Find these short forms first and write every id out (a hit such as `RS-01, 20 files` is none):

```sh
git grep -InE '\b(RS|RSERR|RSASYNC|RSTEST|RSDEP|RSSEC|RSDESIGN)-[0-9]{2,3}`?( *(,|/|&|\.\.+|–|to|and|or) *`?-?[0-9]{2,3}|-(RS[A-Z]*-)?[0-9]{2,3})\b'
```

Then list every own id:

```sh
git grep -IohE '(^|[^[:alnum:]_-])(RS|RSERR|RSASYNC|RSTEST|RSDEP|RSSEC|RSDESIGN)-[0-9]{2,3}\b' \
  | grep -oE '(RS|RSERR|RSASYNC|RSTEST|RSDEP|RSSEC|RSDESIGN)-[0-9]{2,3}' | sort -u
```

Decide for each one: the new id with the same content, or an id under a prefix of the project's own that keeps the rule, or "dropped" with the reason.

- "The same content" means that nothing is lost. Compare more than the main sentence: the paths the rule loads for, the name of a check or test of the project, a wider scope ("every write", not "every save"). When your rule is stricter, or the new one covers only a part of it, keep yours under your own prefix.
- Two old ids may get the same new id. A line that cited both then names it twice, and your rule files hold it twice until the `rules-migrate` skill removes your copies.
- The fitting rule may be in an opt-in module, as `RS-57` to `RS-65` are in `http-client` ([modules/README.md](modules/README.md) lists the ids per module). Take the module or keep your rule: without the module, no file in the project explains the id.

Write the pairs to replace into `map.tsv` (old id, tab, new id; no row for a dropped one). First, by hand, rewrite every citation of a dropped id to `DROPPED-<id>` or remove it: its number can be the new id of another rule, and after the passes the two look alike. Then replace in two passes, old to a placeholder and placeholder to new, because an old id can also be a new one (GNU `sed`). Commit before the passes and run them once: a second run can take a new id for an old one and replace it again. To repeat them, go back to that commit first.

```sh
awk -F'\t' '{print "s/(^|[^[:alnum:]_-])" $1 "\\b/\\1@@" NR "@@/g"}' map.tsv > /tmp/pass1.sed
awk -F'\t' '{print "s/@@" NR "@@/" $2 "/g"}' map.tsv > /tmp/pass2.sed
git grep -IlzE '(^|[^[:alnum:]_-])(RS|RSERR|RSASYNC|RSTEST|RSDEP|RSSEC|RSDESIGN)-[0-9]{2,3}\b' -- . ':!map.tsv' \
  | xargs -0 sed -i -E -f /tmp/pass1.sed -f /tmp/pass2.sed
```

This changes tracked text files only (`-I` leaves binary files alone). An id after a hyphen is left alone, as in `ACME-RS-03`. Check with `git grep -I '@@[0-9]'` that no placeholder is left. Then read the dated documents (old specs, plans, reviews) where an id stands beside a file name: the passes change the id, not the name of the rule file, which may have moved or gone.

**2. `#[expect]` left from another profile.** The compiler does not report them: `expect` turns its lint on for that item, so it stays fulfilled when the table switches the lint off. Find every lint that the new table leaves off:

```sh
git grep -nwE 'cast_possible_truncation|cast_possible_wrap|cast_precision_loss|cast_sign_loss|default_trait_access|doc_markdown|enum_glob_use|explicit_into_iter_loop|explicit_iter_loop|float_cmp|format_push_string|if_not_else|ignored_unit_patterns|implicit_hasher|items_after_statements|large_stack_arrays|map_unwrap_or|match_same_arms|match_wildcard_for_single_variants|missing_errors_doc|missing_panics_doc|must_use_candidate|needless_for_each|needless_pass_by_value|needless_raw_string_hashes|range_plus_one|redundant_closure_for_method_calls|redundant_else|ref_as_ptr|semicolon_if_nothing_returned|similar_names|single_match_else|struct_excessive_bools|unnecessary_wraps|unreadable_literal|used_underscore_binding|wildcard_imports|indexing_slicing|string_slice|map_err_ignore|assertions_on_result_states|cfg_not_test|missing_docs|cargo_common_metadata' -- '*.rs'
# table 2 only:
git grep -nwE 'clippy::(exit|print_stderr|print_stdout)|missing_debug_implementations|unreachable_pub' -- '*.rs'
```

Remove those `#[expect]` attributes, run Clippy again, and put back only what an inner `#![warn(…)]` turns on.

**3. An existing lint table.** Compare lint by lint. A stricter level of the project stays. The table is not all: compare also the lints your table does not have, the keys of `clippy.toml`, the lines at each crate root (RSTEST-03, RSSEC-06), and the bans of each module you take ([Bans per module](#bans-per-module)). Fixes for new findings can break another platform, for example a log line in place of `drop(f())` where the logging crate is a dependency for Linux only: run Clippy for each target you ship (RSDESIGN-03) before you commit them.

**4. After the generated files are committed.** Read your own rules that stay beside the generated ones on the same subject. Where yours contradicts one on purpose, write the reason into your rule and end it with the id it replaces, `*(replaces TIME-01)*`; otherwise an agent gets two orders and picks one. Then run `buenzli fetch-rules` again and commit what it wrote with your rule: the generated files now say at TIME-01 that yours counts, and `--check` fails without them. `buenzli refresh` names your rule when a later release changes or retires TIME-01.

**5. Your own hooks.** The plugin tells the agent about unformatted lines after an edit and about Clippy findings and cargo-deny errors at `git commit`; it changes no file and blocks nothing ([hooks/README.md](hooks/README.md)). A hook of your own that only reports the same tells the agent each finding twice: remove it. Keep one that formats the file or stops the commit. The plugin's Rust hooks have no switch of their own: only `stacks = []` in `buenzli.toml` turns them off, and with them the hooks and rules of every stack of the project.

## Adopt

1. Pick the opt-in modules from [modules/README.md](modules/README.md). Write `buenzli.toml` at the project root (`repo`, `ref` = the pinned full SHA or a tag, `stacks = ["rust"]`, `[modules] rust = [...]`, optional `[overrides."rust-<file>.md"] paths = [...]` where the layout differs; the format is in [core/process/rule-delivery.md](../../core/process/rule-delivery.md), section 5), or let `buenzli fetch-rules --init --root <project> --stack rust` write a first one. Then run `buenzli fetch-rules --root <project>`. It writes `.claude/rules/rust-<file>.md`, the `core-*` rules and `glob-table.json`; run it with `--check` (same `--root`) in CI. Fallback: the hand copy in [rules/README.md](rules/README.md).
2. Install the plugin `agent-buenzli` ([root README](../../README.md#install)) for the rule-delivery log, the digest injection, the three Rust hooks ([hooks/README.md](hooks/README.md)) and the Rust setup items ([Setup items](#setup-items)).
3. Set the [Lint profile](#lint-profile) and run [the gate](#the-gate) in CI.
4. Verify: start a fresh session, edit one file per role (a source file, a test below `tests/`, `Cargo.toml`), and check with the `instructions-log` hook that each role's rule file loaded ([core/process/rule-delivery.md](../../core/process/rule-delivery.md), section 3).

## Sources per file

The public sources each file rests on. STD, BOOK, CARGO and the Edition Guide are <https://doc.rust-lang.org/std/>, <https://doc.rust-lang.org/book/>, <https://doc.rust-lang.org/cargo/> and <https://doc.rust-lang.org/edition-guide/>; the Reference and the rustc, rustdoc and Clippy books are on the same site. Clippy's lint list is <https://rust-lang.github.io/rust-clippy/stable/>, rustfmt's docs are <https://rust-lang.github.io/rustfmt/>. AG is the [Rust API Guidelines](https://rust-lang.github.io/api-guidelines/), MS [Microsoft's Rust guidelines](https://microsoft.github.io/rust-guidelines/), ANSSI the [ANSSI secure Rust guide](https://anssi-fr.github.io/rust-guide/). A crate's own docs are on `docs.rs`.

| File | Sources |
|---|---|
| `rules/digest.md` | the sources of the files it cites |
| `rules/code.md` | the Reference, BOOK, AG, MS, the Clippy lint list |
| `rules/api.md` | STD, AG, MS, the rustc and rustdoc books, serde |
| `rules/errors.md` | STD, AG, MS, the Clippy lint list, reqwest, tar |
| `rules/security.md` | STD, ANSSI, MS, rand, secrecy, <https://rustsec.org> |
| `rules/testing.md` | STD, BOOK, the Reference, CARGO, the Edition Guide, MS, proptest, insta, tempfile, tracing |
| `rules/dependencies.md` | CARGO, the Edition Guide, the Clippy book, [cargo-deny](https://embarkstudios.github.io/cargo-deny/), nextest, cargo-hack, getrandom, rand, ANSSI, MS |
| `rules/design.md` | CARGO, BOOK, STD, AG, MS, ANSSI, tokio, serde, [TUF](https://theupdateframework.github.io/specification/latest/), cargo-vet |
| `rules/review.md` | STD, CARGO, the Edition Guide, AG, MS, ANSSI, sqlx, cap-std, zip, tar, regex, serde, rand, <https://rustsec.org> |
| `modules/library.md` | AG, MS, CARGO, the rustdoc book, tracing, cargo-semver-checks, cargo-hack |
| `modules/cli.md` | STD, BOOK, CARGO, clap, tokio |
| `modules/async.md` | <https://docs.rs/tokio>, <https://tokio.rs>, tracing, AG, MS |
| `modules/http-client.md` | reqwest, MS |
| `modules/desktop.md` | STD, TUF, self_update, self-replace, tauri-plugin-updater, keyring, auto-launch, directories, interprocess, the XDG specifications (base directory, autostart, desktop entry), Microsoft Learn (Run keys, `CREDENTIALW`, named pipes), Apple Developer (updating Mac software, `SMAppService`, TN2206), the AppImage documentation |
| `modules/gui-iced.md` | [iced](https://github.com/iced-rs/iced) 0.14.0 (source, documentation, examples), the [iced book](https://book.iced.rs/); tried with small programs, ICED-10 read only |

## Exemptions

The tool's own suppression, always with a reason. No `-ok:` comment markers, no blanket `allow`.

| Tool | Form |
|---|---|
| rustc, Clippy | the forms of [Suppressing a lint](#suppressing-a-lint) |
| cargo-deny | an `ignore` entry for an advisory with `id`, `reason` and `expiry` (RSDEP-02) |

## Contributing

Propose a rule or report a problem in an issue, as the root [CONTRIBUTING.md](../../CONTRIBUTING.md) describes; pull requests are not accepted. Project detail stays in the project, never in `rules/`.
