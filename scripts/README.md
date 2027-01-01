# scripts: how to test

The test suites of this repo: what each covers and how to run it. `scripts/check` runs them all. [CLAUDE.md](../CLAUDE.md) keeps one command per area and the contracts; a change to a suite changes this file.

## How to test

### Languages

- Elixir: `cd stacks/elixir/checks && mix deps.get && BUENZLI_BIN=<built binary> BUENZLI_BIN_UNVERIFIED=1 mix test --warnings-as-errors && mix format --check-formatted && mix compile --warnings-as-errors && mix credo --strict`.
  - A consumer's gate may run `mix buenzli.credo_baseline --gate` instead: one Credo run with the verdict of `mix credo --strict` followed by `--check`.
- Elixir plugin: `sh stacks/elixir/test/hooks/credo_changed_test.sh`, `sh stacks/elixir/test/refresh_test.sh`, `sh stacks/elixir/test/fresh_app_test.sh`, `bash scripts/test/build-local-test.sh`, `bash scripts/test/plugin-install-test.sh` and `sh stacks/elixir/test/skills/skill_names_test.sh`.
  - `credo_changed_test.sh` builds the plugin folders with `scripts/build-local` (or takes `BUENZLI_BIN`), then a temp fixture project on `stacks/elixir/checks`.
    - It runs `bin/buenzli hook claude post_edit` of the built Claude tree and `bin/buenzli hook codex post_edit` of the built Codex package on an `apply_patch` payload.
    - Needs go or `BUENZLI_BIN`.
  - `refresh_test.sh` runs `buenzli refresh` with the real Mix.
    - Setup: a temp playbook repo from this tree with an older and a newer release tag, temp Mix and umbrella projects that pin the older one and list their rule files as before 0.15, a binary built with `VERSION` without its pre-release part.
    - Cases: success, a second run, an umbrella, a missing release tag.
    - Writes below its temp folder only, beside the Go build cache. Needs elixir/mix and go, and Hex for Credo.
  - `fresh_app_test.sh` goes the documented way in a project that nobody prepared.
    - Projects: a new Phoenix app with `phx.gen.auth` and `phx.gen.live`, and a new umbrella, each adopted by the steps of the adopt skill. In the umbrella each rule file reaches the files it is for.
    - Covered: every generator and what it prints to be done, the generated tests with their placeholders filled in, the project tests of `TEST_SUPPORT.md`, the gate, and a bad edit through the plugin's Credo hook.
    - The texts are read from the documents by `fresh_app.py`.
    - Writes below its temp folder only. Needs elixir/mix, python3, go or `BUENZLI_BIN`, and Hex for the newest `phx_new` and its packages.
  - `build-local-test.sh` tests `scripts/build-local <out>`, which writes `<out>/claude/agent-buenzli/` and `<out>/codex/agent-buenzli/` with the host binary, each with its catalogue so that `claude plugin marketplace add <out>/claude` and `codex plugin marketplace add <out>/codex` work.
    - It runs the built Claude tree through the launcher against golden `digest/claude-project-digest`, the Claude tree and the Codex package for one digest, and the launcher's fail-open cases.
    - Needs go, python3 and git.
  - `plugin-install-test.sh` is a local suite, not in CI: it installs from the built Claude catalogue into a temp `CLAUDE_CONFIG_DIR` with `claude plugin marketplace add`, `install` and `list`, no API key. It skips with a message without the `claude` CLI.
  - `skill_names_test.sh` reads the built Codex package's skills.
- Python: `.venv/bin/python -m pytest -q` (bootstrapped by `scripts/check` from `requirements-dev.txt`; `pytest.ini` puts `harnesses` on the path). The hooks themselves are Go (below); no Python ships in a plugin tree or package. It includes:
  - Texts and docs:
    - `scripts/test/test_md_links.py`: the markdown link test.
    - `scripts/test/test_docs_index.py`: the docs tree test (the files `docs check` does not require).
    - `scripts/test/test_names_grep.py`: the names guard test.
    - `scripts/test/test_docs_pointers.py`: the pointer test (no text points at a frozen per-area CHANGELOG; CONTRIBUTING's test commands equal this file's).
    - `scripts/test/test_readme_stacks.py`: the stack list test (every stack reaches the user-facing lists and descriptions).
    - `scripts/test/test_private_citations.py`: the private-citation guard. Public text never cites a private design or review document; CHANGELOG only above the first released heading. Consumer-delivered text (the rules, modules, skills, `stack.toml` hook texts, Credo check sources and workflow templates) never names a bare `core/…` or `stacks/…` path but links it on GitHub.
  - Rules and skills:
    - `scripts/test/test_android_lint_ids.py`: the Android Lint id test (every Lint id a rule cites as its check is in the list read from Google's index).
    - `scripts/test/test_rule_forms.py`: the rule forms test (corrected rule lines keep their fix, moved and shortened rule lines keep their terms, the pointer file holds no rule, a design file that names SPEC-01 for no screens names SPEC-10).
    - `scripts/test/test_fetch_rules_config.py`: the `fetch-rules` CLI tests.
    - `core/test/skills/test_skill_text.py`: the core skill text test (`docs-migrate`, `spec-upgrade`, `rules-migrate` and `find-faults`: frontmatter, the commands they name, the "Never" lines verbatim, the `buenzli.toml` answers, the setup items naming them).
  - Git hooks:
    - `scripts/test/test_git_env.py`: the git-hook test (the maintainers' scripts work on the repository they name when a git hook starts them).
    - `scripts/test/test_leave_hook_repository.py`: the guard that every shell test and every Elixir `test_helper.exs` drops the variables of a git hook first, so a suite started from a hook works on its temporary repositories. The Go counterpart is in `core/go/guards`.
  - Export:
    - `scripts/test/test_allow_list_shape.py`: the allow-list shape test (area headers in order, globs under their area, denies last).
    - `scripts/test/test_export_covers_ci.py`: the export coverage test (every repo script `ci.yml` or `scripts/check` names is selected by the allow-list, and every tracked file is selected or listed there as private).
    - `scripts/test/test_export_tools_agree.py`: the agreement test (the private-name grammar of `scripts/denylist-scan` and `scripts/export-stage` is the same).
    - `scripts/test/test_held_back.py`: the test of the held-back folder list `scripts/held_back.py`. While the install-source pin is the placeholder, the version check, the name grep, the markdown link test, `scripts/lint-files` and the export scan's dead-link rule skip exactly the 0.4 folders of the kept public catalogue.
  - Toolchain, gate and CI:
    - `scripts/test/test_check_suites.py`: the strict-flag pin.
    - `scripts/test/test_toolchain_pins.py`: the toolchain pin test. It covers:
      - `.tool-versions`, the Mix floor, `ci.yml`, every `setup-go` version of the workflows equal to the `go` pin;
      - the exact ruff and pip-audit pins of `requirements-dev.txt`;
      - the shellcheck and actionlint container rows (tag and digest) and the `psscriptanalyzer` and `rust` rows of `harnesses/toolchains.txt`;
      - the configs `ruff.toml`, `.shellcheckrc` and the PSScriptAnalyzer compatibility targets;
      - the one govulncheck version in `scripts/check` and `ci.yml`.
    - `scripts/test/test_suppression_reasons.py`: the suppression reason guard (every ruff `noqa`, `shellcheck disable` and PowerShell `SuppressMessageAttribute` in the files of `scripts/lint-files` carries `reason:`).
    - `scripts/test/test_ci_covers_check.py`: the CI coverage table (every suite of `scripts/check` is run by `ci.yml` or listed with the reason it is not).
  - Plugins and packages:
    - `scripts/test/test_manifest_schema.py`: the manifest schema test (the committed public `marketplace.json`, a built local catalogue and the Claude `plugin.json` against the documented fields; CI's stand-in for `claude plugin validate`).
    - `harnesses/test/test_fixture_shapes.py`: the hook payload fixture shape test (fixtures in `harnesses/test/fixtures/`).
    - `harnesses/test/test_plugin_src.py`: the plugin source test (the `src/` of a built tree: its file list, the same bytes in both trees, and the binary built from `src/` alone equal to the host build; needs go).
    - `harnesses/test/test_build_lib.py`: the builder test (support module `harnesses/build_support.py`; generated commands call the launcher, `call` values are Go handler names, Codex `dispatch.json` carries `context_limits`).
    - `harnesses/test/test_delivery_table.py`: the delivery table of `rule-delivery.md` against the `stack.toml` files.
    - `harnesses/claude/test/test_build.py`: the Claude build (the plugin and its catalogues built into a temp folder; the public catalogue and the placeholder refusal).
    - `harnesses/codex/test/test_codex_build.py`: the Codex build (the package built into a temp folder: the merged dispatch, registrations, limits, one digest, rebuild refusals, the documented shape of `plugin.json` and `hooks.json`).
- Go (the `buenzli` binary, `core/go/`; toolchain `go` of `.tool-versions`, run with `GOTOOLCHAIN=local`, Go on PATH, e.g. `mise exec -- scripts/check`): `go test -race ./...` and `go test -race -tags goldentest ./core/go/testhooks/ ./core/go/cmd/buenzli/`, `gofmt -l` on the files of `scripts/lint-files go`, `go vet ./...`, `GOOS=windows go vet ./...` and `GOOS=darwin go vet ./...`, `go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...`, `go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...`.
  - Tests: the first command needs cgo; the second runs the goldentest-tagged tests of the hook seams, which the untagged run skips. Both are in the gate suite `go: test` and CI's `go-checks` job. In the gate they run:
    - with `-count=1`, since the golden cases build the binary in a child process that the test cache does not see;
    - with `TMPDIR` reached through a link, which finds a test that compares a path as given with a resolved one before macOS or Windows does;
    - with `core.autocrlf` on in the system's Git config, as Git for Windows has it;
    - without the user's Git config and without an identity, as in CI.
  - Slow Git: the tests with a fake Git once more with each of its starts 700 ms late (`FAKEGIT_SLOW_START`, the gate suite `go: slow Git`, not in CI). A test that gives a program a fixed time to start fails here before it fails on a busy Windows runner.
  - gofmt must print nothing. The gate suite `go: gofmt` also fails on gofmt's exit code and on an empty list; pinned by `scripts/test/test_check_suites.py`.
  - govulncheck is the gate suite `go: govulncheck`, also in CI's `go-checks` job. A reachable vulnerability fails it, and so does a missing network, on purpose: the vulnerability database is online only. The version is pinned by `scripts/test/test_toolchain_pins.py`.
  - Build scripts; test `bash scripts/test/build-binaries-test.sh` (it also pins `buenzli version` == `VERSION`):
    - `scripts/build-binary <out> [goos goarch] [-- extra args]` is the only file holding the release build flags (every other build calls it; `-tags goldentest` is an extra argument).
    - `scripts/build-binaries <outdir>` builds the six targets with `SHA256SUMS` and `sizes.txt`.
    - `scripts/verify-binaries [--parse-only] [--sums FILE] [<folder>]` rebuilds and compares (and checks a folder when given). `--parse-only` only checks the format of the sums file, no rebuild: the check a user can run on a download.
  - The `SHA256SUMS` grammar is defined once in `core/process/public-release.md` ("Release assets and SHA256SUMS"). Every reader is tested against the case table `scripts/test/fixtures/sha256sums/cases.json` (`scripts/test/test_sha256sums_cases.py`, shared Python parser `build_lib.parse_sha256sums`; in the gate suite `scripts: publish-install-source`).
  - Release pipeline (gate suites `scripts: release zip and workflow` and `scripts: publish-install-source`; no Go needed):
    - `scripts/build-release-zip --mtime EPOCH <version> <binaries-dir> <out>`: deterministic zip in the install-source layout.
    - `scripts/publish-install-source <version> <source clone> <install-source clone>`: the install-source commit from the published assets. Tests use `BUENZLI_RELEASE_ASSETS_DIR` as a stand-in for `gh release download`.
    - `.github/workflows/release.yml`.
    - `scripts/release-notes <version>` prints the version's CHANGELOG section plus the verify lines; the draft's notes.
    - Tests: `scripts/test/test_build_release_zip.py`, `scripts/test/test_release_workflow.py`, `scripts/test/test_release_notes.py` and `scripts/test/test_publish_install_source.py`.
  - `scripts/publish-release <version> [--repo OWNER/NAME]` is the only way the owner publishes the release draft.
    - It checks the draft, its six binaries, `SHA256SUMS` and zip, and that immutable releases are on in the repo (a 403 on reading that setting is only a warning), then `gh release edit --draft=false`, then re-reads for `isImmutable`.
    - Exit 0, 1 check failed, 2 usage or `gh` error.
    - Tested with a fake `gh` first on `PATH` by `scripts/test/test_publish_release.py` (gate suite `scripts: publish-release`).
  - `scripts/check` builds the binary once with `scripts/build-binary` into its temp folder (failure = suite `go: build`) and exports `BUENZLI_BIN` and `BUENZLI_BIN_UNVERIFIED=1` (the Elixir suites run the built binary, not a downloaded release).
  - The setup check adds no env var of its own (`BUENZLI_SETUP_CHECK` is the 0.4.0 opt-out).
  - The event tables of `harnesses/hook-events.json` are pinned by `core/go/model` and read by `harnesses/build_lib.py`.
  - The golden cases (`harnesses/test/fixtures/golden/`, format in its README) run inside `go: test` as `harnesses/golden/`. Go mode: it builds the binary with `-tags goldentest` and runs `buenzli hook <harness> <event>`, or `buenzli explain <harness> <event>` for a call with `subcommand: explain`. Among them:
    - `explain/` holds the proof that explain starts no `mix`, makes no mutating Git call and writes no log or file.
    - `oldplugins/` pins the migration silence of `core/go/oldplugins/`: a 0.4 plugin in the install state of the case's `HOME` leaves only the session-start line, and `buenzli explain` reports the decision.
    - `setup_check/` pins the setup check: items per stack and harness, a stack missing from `stacks`, opt-outs, declines through `buenzli setup`, monorepo and umbrella roots, machine items outside a project, hand-copy silence that keeps the core items, a detector error failing open.
    - `spec_phase/` (core) and `flow_reminder/` (Elixir) pin the spec hook and the flow reminder, and their `again-after-*` cases with those of `path_rules/` that a text is sent again after clear and compact.
    - `budget/setup-items-first` pins that the setup text comes first and is cut only at a line break.
    - The cases were proven against 0.4.0 (`a2ef470`) before the Python hooks were removed, and the reference mode went with them.
  - Go packages that run in `go: test` beside them:
    - `core/go/speccheck/`: the checker (SPEC-01, or SPEC-10 in its place with `[spec] ui = false`, and SPEC-02; `--plan`, `--staged`, the hook).
    - `stacks/elixir/hooks/specresolve/` (the Elixir resolver) and `stacks/elixir/hooks/flowreminder/`. The Mix task `mix buenzli.spec_check` is tested in the Elixir suite.
    - `core/go/setup/`, `core/go/plugins/` and `core/go/versions/`: their unit tests hold the quoting, store and range cases.
- Rust (the hooks, setup items and README blocks of `stacks/rust/`): `go test ./stacks/rust/...` is the short run of this stack.
  - `go test -race ./...` runs them too, and there a real-tool test (`TestReal…`) skips when its tool is missing.
  - Two gate suites, also CI's `rust-checks` job, run them with the build tag `rusttools`, where a missing tool or another version than the pin fails and never skips. Both need the toolchain of the `rust` row of `harnesses/toolchains.txt` with Clippy and rustfmt first on `PATH` (`rustup toolchain install <version> --profile minimal --component clippy,rustfmt`); without it they are red and name the missing tool or version.
  - Suite `rust: hooks on the real tools`: `go test -count=1 -tags rusttools -run '^TestReal' ./stacks/rust/...`.
    - Cargo runs offline in a home of its own, with the cargo-deny of the `cargo-deny` row, which `scripts/pinned-cargo-deny` downloads once, checks against its hash and names the folder of.
    - It runs alone, because the hooks have time limits.
  - Suite `rust: ban paths`: `go test -count=1 -tags rusttools -run '^TestBanPaths$' ./stacks/rust/hooks/lintsetup/`.
    - It puts every ban path of `stacks/rust/README.md`, without `allow-invalid`, on the real crates of `stacks/rust/hooks/lintsetup/testdata/bans` and fails on any message of Clippy about `clippy.toml`.
    - It needs the network for the crates (a filled registry cache of Cargo makes it quick) and a C compiler.
  - `scripts/test/test_rust_tool_pin.py` (pytest, stand-in tools, needs go) holds the tagged tests to the pin.
  - `TestRustBlocksAreCompiled` (untagged) fails for a `rust` block of the stack that no real test compiles.
- Android: `bash stacks/android/test/structure_test.sh` compiles the template `stacks/android/templates/StructureTest.kt` with its cases and runs them on JUnit, with the `jdk` image and the `kotlin` version of `harnesses/toolchains.txt`.
  - Needs `podman`, `unzip` and the network once; the downloads are checked against their hashes and kept in `~/.cache/buenzli-kotlin`.
  - The gate suite `android: structure test`, also in CI's `shell-tests` job.

### Docs and rules

- Docs: `buenzli docs check --root .`: this repo's `docs/` in docs format 1 (status lines, both indexes, the category legend, decision numbers, every cited id).
  - The gate suite `docs: check` runs the binary of the build prelude; CI's `go-checks` job runs `go run ./core/go/cmd/buenzli docs check --root .`.
- Own rules: `buenzli fetch-rules --check`: this repo's generated `.claude/rules/` and `glob-table.json` against the `ref` of `buenzli.toml`.
  - The gate suite `rules: fetch-rules check` runs the binary of the build prelude; CI's `go-checks` job runs `go run ./core/go/cmd/buenzli fetch-rules --check`.
  - Needs the network once per ref; a copy without `buenzli.toml` skips it.
- Rule delivery for other stacks: `sh scripts/test/fetch-rules-test.sh` and the `fetch-rules` pytest file are CLI drivers.
  - `FETCH_RULES` names the program under test (an executable taking fetch-rules' arguments). Unset, they use `BUENZLI_BIN` or build the binary and wrap it as `exec <binary> fetch-rules "$@"` (`scripts/test/fetch_rules_program.py`).
  - `scripts/check` and CI run the shell driver against the binary (the 3 `Races` cases are Go unit tests in `core/go/fetchrules/`); pytest runs its file against the binary.
  - The validator cases are Go tests in `core/go/fetchrules/`.
- Rule lines: `scripts/check-rule-lines` (the whole tree must pass; it and `scripts/next-rule-id` read the rule files and `core/id-prefixes.txt` through `scripts/rule_files.py`).
  - Tests `sh scripts/test/check-rule-lines-test.sh` and `sh scripts/test/next-rule-id-test.sh`.
  - The next free id of a prefix: `scripts/next-rule-id <PREFIX>`.

### Lint

- Lint file lists: `scripts/lint-files python|sh|bash|powershell|go` is the one list of lintable tracked files; test `sh scripts/test/lint-files-test.sh` (gate suite `scripts: lint-files`).
  - The shebang decides for `.sh` and extensionless files.
  - Left out: `.superpowers/`, `**/fixtures/**` and `**/testdata/**`, every prefix of an optional private exclude file `.lint-files-exclude` and, while the install-source pin is the placeholder, every kept old plugin folder of `scripts/held_back.py`.
  - Tool pins and configs: `ruff.toml`, `.shellcheckrc`, `harnesses/PSScriptAnalyzerSettings.psd1`, `requirements-dev.txt`, `harnesses/toolchains.txt`.
- Python lint: the gate suites `python: ruff` and `python: pip-audit`; CI's `python-tests` job runs both.
  - `python: ruff` runs `ruff check` and `ruff format --check` (config `ruff.toml`) on the files of `scripts/lint-files python`. The command uses GNU `xargs -d`, Linux only like the gate and CI's job.
  - A failing or empty lister fails the suite; pinned by `scripts/test/test_check_suites.py`.
  - An ignore is per line, `# noqa: <rule>  # reason: ...`.
  - `python: pip-audit` runs `.venv/bin/pip-audit -r requirements-dev.txt --strict` (needs the network).
- Shell lint: the gate suite `shell: shellcheck` runs the shellcheck image pinned in `harnesses/toolchains.txt` (config `.shellcheckrc`) through `podman run --security-opt label=disable` on `scripts/lint-files sh` with `-s sh` and on `scripts/lint-files bash` with `-s bash`.
  - A missing `podman`, a failing or an empty list fails the suite; pinned by `scripts/test/test_check_suites.py`.
  - An ignore is per line, `# shellcheck disable=SCxxxx # reason: ...`.
  - CI's `shell-tests` job runs the same command.
- PowerShell lint: the gate suite `powershell: PSScriptAnalyzer` runs `scripts/lint-powershell.ps1` on `scripts/lint-files powershell`.
  - It saves PSScriptAnalyzer at the `psscriptanalyzer` pin of `harnesses/toolchains.txt` into a temp module folder and runs `Invoke-ScriptAnalyzer -Settings harnesses/PSScriptAnalyzerSettings.psd1 -Severity Warning, Error, ParseError`. Any record, a failing or an empty list fails the suite; pinned by `scripts/test/test_check_suites.py`.
  - An ignore is a `[Diagnostics.CodeAnalysis.SuppressMessageAttribute('<Rule>', '', Justification = 'reason: ...')]` on the narrowest scope.
  - Without `pwsh` it prints SKIP like the `install.ps1` suite; needs the network.
  - CI's `setup-scripts` job runs the same command on `ubuntu-26.04` and `windows-latest`.
- Workflow lint: `ci: actionlint` in `scripts/check` runs the actionlint image pinned in `harnesses/toolchains.txt` (tag and digest) on `.github/workflows/ci.yml` and `.github/workflows/release.yml` through `podman run`, with the labels of `.github/actionlint.yaml` that this actionlint does not know yet; a missing `podman` fails the suite.

### CI

- CI's `go-windows` job (`windows-latest`: `go vet ./...` and `go test` of every package, in three parallel jobs that share out the packages; no `-race`, golden cases skip themselves there) is the only run of the Windows-tagged code; `test_ci_covers_check.py` pins it.
- In a private repo `go-windows` and `setup-scripts` run only by hand (`gh workflow run ci.yml --ref <branch>`; macOS and Windows minutes are billed at a multiple of Linux minutes), in the public repo on every push; the same test pins that condition.
- Every check step of `ci.yml` runs after a failed one (`!cancelled()`, pinned there too): read all failures of a run (`gh run view <id> --log-failed`), fix them together, run `scripts/check` locally, then push once.
- CI runs `elixir-checks`, `elixir-next` (the Elixir 1.21 pre-release, allowed to fail), `shell-tests` and `python-tests` on the OTP and Elixir of `.tool-versions`.

### Plugins and installers

- Claude plugin: built, not committed (`git ls-files harnesses/claude` lists no generated file): `harnesses/claude/build <out>` (inputs: `core/stack.toml`, `stacks/<stack>/stack.toml`, `harnesses/claude/manifests/agent-buenzli/plugin.json`).
  - The public catalogue `.claude-plugin/marketplace.json` is `harnesses/claude/build --catalogue` from `harnesses/install-source.json` (placeholder pin until the first publish: the writer refuses without `--allow-placeholder`; a test pins that the committed file is its output).
  - Tests: `harnesses/claude/test/test_build.py` and `harnesses/test/test_build_lib.py`, run by pytest.
- Plugins: `claude plugin validate --strict` on a temp `scripts/build-local` output and on `.` (run by `scripts/check`; the `claude` CLI is required for the gate) and `scripts/check-plugin-version`.
  - The version check wants one release version. `VERSION` equals:
    - every tracked `plugin.json` (the manifests);
    - `@version` of `stacks/elixir/checks/mix.exs`;
    - the newest root `CHANGELOG.md` heading;
    - the marker `<!-- checked: v<X.Y.Z> -->` on line 1 of `README.md` (with a final version no README line may call it a candidate).
  - `--stamp` writes the manifests and `@version`, `--release` refuses an unreleased heading and a newest section without `### Upgrading from <previous final>`.
  - Tests: `scripts/test/test_check_plugin_version.py`, run by pytest.
- `bash scripts/test/install-sh-test.sh` tests `setup/install.sh --version X.Y.Z [--repo] [--dir] [--sums FILE] [--require-attestation | --no-attestation]`.
  - The installer is POSIX sh. It downloads the release asset of this host, checks it against the `SHA256SUMS` of the tagged commit read strictly (every case of `cases.json` is exit 2 naming the line) and, with a logged-in `gh`, `gh attestation verify`; exit 0/1/2.
  - The test uses a fake curl, gh and uname on an isolated PATH, no network. shellcheck runs in the gate suite `shell: shellcheck`, not in this test.
- `pwsh -File scripts/test/install-ps1-test.ps1` tests `setup/install.ps1 -Version X.Y.Z [-Repo] [-Dir] [-Sums FILE] [-RequireAttestation | -NoAttestation]`.
  - The installer is the PowerShell 5.1/7 twin of `install.sh`, same semantics, messages and exit codes, default folder `$env:LOCALAPPDATA\Programs\buenzli`.
  - The test uses plain asserts, no Pester, and a fake `gh` first on PATH.
  - Test seam: `BUENZLI_TEST_DOWNLOAD_DIR` (tests only) is a folder standing in for both download URLs and receiving `urls.log`.
  - Every case runs twice, FullLanguage and Constrained Language Mode (the child sets the session's language mode first; the script uses cmdlets only). Among them are:
    - every `cases.json` case;
    - a `SHA256SUMS` with a byte order mark;
    - a TEMP or `-Dir` folder with `[ ]`;
    - a stale `.buenzli.exe.<guid>.old` (`.buenzli.<guid>.old` off Windows).
  - On Windows also the platform cases (`PROCESSOR_ARCHITECTURE`/`PROCESSOR_ARCHITEW6432`) and a smoke subset under `powershell.exe` 5.1 (PSModulePath reset to the 5.1 default). The subset also downloads through a fake `curl.exe` named by the test-only variable `BUENZLI_TEST_CURL` (announced on stderr like the other seam).
  - The lockdown-policy form (`__PSLockdownPolicy=4`) runs only in the maintainers' verify branch.
  - `scripts/check` prints SKIP without `pwsh`.
  - CI job `setup-scripts` runs both installer tests on `ubuntu-26.04`, `macos-26` and `windows-latest` (the shell test uses `shasum` on macOS and keeps `/usr/bin` on its PATH in Git Bash).
- `.venv/bin/python -m pytest -q scripts/test/test_setup_action.py` tests `setup/action.yml`, a composite action with `run:` steps only, used as `<owner>/<repo>/setup@<sha>`. actionlint does not lint it.
  - Static checks: no `uses:`, `shell: bash` everywhere, no `${{` in a `run:` body, the token only in the env of the install step, `VERSION` and `SHA256SUMS` read from the action's own checkout through `GITHUB_ACTION_PATH`, the empty-repository refusal.
  - The `setup-scripts` job also builds a fixture copy under `.fixture/setup-action/` (git-ignored), serves a host build through a fake curl and runs `uses: ./.fixture/setup-action/setup`.
  - The remote `uses:` form is proven only by the mirror run in `core/process/public-release.md`.

### Export and release

- `scripts/test/denylist-scan-test.sh` (the scan's own tests; they need no lists), `scripts/test/export-stage-test.sh` (the export builder) and `scripts/test/public-release-test.sh` (the release run).

### The gate

- `sh scripts/test/check-venv-bootstrap-test.sh` (a broken pytest pin makes `scripts/check` fail, on that run and the next; a changed `requirements-dev.txt` reinstalls into an existing venv: the stamp `.venv/.requirements.sha256` holds the hash of the installed file).
- Toolchain freshness: `scripts/check-freshness [--release] [--confirm-exemption NAME]... [ROOT]` (the gate suite `toolchain: freshness`; not in CI, since it judges by the date; needs the network).
  - It covers every pin of `.tool-versions`, the workflows, `harnesses/toolchains.txt`, `requirements-dev.in`, `scripts/check`, the direct requirements of `go.mod`, the Elixir package's `mix.lock` and the `Cargo.lock` of the Rust ban fixture (both security only).
  - A pin with a known security problem that a newer version fixes is red at once, any other when a newer version has been out for more than 14 days.
  - Lines:
    - `RED`;
    - `EXEMPT`: a dated line of `harnesses/toolchain-exemptions.txt`; it covers a security problem only when its reason names every reported advisory id;
    - `SKIP`: a lookup failed;
    - `NOTE`.
  - Exit 0, 1 red, 2 usage or an unreadable file.
  - With `--release` a failed lookup is red and each exemption needs its `--confirm-exemption`.
  - The sources per kind of pin are in the module doc of `scripts/freshness.py`; tests `scripts/test/test_freshness.py` (no network), run by pytest.
- `scripts/check [--jobs N]` runs every suite above and prints how long each took, up to N at the same time (default 4; `--jobs 1`: one after the other in the order of `SUITES`).
  - `SUITE_GROUPS` in the script names the group of a suite: a group runs in order, groups run beside each other, and a suite without a group runs alone at the end.
  - Give a new suite a group only when you know what it writes: suites that write the same folder share a group, a suite that measures time has none.
  - INT, TERM or HUP ends every suite and what it started (exit 128 + signal).
  - It prints a suite's lines in one piece when the suite ends, the `SKIP`, `EXEMPT` and `NOTE` lines of a passing suite below its `ok` line and ends with `CHECK: <N> passed, <F> failed` and `CHECK finished in <S>s`.
  - Tests `scripts/test/test_check_parallel.py` (stub suites in a copy of the script, `scripts/test/gate_copy.py`), run by pytest.
  - A change that adds, moves or removes a suite updates it and this list in the same commit.
