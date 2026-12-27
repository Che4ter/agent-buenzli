package cargoproj

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/reported"
)

// The texts are the whole stderr of cargo 1.100.1, clippy 0.1.100 and rustup 1.29.4 on Linux, with
// the folders written as /w. Status lines before the error are left out of most of them. cargo 1.101.0
// words the errors of --offline and --locked the same (compared 2026-12-26).
const (
	lockMissing = `error: cannot create the lock file /w/app/Cargo.lock because --locked was passed to prevent this
help: to generate the lock file without accessing the network, remove the --locked flag and use --offline instead.
`
	lockOutdated = `error: cannot update the lock file /w/app/Cargo.lock because --locked was passed to prevent this
help: to generate the lock file without accessing the network, remove the --locked flag and use --offline instead.
`
	notAMember = "error: current package believes it's in a workspace when it's not:\n" +
		"current:   /w/ws/stray/Cargo.toml\n" +
		"workspace: /w/ws/Cargo.toml\n\n" +
		"this may be fixable by adding `stray` to the `workspace.members` array of the manifest located at: /w/ws/Cargo.toml\n" +
		"Alternatively, to keep it out of the workspace, add the package to the `workspace.exclude` array, or add an empty `[workspace]` table to the package's manifest.\n"
	noClippy = "error: no such command: `clippy`\n\n" +
		"help: view all installed commands with `cargo --list`\n" +
		"help: find a package to install `clippy` with `cargo search cargo-clippy`\n"
	noClippyRustup = "error: 'cargo-clippy' is not installed for the toolchain '1.100.1-x86_64-unknown-linux-gnu'.\n" +
		"help: run `rustup component add clippy` to install it\n"
	noRustfmtRustup = "error: 'rustfmt' is not installed for the toolchain '1.100.1-x86_64-unknown-linux-gnu'.\n" +
		"help: run `rustup component add rustfmt` to install it\n"
	noToolchain = "error: toolchain '1.70.0-x86_64-unknown-linux-gnu' is not installed\n" +
		"help: run `rustup toolchain install` to install it\n"
	// A toolchain of `rustup toolchain link`, and one that rust-toolchain.toml names by path.
	noClippyLinked = "error: 'cargo-clippy' is not installed for the custom toolchain 'cust'.\n" + customHelp
	noRustfmtPath  = "error: 'rustfmt' is not installed for the custom toolchain '/w/cust'.\n" + customHelp
	customHelp     = "note: this is a custom toolchain, which cannot use `rustup component add`\n" +
		"help: if you built this toolchain from source, and used `rustup toolchain link`, then you may be able to build the component with `x.py`\n"
	notFetched = "error: failed to download `somecrate v1.0.0 (registry `local`)`\n\n" +
		"Caused by:\n  attempting to make an HTTP request, but --offline was specified\n"
	downloadFailed = " Downloading crates ...\n" +
		"warning: spurious network error (1 try remaining): [7] Could not connect to server (Failed to connect to 127.0.0.1:9 after 0 ms: Could not connect to server)\n" +
		"error: failed to download from `http://127.0.0.1:9/dl/somecrate/1.0.0/download`\n\n" +
		"Caused by:\n  [7] Could not connect to server (Failed to connect to 127.0.0.1:9 after 0 ms: Could not connect to server)\n"
	notInIndex = "error: no matching package named `serde` found\n" +
		"location searched: crates.io index\n" +
		"required by package `nd v0.1.0 (/w/nd)`\n" +
		"note: offline mode (via `--offline`) can sometimes cause surprising resolution failures\n" +
		"help: if this error is too confusing you may wish to retry without `--offline`\n"
	gitNotFetched = "error: failed to get `foo` as a dependency of package `gitdep v0.1.0 (/w/gitdep)`\n\n" +
		"Caused by:\n  failed to load source for dependency `foo`\n\n" +
		"Caused by:\n  unable to update https://example.invalid/foo.git\n\n" +
		"Caused by:\n  can't checkout from 'https://example.invalid/foo.git': you are in the offline mode (--offline)\n"
	offlineNote = "note: offline mode (via `--offline`) can sometimes cause surprising resolution failures\n" +
		"help: if this error is too confusing you may wish to retry without `--offline`\n"
	gitNoRev = "error: failed to get `foo` as a dependency of package `gd v0.1.0 (/w/gd)`\n\n" +
		"Caused by:\n  failed to load source for dependency `foo`\n\n" +
		"Caused by:\n  unable to update file:///w/foo?rev=8641ec6233e6228a2c559bf4fffb93d5096ef7c1\n\n" +
		"Caused by:\n  failed to lookup reference in preexisting repository, and can't check for updates in offline mode (--offline)\n\n" +
		"Caused by:\n  revspec '8641ec6233e6228a2c559bf4fffb93d5096ef7c1' not found; class=Reference (4); code=NotFound (-3)\n"
	versionNotInIndex = "error: failed to select a version for the requirement `foo = \"^2\"`\n" +
		"candidate versions found which didn't match: 1.0.0\n" +
		"location searched: `local` index\n" +
		"required by package `altv v0.1.0 (/w/altv)`\n"
	versionNotInMirror = "error: failed to select a version for the requirement `foo = \"^2\"`\n" +
		"candidate versions found which didn't match: 1.0.0\n" +
		"location searched: `loc` index (which is replacing registry `crates-io`)\n" +
		"required by package `vers v0.1.0 (/w/vers)`\n" +
		"note: perhaps a crate was updated and forgotten to be re-vendored?\n" + offlineNote
	notInVendor = "error: no matching package named `foo` found\n" +
		"location searched: directory source `/w/vend/vendor` (which is replacing registry `crates-io`)\n" +
		"required by package `vend v0.1.0 (/w/vend)`\n" + offlineNote
	versionNotInVendor = "error: failed to select a version for the requirement `foo = \"^2\"`\n" +
		"candidate versions found which didn't match: 1.0.0\n" +
		"location searched: directory source `/w/vend/vendor` (which is replacing registry `crates-io`)\n" +
		"required by package `vend v0.1.0 (/w/vend)`\n" +
		"note: perhaps a crate was updated and forgotten to be re-vendored?\n" + offlineNote
	noLocalPath = "error: no matching package named `nope` found\n" +
		"location searched: /w/gone\n" +
		"required by package `pathm v0.1.0 (/w/pathm)`\n" + offlineNote
	notInGit = "    Updating git repository `file:///w/foo`\n" +
		"error: no matching package named `nope` found\n" +
		"location searched: Git repository file:///w/foo\n" +
		"required by package `gname v0.1.0 (/w/gname)`\n"
	// cargo 1.80.0 (Rust 1.80): a missing and an outdated lock file read the same.
	oldLock = "error: the lock file /w/a/Cargo.lock needs to be updated but --locked was passed to prevent this\n" +
		"If you want to try to generate the lock file without accessing the network, remove the --locked flag and use --offline instead.\n"
	oldOfflineHint = "As a reminder, you're using offline mode (--offline) which can sometimes cause surprising resolution failures, if this error is too confusing you may wish to retry without the offline flag.\n"
	oldNotInIndex  = "error: no matching package named `serde` found\n" +
		"location searched: registry `crates-io`\n" +
		"required by package `a v0.1.0 (/w/a)`\n"
	// Cargo 1.80 to 1.95, when a crate's name differs from the wanted one in "-" and "_" (the form
	// of cargo's source at 1.80.0).
	oldOtherName = "error: no matching package found\n" +
		"searched package name: `serde-json`\n" +
		"perhaps you meant:      serde_json\n" +
		"location searched: registry `crates-io`\n" +
		"required by package `a v0.1.0 (/w/a)`\n"
	quotedManifest = "error: string values must be quoted, expected literal string\n" +
		" --> Cargo.toml:4:5\n  |\n4 | x = is not installed\n  |     ^^^^^^^^^^^^^^^^\n"
	brokenMember = "error: unclosed table, expected `]`\n --> m/Cargo.toml:1:9\n  |\n1 | [package\n  |         ^\n" +
		"error: failed to load manifest for workspace member `/w/bm/m`\n" +
		"referenced by workspace at `/w/bm/Cargo.toml`\n"
	namelessMember = "error: failed to load manifest for workspace member `/w/bm2/m`\n" +
		"referenced by workspace at `/w/bm2/Cargo.toml`\n\n" +
		"Caused by:\n  failed to parse manifest at `/w/bm2/m/Cargo.toml`\n\n" +
		"Caused by:\n  missing field `package.name`\n"
	lockGarbage = "error: failed to parse lock file at: /w/lk/Cargo.lock\n\n" +
		"Caused by:\n  TOML parse error at line 1, column 9\n    |\n  1 | garbage [\n    |         ^\n  key with no value, expected `=`\n"
	lockTooNew = "error: failed to parse lock file at: /w/lk2/Cargo.lock\n\n" +
		"Caused by:\n  lock file version `99` was found, but this version of Cargo does not understand this lock file, perhaps Cargo needs to be updated?\n"
	badManifest = "error: unclosed table, expected `]`\n --> Cargo.toml:1:9\n  |\n1 | [package\n  |         ^\n"
	// What a build script printed is quoted below the error; it is not cargo's text.
	buildScript = "   Compiling bs v0.1.0 (/w/bs)\n" +
		"error: failed to run custom build command for `bs v0.1.0 (/w/bs)`\n\n" +
		"Caused by:\n  process didn't exit successfully: `/w/bs/target/debug/build/bs/0109/out/build_script_build` (exit status: 1)\n" +
		"  --- stderr\n  libfoo is not installed\n"
	buildScriptStdout = "error: failed to run custom build command for `bs v0.1.0 (/w/bs)`\n\n" +
		"Caused by:\n  process didn't exit successfully: `/w/bs/out/build_script_build` (exit status: 1)\n" +
		"  --- stdout\n  failed to download the model\n"
	// A build script's cargo::warning, then an error of a later step.
	scriptWarning = "   Compiling bs v0.1.0 (/w/bs)\n" +
		"warning: bs@0.1.0: libfoo is not installed\n" +
		"error: could not compile `bs` (lib) due to 1 previous error\n"
)

// scriptError is the stderr of a build script that printed cargo::error=<text>.
func scriptError(text string) string {
	return "   Compiling cerr v0.1.0 (/w/cerr)\n" +
		"error: cerr@0.1.0: " + text + "\n" +
		"error: build script logged errors\n"
}

func TestClassify(t *testing.T) {
	cases := []struct {
		name   string
		stderr string
		want   Reason
		line   string
	}{
		{"lock missing", lockMissing, LockMissing, "error: cannot create the lock file /w/app/Cargo.lock because --locked was passed to prevent this"},
		{"lock outdated", lockOutdated, LockOutdated, "error: cannot update the lock file /w/app/Cargo.lock because --locked was passed to prevent this"},
		// The two constructed rows: a text of an earlier row wins over one of the download row.
		{"lock missing before offline", gitNotFetched + lockMissing, LockMissing, "error: failed to get `foo` as a dependency of package `gitdep v0.1.0 (/w/gitdep)` Caused by: can't checkout from 'https://example.invalid/foo.git': you are in the offline mode (--offline)"},
		{"lock outdated before offline", gitNotFetched + lockOutdated, LockOutdated, "error: failed to get `foo` as a dependency of package `gitdep v0.1.0 (/w/gitdep)` Caused by: can't checkout from 'https://example.invalid/foo.git': you are in the offline mode (--offline)"},
		{"not a member", notAMember, NotAMember, "error: current package believes it's in a workspace when it's not:"},
		{"no cargo-deny", strings.ReplaceAll(noClippy, "clippy", "deny"), DenyMissing, "error: no such command: `deny`"},
		{"no clippy", noClippy, ClippyMissing, "error: no such command: `clippy`"},
		{"no clippy, rustup", noClippyRustup, ClippyMissing, "error: 'cargo-clippy' is not installed for the toolchain '1.100.1-x86_64-unknown-linux-gnu'."},
		{"no rustfmt, rustup", noRustfmtRustup, RustfmtMissing, "error: 'rustfmt' is not installed for the toolchain '1.100.1-x86_64-unknown-linux-gnu'."},
		{"no toolchain", noToolchain, ToolchainMissing, "error: toolchain '1.70.0-x86_64-unknown-linux-gnu' is not installed"},
		{"crate not downloaded", notFetched, NotDownloaded, "error: failed to download `somecrate v1.0.0 (registry `local`)` Caused by: attempting to make an HTTP request, but --offline was specified"},
		{"download failed", downloadFailed, NotDownloaded, "error: failed to download from `http://127.0.0.1:9/dl/somecrate/1.0.0/download` Caused by: [7] Could not connect to server (Failed to connect to 127.0.0.1:9 after 0 ms: Could not connect to server)"},
		{"not in the offline index", notInIndex, NotDownloaded, "error: no matching package named `serde` found"},
		{"git dependency", gitNotFetched, NotDownloaded, "error: failed to get `foo` as a dependency of package `gitdep v0.1.0 (/w/gitdep)` Caused by: can't checkout from 'https://example.invalid/foo.git': you are in the offline mode (--offline)"},
		{"no such package without --offline", "error: no matching package named `serde` found\nlocation searched: crates.io index\n", Unknown, "error: no matching package named `serde` found"},
		// Constructed: only the offline mode text of a git dependency counts, not any mention of the flag.
		{"another error that mentions --offline", "error: boom\nnote: --offline was passed\n", Unknown, "error: boom"},
		{"another name in the offline index, older cargo", oldOtherName + oldOfflineHint, NotDownloaded, "error: no matching package found"},
		{"another name in the index, older cargo online", oldOtherName, Unknown, "error: no matching package found"},
		{"lock file, older cargo", oldLock, LockOutdated, "error: the lock file /w/a/Cargo.lock needs to be updated but --locked was passed to prevent this"},
		{"not in the offline index, older cargo", oldNotInIndex + oldOfflineHint, NotDownloaded, "error: no matching package named `serde` found"},
		{"not in the index, older cargo online", oldNotInIndex, Unknown, "error: no matching package named `serde` found"},
		{"broken manifest", badManifest, Unknown, "error: unclosed table, expected `]` --> Cargo.toml:1:9"},
		{"build script output", buildScript, Unknown, "error: failed to run custom build command for `bs v0.1.0 (/w/bs)` Caused by: process didn't exit successfully: `/w/bs/target/debug/build/bs/0109/out/build_script_build` (exit status: 1)"},
		{"build script stdout", buildScriptStdout, Unknown, "error: failed to run custom build command for `bs v0.1.0 (/w/bs)` Caused by: process didn't exit successfully: `/w/bs/out/build_script_build` (exit status: 1)"},
		{"no clippy, linked toolchain", noClippyLinked, ClippyMissing, "error: 'cargo-clippy' is not installed for the custom toolchain 'cust'."},
		{"no rustfmt, toolchain by path", noRustfmtPath, RustfmtMissing, "error: 'rustfmt' is not installed for the custom toolchain '/w/cust'."},
		{"git dependency without the revision", gitNoRev, NotDownloaded, "error: failed to get `foo` as a dependency of package `gd v0.1.0 (/w/gd)` Caused by: revspec '8641ec6233e6228a2c559bf4fffb93d5096ef7c1' not found; class=Reference (4); code=NotFound (-3)"},
		{"version not in the offline index", versionNotInIndex + offlineNote, NotDownloaded, "error: failed to select a version for the requirement `foo = \"^2\"`"},
		{"version not in the offline mirror", versionNotInMirror, NotDownloaded, "error: failed to select a version for the requirement `foo = \"^2\"`"},
		{"version not in the index, online", versionNotInIndex, Unknown, "error: failed to select a version for the requirement `foo = \"^2\"`"},
		{"not in the vendor folder", notInVendor, Unknown, "error: no matching package named `foo` found"},
		{"version not in the vendor folder", versionNotInVendor, Unknown, "error: failed to select a version for the requirement `foo = \"^2\"`"},
		{"no package at the path", noLocalPath, Unknown, "error: no matching package named `nope` found"},
		{"no package in the git repository", notInGit, Unknown, "error: no matching package named `nope` found"},
		{"a manifest line that cargo quotes", quotedManifest, Unknown, "error: string values must be quoted, expected literal string --> Cargo.toml:4:5"},
		{"broken member manifest", brokenMember, Unknown, "error: unclosed table, expected `]` --> m/Cargo.toml:1:9"},
		{"member manifest without a name", namelessMember, Unknown, "error: failed to load manifest for workspace member `/w/bm2/m` Caused by: missing field `package.name`"},
		{"lock file that does not parse", lockGarbage, Unknown, "error: failed to parse lock file at: /w/lk/Cargo.lock Caused by: TOML parse error at line 1, column 9"},
		{"lock file of a newer cargo", lockTooNew, Unknown, "error: failed to parse lock file at: /w/lk2/Cargo.lock Caused by: lock file version `99` was found, but this version of Cargo does not understand this lock file, perhaps Cargo needs to be updated?"},
		// Constructed rows, up to the end of the list.
		{"an error after quoted output", buildScript + "error: failed to download `x`\n", NotDownloaded, "error: failed to run custom build command for `bs v0.1.0 (/w/bs)` Caused by: process didn't exit successfully: `/w/bs/target/debug/build/bs/0109/out/build_script_build` (exit status: 1)"},
		{"an error line that holds warning:", "error: failed to download `x`: warning: y\n", NotDownloaded, "error: failed to download `x`: warning: y"},
		{"an indented error line first", "  error: indented\nerror: real\n", Unknown, "error: real"},
		{"rustfmt in another message", "error: 'rustfmt' was not found\n", Unknown, "error: 'rustfmt' was not found"},
		{"not installed without is", "error: the target was not installed\n", Unknown, "error: the target was not installed"},
		{"a long line and its context", "error: " + strings.Repeat("a", 300) + "\n --> Cargo.toml:1:9\n", Unknown, "error: " + strings.Repeat("a", 173) + "… --> Cargo.toml:1:9"},
		{"a warning with a place after an error", "error: boom\nwarning: w\n  --> build.rs:1:1\n", Unknown, "error: boom"},
		{"quoted output with an empty line", "error: boom\n  --- stderr\n  a\n\n  libfoo is not installed\n", Unknown, "error: boom"},
		{"a place and a cause", "error: x\n --> a.rs:1:1\n\nCaused by:\n  y\n", Unknown, "error: x --> a.rs:1:1"},
		{"status lines only", "   Compiling a v0.1.0 (/w/a)\n    Checking b v0.1.0 (/w/b)\n     Locking 1 package\n", Unknown, ""},
		{"a warning only", "warning: unused manifest key: x\n  |\n  = note: y\n    z\n", Unknown, ""},
		{"a line after status and warning", "   Compiling a v0.1.0 (/w/a)\nwarning: w\nSegmentation fault (core dumped)\n", Unknown, "Segmentation fault (core dumped)"},
		{"build script warning", scriptWarning, Unknown, "error: could not compile `bs` (lib) due to 1 previous error"},
		// cargo::error= of a build script: cargo passes it on unindented, so it is not matched, and it
		// holds the cause.
		{"an error of a build script", scriptError("libfoo is not installed"), Unknown, "error: cerr@0.1.0: libfoo is not installed"},
		{"an error of a build script that reads like a download", scriptError("failed to download the model"), Unknown, "error: cerr@0.1.0: failed to download the model"},
		{"CRLF line ends", "error: x\r\n\r\nCaused by:\r\n  y is not installed\r\n", ToolchainMissing, "error: x Caused by: y is not installed"},
		{"a warning with a help line", "warning: w\nhelp: h\n", Unknown, ""},
		{"a warning block with an empty line", "warning: w\n  a\n\n  b\n", Unknown, ""},
		{"an empty line after Caused by:", "error: x\n\nCaused by:\n\n  y\n", Unknown, "error: x"},
		{"two places", "error: x\n --> a.rs:2:1\n --> a.rs:1:1\n", Unknown, "error: x --> a.rs:2:1"},
		{"two places for one line", "error: x\n --> b.rs:1:1\nerror: x\n --> a.rs:1:1\n", Unknown, "error: x --> a.rs:1:1"},
		{"two places for one line, the other order", "error: x\n --> a.rs:1:1\nerror: x\n --> b.rs:1:1\n", Unknown, "error: x --> a.rs:1:1"},
		// The limits count characters, not bytes.
		{"a long place with ü", "error: " + strings.Repeat("ü", 100) + "\n --> " + strings.Repeat("ü", 100) + "\n", Unknown, "error: " + strings.Repeat("ü", 100) + " --> " + strings.Repeat("ü", 87) + "…"},
		// Lines that are no status line, one for each part of its form.
		{"no status line: short", "   Compiling\n", Unknown, "Compiling"},
		{"no status line: not indented", "Segmentation fault\n", Unknown, "Segmentation fault"},
		{"no status line: no space after twelve columns", "   Compilingx y\n", Unknown, "Compilingx y"},
		{"no status line: no verb", "             x\n", Unknown, "x"},
		{"no status line: a lower-case verb", "   compiling a\n", Unknown, "compiling a"},
		{"no status line: a digit", "           1 x\n", Unknown, "1 x"},
		{"no status line: several words", "  Not a verb x\n", Unknown, "Not a verb x"},
		{"a note only", "note: n\n", Unknown, "note: n"},
		{"a note of a warning", "warning: w\nnote: n\n", Unknown, ""},
		{"a cause without an error", "Caused by:\n  y\n", Unknown, "Caused by:"},
		{"progress before the error", "    Checking app v0.1.0 (/w/app)\nerror: boom\nerror: later\n", Unknown, "error: boom"},
		{"no error line", "\n  thread 'main' panicked\nmore\n", Unknown, "thread 'main' panicked"},
		{"killed by a signal", "", Unknown, ""},
		{"blank", " \n\n", Unknown, ""},
		{"control characters", "error: a\x1b[31m\tb\u202ec\r\n", Unknown, "error: a [31m b c"},
		// Constructed: what is indented is not cargo's text.
		{"an indented note", "error: boom\n  note: libfoo is not installed\n", Unknown, "error: boom"},
		{"an indented place searched", "error: no matching package named `x` found\n  location searched: crates.io index\nnote: --offline\n", Unknown, "error: no matching package named `x` found"},
		{"a build script's line, quoted", "error: boom\n  --- stderr\n  error: a@1.0.0: x\n", Unknown, "error: boom"},
		{"an error of cargo's with an @", "error: failed to download `a@1.0.0`: y\n", NotDownloaded, "error: failed to download `a@1.0.0`: y"},
		{"a long error and a long place", "error: " + strings.Repeat("a", 300) + "\n --> " + strings.Repeat("b", 100) + "\n", Unknown,
			"error: " + strings.Repeat("a", 131) + "… --> " + strings.Repeat("b", 55) + "…"},
		{"long line", "error: " + strings.Repeat("ü", 300), Unknown, "error: " + strings.Repeat("ü", 192) + "…"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, line := Classify(tc.stderr)
			if got != tc.want || line != tc.line {
				t.Errorf("Classify(%q) = %q, %q, want %q, %q", tc.stderr, got, line, tc.want, tc.line)
			}
		})
	}
}

// Cargo builds in parallel: two failing build scripts come in either order, each with its own
// thread number. The whole stderr of one run, with the folders written as /w.
func TestClassifyOneStateOneLine(t *testing.T) {
	failed := func(name, thread string) string {
		return "error: failed to run custom build command for `" + name + " v0.1.0 (/w/two/" + name + ")`\n\n" +
			"Caused by:\n  process didn't exit successfully: `/w/two/target/debug/build/" + name + "/818d/out/build_script_build` (exit status: 101)\n" +
			"  --- stderr\n  first\n\n  error: from the script\n\n  thread 'main' (" + thread + ") panicked at " + name + "/build.rs:3:5:\n  x\n" +
			"  note: run with `RUST_BACKTRACE=1` environment variable to display a backtrace\n"
	}
	const status, between = "   Compiling a v0.1.0 (/w/two/a)\n   Compiling b v0.1.0 (/w/two/b)\n", "warning: build failed, waiting for other jobs to finish...\n"
	_, one := Classify(status + failed("a", "1367817") + between + failed("b", "1367819"))
	_, other := Classify(status + failed("b", "1367901") + between + failed("a", "1367902"))
	if one != other || !strings.Contains(one, "for `a v0.1.0") {
		t.Errorf("Classify = %q and %q, want the line of a twice", one, other)
	}
}

// Two members of one workspace with a wrong edition differ in the path only, which is part of the
// error line: the cause below it may not take its room.
func TestClassifyLongMemberPaths(t *testing.T) {
	member := func(name string) string {
		dir := "/w/ws/crates/services/customer-notification-gateway-adapters/" + name
		return "error: failed to load manifest for workspace member `" + dir + "`\n" +
			"referenced by workspace at `/w/ws/Cargo.toml`\n\n" +
			"Caused by:\n  failed to parse manifest at `" + dir + "/Cargo.toml`\n\n" +
			"Caused by:\n  failed to parse the `edition` key\n\n" +
			"Caused by:\n  this version of Cargo is older than the `2042` edition, and only supports `2015`, `2018`, `2021`, and `2024` editions.\n"
	}
	root := t.TempDir()
	var keys []reported.Key
	for _, name := range []string{"email", "sms"} {
		_, line := Classify(member(name))
		if !strings.Contains(line, "/"+name+"` Caused by: this version of Cargo") {
			t.Errorf("Classify(member %s) line = %q, want the member and the cause", name, line)
		}
		keys = append(keys, NoticeKey(root, Unknown, line))
	}
	if keys[0] == keys[1] {
		t.Errorf("both keys are %+v", keys[0])
	}
}

// A panic has no error line and a new thread number at every run.
func TestNoticeKeyWithoutThreadNumbers(t *testing.T) {
	_, one := Classify("thread 'main' (1100943) panicked at src/x.rs:1:1:\nboom\n")
	_, other := Classify("thread 'main' (7) panicked at src/x.rs:1:1:\nboom\n")
	root := t.TempDir()
	a, b := NoticeKey(root, Unknown, one), NoticeKey(root, Unknown, other)
	if want := "not checked: unknown: thread 'main' panicked at src/x.rs:1:1:"; a != b || a.Message != want {
		t.Errorf("NoticeKey = %q and %q, want %q twice", a.Message, b.Message, want)
	}
}

func TestOneLine(t *testing.T) {
	cases := []struct {
		name, in string
		limit    int
		want     string
	}{
		{"as it is", "a b/ü.rs", 20, "a b/ü.rs"},
		{"at the limit", "abcde", 5, "abcde"},
		{"over the limit", "abcdef", 5, "abcd…"},
		{"line breaks and controls", " a\nb\r\x00c\u2028d\u200be ", 20, "a b  c d e"},
		{"not UTF-8", "a\xff\xfeb", 20, "a\ufffdb"},
		{"no room", "abc", 0, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := OneLine(tc.in, tc.limit); got != tc.want {
				t.Errorf("OneLine(%q, %d) = %q, want %q", tc.in, tc.limit, got, tc.want)
			}
		})
	}
}

func TestNoticeKeySharedByHooks(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "ws")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(root, link); err != nil {
		t.Skip("no symbolic links:", err)
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	want := reported.Key{File: real, Message: "not checked: lock_missing"}
	if got := NoticeKey(root, LockMissing, ""); got != want {
		t.Errorf("NoticeKey(root) = %+v, want %+v", got, want)
	}
	if got := NoticeKey(link, LockMissing, ""); got != want {
		t.Errorf("NoticeKey(link) = %+v, want %+v", got, want)
	}
	differ := []struct {
		name string
		a, b reported.Key
	}{
		{"another reason", NoticeKey(root, LockMissing, ""), NoticeKey(root, LockOutdated, "")},
		{"another error line", NoticeKey(root, Unknown, "error: a"), NoticeKey(root, Unknown, "error: b")},
		{"two stray packages", NoticeKey(root, NotAMember, "a"), NoticeKey(root, NotAMember, "b")},
	}
	for _, tc := range differ {
		t.Run(tc.name, func(t *testing.T) {
			if tc.a == tc.b {
				t.Errorf("both keys are %+v", tc.a)
			}
		})
	}
	if got, want := NoticeKey(root, Unknown, "error: a\nb").Message, "not checked: unknown: error: a b"; got != want {
		t.Errorf("NoticeKey(two lines).Message = %q, want %q", got, want)
	}
}

// A workspace folder that package.workspace names may be missing or be a file.
func TestNoticeKeyWithoutAFolder(t *testing.T) {
	base := t.TempDir()
	file := filepath.Join(base, "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	sep := string(filepath.Separator)
	for _, tc := range []struct{ name, root, want string }{
		{"missing", base + sep + "gone" + sep + "." + sep + "ws", filepath.Join(base, "gone", "ws")},
		{"below a file", file + sep + "ws" + sep, filepath.Join(file, "ws")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := reported.Key{File: tc.want, Message: "not checked: unknown"}
			if got := NoticeKey(tc.root, Unknown, ""); got != want {
				t.Errorf("NoticeKey(%q) = %+v, want %+v", tc.root, got, want)
			}
		})
	}
}

func TestNoticeTexts(t *testing.T) {
	const start, end = "Rust check skipped in crates/app: ", ", then the checks resume."
	cases := []struct {
		r            Reason
		detail, want string
	}{
		{CargoMissing, "", "cargo is not on PATH. Put cargo on PATH"},
		{RustfmtMissing, "", "rustfmt is not installed. Run rustup component add rustfmt, or install the system's rustfmt package (a custom toolchain needs its own)"},
		{DenyMissing, "", "cargo-deny is not installed. Run cargo install --locked cargo-deny, or put its release binary on PATH"},
		{ClippyMissing, "", "Clippy is not installed. Run rustup component add clippy, or install the system's clippy package (a custom toolchain needs its own)"},
		{ToolchainMissing, "", "the toolchain rust-toolchain.toml names is not installed (the hooks never download). Run rustup toolchain install"},
		{NotAMember, "tools/gen/Cargo.toml", "tools/gen/Cargo.toml is below a workspace that does not list it. Add its folder to members or exclude of that workspace"},
		{LockMissing, "", "Cargo.lock is missing. Run cargo generate-lockfile"},
		{LockOutdated, "", "Cargo.lock does not match the manifests. Run cargo check and commit Cargo.lock"},
		{NotDownloaded, "", "a dependency is not downloaded (the hooks never download). Run cargo fetch and commit Cargo.lock if it changed"},
		{EditionUnknown, "Cargo.toml", "the edition could not be read from Cargo.toml. Fix that file or set edition in it"},
		{Unknown, "error: unclosed table, expected `]`", "error: unclosed table, expected `]`. Run the command there to see the whole error"},
		{Unknown, "error: it's not:", "error: it's not. Run the command there to see the whole error"},
		{Unknown, "error: no.", "error: no. Run the command there to see the whole error"},
		{Unknown, "", "the command failed without an error line. Run the command there to see the whole error"},
	}
	for _, tc := range cases {
		t.Run(string(tc.r)+" "+tc.detail, func(t *testing.T) {
			if got, want := Notice("crates/app", tc.r, tc.detail), start+tc.want+end; got != want {
				t.Errorf("Notice(%q, %q) = %q, want %q", tc.r, tc.detail, got, want)
			}
		})
	}
	const syntax = start + "rustfmt cannot parse src/a b.rs as edition 2021. Fix the syntax error, or edition in Cargo.toml" + end
	if got := SyntaxNotice("crates/app", "src/a b.rs", "2021"); got != syntax {
		t.Errorf("SyntaxNotice = %q, want %q", got, syntax)
	}
	for _, r := range []Reason{SyntaxError, DoesNotCompile, DeniedLint, DependencyNotBuilt} {
		if got := Notice("crates/app", r, "app"); got != "" {
			t.Errorf("Notice(%q) = %q, want none", r, got)
		}
	}
}

func TestNoticeBoundsOutsideText(t *testing.T) {
	long := "a\n\x1b" + strings.Repeat("x", 5000)
	for _, got := range []string{Notice(long, NotAMember, long), Notice(long, EditionUnknown, long), Notice(long, Unknown, long), SyntaxNotice(long, long, long)} {
		if n := utf8.RuneCountInString(got); n > 700 || strings.ContainsFunc(got, unicode.IsControl) {
			t.Errorf("a notice of long texts is %d characters: %q", n, got)
		}
	}
}

func TestWhere(t *testing.T) {
	top := t.TempDir()
	base := filepath.Join(top, "p")
	below := filepath.Join(base, "crates", "app")
	odd := filepath.Join(base, "a\nb")
	for _, d := range []string{below, odd} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Skip("cannot make the folder:", err)
		}
	}
	cases := []struct{ name, base, root, want string }{
		{"the base", base, base, "the project root"},
		{"below", base, below, "crates/app"},
		{"above", base, top, top},
		{"beside", below, odd, filepath.Join(base, "a b")},
		{"no base", "", base, base},
		{"a line break below", base, odd, "a b"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Where(tc.base, tc.root); got != tc.want {
				t.Errorf("Where(%q, %q) = %q, want %q", tc.base, tc.root, got, tc.want)
			}
		})
	}
}
