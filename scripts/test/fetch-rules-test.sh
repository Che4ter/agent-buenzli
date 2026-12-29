#!/bin/sh
# Tests for `buenzli fetch-rules`. A CLI driver: the program comes from FETCH_RULES, an executable that
# takes fetch-rules' arguments. Unset, this script uses the binary of BUENZLI_BIN (scripts/check builds it),
# else builds one, and writes a wrapper `exec <binary> fetch-rules "$@"` into a temp folder.
# Builds a throwaway git repo as the playbook fixture (names and rules invented for the test) and
# runs the program against it: local checkout (BUENZLI_CHECKOUT), local path, file:// URL, --check,
# overrides, errors. Needs go (GOTOOLCHAIN=local) when FETCH_RULES is unset.
# The GoTree cases copy this checkout's real core/rules and stacks/go/rules into the fixture.
# Env: FETCH_RULES (the program), BUENZLI_BIN (a built binary), FETCH_RULES_VERBOSITY (unittest verbosity, default 1;
# 2 lists every case).
# Usage: scripts/test/fetch-rules-test.sh   Exit 0 when every case passes.
set -eu
# shellcheck source=scripts/test/leave_hook_repository.sh
. "$(dirname "$0")/leave_hook_repository.sh"
here=$(cd "$(dirname "$0")/.." && pwd)
if [ -z "${FETCH_RULES:-}" ]; then
  work=$(mktemp -d "${TMPDIR:-/tmp}/fetch-rules-test.XXXXXX")
  trap 'rm -rf "$work"' EXIT
  bin=${BUENZLI_BIN:-}
  if [ -z "$bin" ] || [ ! -x "$bin" ]; then
    bin="$work/buenzli"
    "$here/build-binary" "$bin"
  fi
  printf '#!/bin/sh\nexec "%s" fetch-rules "$@"\n' "$bin" >"$work/fetch-rules"
  chmod +x "$work/fetch-rules"
  FETCH_RULES="$work/fetch-rules"
fi
export FETCH_RULES
FETCH_RULES_TREE=$(cd "$here/.." && pwd)  # the real core and Go rule files, for the GoTree cases
export FETCH_RULES_TREE
python3 -I - <<'PY'
import json, os, shutil, subprocess, sys, tempfile, unittest

sys.dont_write_bytecode = True  # a test load must not leave __pycache__ in the checkout

SCRIPT = os.environ["FETCH_RULES"]
GENV = {
    "GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.invalid",
    "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.invalid",
    "GIT_CONFIG_GLOBAL": os.devnull, "GIT_CONFIG_SYSTEM": os.devnull,
}

FILES = {
    "core/rules/README.md": """# core/rules

## Globs per stack

| Stack | `core-time.md` | `core-input.md` |
|---|---|---|
| Android | `**/src/main/**/domain/**` | `**/src/main/**/data/**`, `**/src/test/**` (tests too) |
| Go | `internal/**/*.go` | `cmd/**/*.go` |
| Elixir | `lib/my_app/**` | `lib/my_app/**`, `test/**` |

## Other
""",
    "core/rules/core-time.md": '---\npaths:\n  - "lib/my_app/**"\n---\n<!-- core/rules/core-time.md -->\n\n# Time\n\n- **TIME-01** rule\n',
    "core/rules/core-input.md": '---\npaths:\n  - "lib/my_app/**"\n---\n# Input\n\n- **INPUT-01** rule\n',
    "stacks/android/rules/README.md": "# guide, not a rule\n",
    "stacks/android/rules/testing.md": '---\npaths:\n  - "**/src/test/**"\n  - "**/src/androidTest/**"\n---\n<!-- android testing -->\n\n# Testing\n\n- **KTTEST-01** rule\n',
    "stacks/android/rules/digest.md": "<!-- digest -->\n\n# Digest\n\n1. line\n",
    "stacks/android/modules/README.md": "# modules guide\n",
    "stacks/android/modules/room.md": '---\npaths:\n  - "**/database/**"\n---\n# Room\n',
    "stacks/android/modules/kmp.md": '---\npaths:\n  - "**/commonMain/**"\n---\n# KMP\n',
    "stacks/go/rules/testing.md": '---\npaths:\n  - "**/*_test.go"\n---\n# Go testing\n',
}


def run(cmd, cwd, env=None, check=True):
    e = {**os.environ, **GENV, **(env or {})}
    return subprocess.run(cmd, cwd=cwd, env=e, capture_output=True, text=True, check=check)


class Base(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.tmp = tempfile.mkdtemp()
        cls.repo = os.path.join(cls.tmp, "playbook")
        for rel, text in cls.files().items():
            p = os.path.join(cls.repo, rel)
            os.makedirs(os.path.dirname(p), exist_ok=True)
            with open(p, "w") as f:
                f.write(text)
        run(["git", "init", "-q", "-b", "main"], cls.repo)
        run(["git", "add", "-A"], cls.repo)
        run(["git", "commit", "-q", "-m", "fixture"], cls.repo)
        run(["git", "tag", "v1"], cls.repo)
        cls.sha = run(["git", "rev-parse", "HEAD"], cls.repo).stdout.strip()

    @classmethod
    def files(cls):
        return FILES

    @classmethod
    def tearDownClass(cls):
        shutil.rmtree(cls.tmp, ignore_errors=True)

    def setUp(self):
        self.proj = tempfile.mkdtemp(dir=self.tmp)
        self.cache = tempfile.mkdtemp(dir=self.tmp)
        self.env = {"XDG_CACHE_HOME": self.cache}

    def config(self, text):
        with open(os.path.join(self.proj, "buenzli.toml"), "w") as f:
            f.write(text)

    def fr(self, *args, env=None):
        full = {k: v for k, v in os.environ.items() if k != "BUENZLI_CHECKOUT"}
        full.update(GENV)
        full.update(self.env)
        full.update(env or {})
        return subprocess.run([SCRIPT, *args, "--root", self.proj], env=full, capture_output=True, text=True)

    def rules(self):
        d = os.path.join(self.proj, ".claude/rules")
        return sorted(os.listdir(d)) if os.path.isdir(d) else []

    def read(self, name):
        with open(os.path.join(self.proj, ".claude/rules", name)) as f:
            return f.read()

    def base_config(self, ref=None, repo=None, extra=""):
        self.config(f'repo = "{repo or self.repo}"\nref = "{ref or self.sha}"\nstacks = ["android"]\n'
                    f'{extra}\n[modules]\nandroid = ["room"]\n')


class Generate(Base):
    def test_local_checkout_writes_prefixed_files_header_and_table(self):
        self.base_config(repo="/nonexistent")
        r = self.fr(env={"BUENZLI_CHECKOUT": self.repo})
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(self.rules(), [
            "android-digest.md", "android-room.md", "android-testing.md",
            "core-input.md", "core-time.md", "glob-table.json"])
        t = self.read("android-testing.md")
        self.assertTrue(t.startswith('---\npaths:\n  - "**/src/test/**"\n'), t)
        first = t.split("---\n", 2)[2]
        self.assertTrue(first.startswith(f"<!-- GENERATED v1 by core/scripts/fetch-rules; "), first)
        self.assertIn(f"  agent-buenzli {self.sha} stacks/android/rules/testing.md\n-->", t)
        self.assertIn("**KTTEST-01**", t)
        digest = self.read("android-digest.md")
        self.assertTrue(digest.startswith("<!-- GENERATED v1 by "))
        self.assertNotIn("my_app", self.read("core-time.md"))
        self.assertEqual(json.loads(self.read("glob-table.json")), {
            "core-time.md": ["**/src/main/**/domain/**"],
            "core-input.md": ["**/src/main/**/data/**", "**/src/test/**"],
            "android-testing.md": ["**/src/test/**", "**/src/androidTest/**"],
            "android-room.md": ["**/database/**"],
        })
        self.assertEqual(list(json.loads(self.read("glob-table.json")))[0], "core-input.md")

    def test_local_path_repo_with_sha_fetches_only_needed_folders_and_reuses_cache(self):
        self.base_config()
        r = self.fr()
        self.assertEqual(r.returncode, 0, r.stderr)
        cached = os.path.join(self.cache, "agent-buenzli", self.sha)
        self.assertEqual(sorted(os.listdir(cached)), [".stamps", "core", "stacks"])
        self.assertEqual(os.listdir(os.path.join(cached, "stacks")), ["android"])
        # Second run needs no repo: the cache answers.
        shutil.move(self.repo, self.repo + ".gone")
        try:
            self.assertEqual(self.fr("--check").returncode, 0)
        finally:
            shutil.move(self.repo + ".gone", self.repo)

    def test_file_url_with_tag(self):
        self.base_config(ref="v1", repo="file://" + self.repo)
        r = self.fr()
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn(self.sha, self.read("android-testing.md"))
        self.assertTrue(os.path.isdir(os.path.join(self.cache, "agent-buenzli", self.sha, "core")))

    def test_core_false_and_second_stack_use_the_union(self):
        self.config(f'repo = "{self.repo}"\nref = "{self.sha}"\nstacks = ["android", "go"]\n')
        r = self.fr()
        self.assertEqual(r.returncode, 0, r.stderr)
        table = json.loads(self.read("glob-table.json"))
        self.assertEqual(table["core-time.md"], ["**/src/main/**/domain/**", "internal/**/*.go"])
        self.assertIn("go-testing.md", self.rules())
        self.config(f'repo = "{self.repo}"\nref = "{self.sha}"\nstacks = ["android"]\ncore = false\n')
        r = self.fr("--check")  # core-* and go-* are generated files no longer configured
        self.assertEqual(r.returncode, 1)
        self.assertIn("core-time.md is extra", r.stdout)
        self.assertIn("go-testing.md is extra", r.stdout)
        r = self.fr()  # a write deletes them
        self.assertIn("deleted .claude/rules/core-time.md", r.stderr)
        self.assertEqual(self.fr("--check").returncode, 0)
        self.assertNotIn("go-testing.md", self.rules())


class Check(Base):
    def setUp(self):
        super().setUp()
        self.base_config()
        self.assertEqual(self.fr().returncode, 0)

    def test_clean(self):
        r = self.fr("--check")
        self.assertEqual((r.returncode, r.stdout.strip()), (0, "rules: generated files are up to date"))

    def test_changed_missing_extra(self):
        p = os.path.join(self.proj, ".claude/rules/android-testing.md")
        with open(p, "a") as f:
            f.write("hand edit\n")
        r = self.fr("--check")
        self.assertEqual(r.returncode, 1)
        self.assertIn("android-testing.md is changed", r.stdout)
        os.remove(p)
        self.assertIn("android-testing.md is missing", self.fr("--check").stdout)
        self.fr()
        with open(os.path.join(self.proj, ".claude/rules/android-old.md"), "w") as f:
            f.write("<!-- GENERATED v1 by core/scripts/fetch-rules; x. Sources, in order:\n  a b c\n-->\n")
        r = self.fr("--check")
        self.assertEqual(r.returncode, 1)
        self.assertIn("android-old.md is extra", r.stdout)

    def test_hand_written_file_is_ignored_and_foreign_entries_are_kept(self):
        d = os.path.join(self.proj, ".claude/rules")
        with open(os.path.join(d, "mine.md"), "w") as f:
            f.write("# mine\n")
        with open(os.path.join(d, "other.md"), "w") as f:
            f.write("<!-- GENERATED v1 by mix buenzli.rules_sync; x. Sources, in order:\n  a b c\n-->\n")
        with open(os.path.join(d, "glob-table.json"), "w") as f:
            json.dump({"other.md": ["lib/**"], "gone.md": ["x"]}, f)
        self.assertEqual(self.fr().returncode, 0)
        table = json.loads(self.read("glob-table.json"))
        self.assertEqual(table["other.md"], ["lib/**"])
        self.assertNotIn("gone.md", table)
        self.assertEqual(self.fr("--check").returncode, 0)


class Overrides(Base):
    def test_paths_replace_and_skip_omit(self):
        self.base_config(extra='\n[overrides."android-testing.md"]\npaths = ["app/src/test/**"]\n'
                               '[overrides."core-input.md"]\nskip = true\n'
                               '[overrides."android-digest.md"]\npaths = ["**"]\n')
        r = self.fr()
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertTrue(self.read("android-testing.md").startswith('---\npaths:\n  - "app/src/test/**"\n---\n<!-- GENERATED'))
        self.assertNotIn("core-input.md", self.rules())
        self.assertTrue(self.read("android-digest.md").startswith('---\npaths:\n  - "**"\n---\n'))
        self.assertEqual(json.loads(self.read("glob-table.json"))["android-testing.md"], ["app/src/test/**"])
        self.assertEqual(self.fr("--check").returncode, 0)

    def test_unknown_override_is_a_config_error(self):
        self.base_config(extra='\n[overrides."android-nope.md"]\nskip = true\n')
        r = self.fr()
        self.assertEqual(r.returncode, 2)
        self.assertIn("android-nope.md", r.stderr)


class Errors(Base):
    def test_missing_toml(self):
        r = self.fr()
        self.assertEqual(r.returncode, 2)
        self.assertIn("buenzli.toml not found", r.stderr)

    def test_unknown_stack(self):
        self.config(f'repo = "{self.repo}"\nref = "{self.sha}"\nstacks = ["cobol"]\ncore = false\n')
        r = self.fr()
        self.assertEqual(r.returncode, 2)
        self.assertIn("stacks/cobol", r.stderr)

    def test_elixir_points_at_mix_task(self):
        self.config('stacks = ["elixir"]\notp_app = "demo_app"\n')
        r = self.fr()
        self.assertEqual(r.returncode, 2)
        self.assertIn("mix buenzli.rules_sync", r.stderr)
        self.assertEqual(self.rules(), [])

    def test_bad_config_values_and_refs(self):
        self.config('repo = "x"\nstacks = ["android"]\n')
        self.assertEqual(self.fr().returncode, 2)
        self.base_config(ref="abc1234")
        r = self.fr()
        self.assertEqual(r.returncode, 2)
        self.assertIn("full 40-character sha", r.stderr)
        self.base_config(ref="no-such-tag")
        self.assertEqual(self.fr().returncode, 2)

    def test_core_without_a_row_for_the_stack(self):
        # remove the Android row in a committed copy of the playbook
        copy = os.path.join(self.tmp, "pb2")
        shutil.rmtree(copy, ignore_errors=True)
        shutil.copytree(self.repo, copy)
        p = os.path.join(copy, "core/rules/README.md")
        with open(p) as f:
            text = f.read().replace("| Android |", "| Other |")
        with open(p, "w") as f:
            f.write(text)
        run(["git", "commit", "-q", "-am", "no row"], copy)
        sha = run(["git", "rev-parse", "HEAD"], copy).stdout.strip()
        self.config(f'repo = "{self.repo}"\nref = "{sha}"\nstacks = ["android"]\n')
        r = self.fr(env={"BUENZLI_CHECKOUT": copy})
        self.assertEqual(r.returncode, 2)
        self.assertIn("no globs row for stack 'android': the pinned playbook has no such stack; "
                      "raise `ref` in buenzli.toml", r.stderr)

    def test_a_listed_stack_the_pinned_commit_lacks(self):
        # a committed copy of the playbook without stacks/android, its globs row still there
        copy = os.path.join(self.tmp, "pb-nostack")
        shutil.rmtree(copy, ignore_errors=True)
        shutil.copytree(self.repo, copy)
        shutil.rmtree(os.path.join(copy, "stacks/android"))
        run(["git", "add", "-A"], copy)
        run(["git", "commit", "-q", "-m", "no stack"], copy)
        sha = run(["git", "rev-parse", "HEAD"], copy).stdout.strip()
        self.config(f'repo = "{copy}"\nref = "{sha}"\nstacks = ["android"]\n')
        r = self.fr()
        self.assertEqual(r.returncode, 2)
        self.assertIn(f"stacks/android/ does not exist at {sha}", r.stderr)
        self.assertIn("the pinned playbook has no such stack; raise `ref` in buenzli.toml", r.stderr)
        self.assertEqual(self.rules(), [])

    def test_bad_argv(self):
        self.base_config()
        self.assertEqual(self.fr("--nope").returncode, 2)

    def test_a_core_file_without_a_column_is_refused_unless_overridden(self):
        copy = os.path.join(self.tmp, "pb-nocol")
        shutil.rmtree(copy, ignore_errors=True)
        shutil.copytree(self.repo, copy)
        with open(os.path.join(copy, "core/rules/core-extra.md"), "w") as f:
            f.write('---\npaths:\n  - "lib/my_app/**"\n---\n# Extra\n')
        run(["git", "add", "-A"], copy)
        run(["git", "commit", "-q", "-m", "extra"], copy)
        sha = run(["git", "rev-parse", "HEAD"], copy).stdout.strip()
        self.base_config(ref=sha)
        r = self.fr(env={"BUENZLI_CHECKOUT": copy})
        self.assertEqual(r.returncode, 2)
        self.assertIn("core-extra.md", r.stderr)
        self.assertIn("Globs per stack", r.stderr)
        self.assertEqual(self.rules(), [])
        self.base_config(ref=sha, extra='[overrides."core-extra.md"]\npaths = ["src/x/**"]\n')
        r = self.fr(env={"BUENZLI_CHECKOUT": copy})
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn('"src/x/**"', self.read("core-extra.md"))


class Security(Base):
    def test_repo_or_ref_starting_with_a_dash_is_refused(self):
        marker = os.path.join(self.tmp, "pwned")
        self.base_config(repo=f"--upload-pack=touch {marker}", ref="v1")
        r = self.fr()
        self.assertEqual(r.returncode, 2)
        self.assertFalse(os.path.exists(marker))
        self.assertIn("must not start with '-'", r.stderr)
        self.base_config(ref="--upload-pack=x")
        r = self.fr()
        self.assertEqual(r.returncode, 2)
        self.assertIn("must not start with '-'", r.stderr)

    def test_dash_repo_is_not_passed_as_an_option_even_when_relative(self):
        # a relative path that begins with '-' is refused before git sees it
        self.base_config(repo="-x/y", ref="v1")
        self.assertEqual(self.fr().returncode, 2)

    def test_module_names_cannot_traverse(self):
        outside = os.path.join(self.tmp, "evil.md")
        with open(outside, "w") as f:
            f.write("# evil\n")
        for bad in ("../../../../evil", "a/b", "A", ""):
            self.config(f'repo = "{self.repo}"\nref = "{self.sha}"\nstacks = ["android"]\n'
                        f'[modules]\nandroid = ["{bad}"]\n')
            r = self.fr()
            self.assertEqual(r.returncode, 2, bad)
            self.assertIn("invalid module name", r.stderr)
        self.assertFalse(os.path.exists(os.path.join(self.proj, ".claude/rules")))

    def test_stack_names_and_override_keys_are_validated(self):
        self.config(f'repo = "{self.repo}"\nref = "{self.sha}"\nstacks = ["../x"]\ncore = false\n')
        r = self.fr()
        self.assertEqual(r.returncode, 2)
        self.assertIn("invalid stack name", r.stderr)
        self.base_config(extra='\n[overrides."../../evil.md"]\nskip = true\n')
        r = self.fr()
        self.assertEqual(r.returncode, 2)
        self.assertIn("invalid override name", r.stderr)


class LocalCheckout(Base):
    def copy(self, name):
        dest = os.path.join(self.tmp, name)
        shutil.rmtree(dest, ignore_errors=True)
        shutil.copytree(self.repo, dest)
        return dest

    def test_ref_must_equal_head(self):
        pb = self.copy("co-ref")
        run(["git", "commit", "-q", "--allow-empty", "-m", "later"], pb)
        self.base_config(ref=self.sha)  # the older commit
        r = self.fr(env={"BUENZLI_CHECKOUT": pb})
        self.assertEqual(r.returncode, 2)
        self.assertIn("does not match HEAD", r.stderr)
        self.base_config(ref="v1")
        self.assertEqual(self.fr(env={"BUENZLI_CHECKOUT": pb}).returncode, 2)
        head = run(["git", "rev-parse", "HEAD"], pb).stdout.strip()
        self.base_config(ref=head)
        self.assertEqual(self.fr(env={"BUENZLI_CHECKOUT": pb}).returncode, 0)

    def test_dirty_tree_is_refused(self):
        pb = self.copy("co-dirty")
        with open(os.path.join(pb, "stacks/android/rules/testing.md"), "a") as f:
            f.write("local edit\n")
        self.base_config()
        r = self.fr(env={"BUENZLI_CHECKOUT": pb})
        self.assertEqual(r.returncode, 2)
        self.assertIn("uncommitted changes", r.stderr)
        self.assertFalse(os.path.exists(os.path.join(self.proj, ".claude/rules")))

    def test_a_deleted_read_folder_counts_as_dirty(self):
        pb = self.copy("co-deleted")
        head = run(["git", "rev-parse", "HEAD"], pb).stdout.strip()
        self.base_config(ref=head)
        shutil.rmtree(os.path.join(pb, "stacks/android/rules"))
        r = self.fr(env={"BUENZLI_CHECKOUT": pb})
        self.assertEqual(r.returncode, 2)
        self.assertIn("uncommitted changes", r.stderr)

    def test_ignored_files_under_the_read_paths_count_as_dirty(self):
        pb = self.copy("co-ignored")
        with open(os.path.join(pb, ".gitignore"), "w") as f:
            f.write("*.local\n")
        run(["git", "add", ".gitignore"], pb)
        run(["git", "commit", "-q", "-m", "ignore"], pb)
        head = run(["git", "rev-parse", "HEAD"], pb).stdout.strip()
        self.base_config(ref=head)
        self.assertEqual(self.fr(env={"BUENZLI_CHECKOUT": pb}).returncode, 0)
        with open(os.path.join(pb, "stacks/android/rules/extra.local"), "w") as f:
            f.write("x\n")
        r = self.fr(env={"BUENZLI_CHECKOUT": pb})
        self.assertEqual(r.returncode, 2)
        self.assertIn("uncommitted changes", r.stderr)

    def test_bytecode_caches_and_unread_folders_do_not_count_as_dirty(self):
        pb = self.copy("co-pyc")
        with open(os.path.join(pb, ".gitignore"), "w") as f:
            f.write("__pycache__/\n*.local\n")
        run(["git", "add", ".gitignore"], pb)
        run(["git", "commit", "-q", "-m", "ignore"], pb)
        head = run(["git", "rev-parse", "HEAD"], pb).stdout.strip()
        self.base_config(ref=head)
        # a test-style load of the script writes bytecode next to it, in a folder it never reads
        for d in ("core/scripts/__pycache__", "core/rules/__pycache__", "stacks/android/rules/__pycache__"):
            os.makedirs(os.path.join(pb, d))
            with open(os.path.join(pb, d, "fetch_rules.cpython-311.pyc"), "wb") as f:
                f.write(b"x")
        os.makedirs(os.path.join(pb, "core/scripts"), exist_ok=True)
        with open(os.path.join(pb, "core/scripts/notes.local"), "w") as f:
            f.write("x\n")
        self.assertEqual(self.fr(env={"BUENZLI_CHECKOUT": pb}).returncode, 0)
        # an ignored file in a folder the script reads still counts
        with open(os.path.join(pb, "core/rules/extra.local"), "w") as f:
            f.write("x\n")
        r = self.fr(env={"BUENZLI_CHECKOUT": pb})
        self.assertEqual(r.returncode, 2)
        self.assertIn("uncommitted changes", r.stderr)

    def test_not_a_git_checkout_is_refused(self):
        pb = os.path.join(self.tmp, "co-nogit")
        shutil.rmtree(pb, ignore_errors=True)
        shutil.copytree(self.repo, pb, ignore=shutil.ignore_patterns(".git"))
        self.base_config()
        r = self.fr(env={"BUENZLI_CHECKOUT": pb})
        self.assertEqual(r.returncode, 2)
        self.assertIn("not a git checkout", r.stderr)


class Robustness(Base):
    def setUp(self):
        super().setUp()
        self.base_config()
        self.assertEqual(self.fr().returncode, 0)

    def write_rule(self, name, data):
        with open(os.path.join(self.proj, ".claude/rules", name), "wb") as f:
            f.write(data)

    def test_non_utf8_hand_written_file_is_ignored(self):
        self.write_rule("mine.md", b"# caf\xe9 \xff\xfe\n")
        r = self.fr("--check")
        self.assertEqual((r.returncode, r.stderr), (0, ""), r.stdout)
        self.assertEqual(self.fr().returncode, 0)
        self.assertTrue(os.path.exists(os.path.join(self.proj, ".claude/rules/mine.md")))

    def test_non_utf8_generated_file_is_changed_not_a_traceback(self):
        self.write_rule("android-testing.md", b"<!-- GENERATED v1 by core/scripts/fetch-rules; x\n-->\n\xff\n")
        r = self.fr("--check")
        self.assertEqual(r.returncode, 1)
        self.assertIn("android-testing.md is changed", r.stdout)
        self.assertNotIn("Traceback", r.stderr)

    def test_unexpected_exceptions_exit_2_with_a_message(self):
        cfg = os.path.join(self.proj, "buenzli.toml")
        with open(cfg, "wb") as f:
            f.write(b'repo = "\xff"\n')
        r = self.fr()
        self.assertEqual(r.returncode, 2)
        self.assertNotIn("Traceback", r.stderr)

    def test_unknown_header_version_fails_the_run(self):
        self.write_rule("android-future.md", b"<!-- GENERATED v2 by core/scripts/fetch-rules; x\n-->\n\nbody\n")
        for args in ((), ("--check",)):
            r = self.fr(*args)
            self.assertEqual(r.returncode, 2, args)
            self.assertIn("unknown generated-header version v2", r.stderr)

    def test_unknown_version_of_a_foreign_file_fails_too(self):
        self.write_rule("other.md", b"<!-- GENERATED v2 by mix buenzli.rules_sync; x\n-->\n")
        r = self.fr()
        self.assertEqual(r.returncode, 2)
        self.assertIn("other.md", r.stderr)

    def test_write_deletes_own_generated_files_no_longer_configured(self):
        self.write_rule("android-old.md", b"<!-- GENERATED v1 by core/scripts/fetch-rules; x. Sources, in order:\n  a b c\n-->\n")
        self.write_rule("theirs.md", b"<!-- GENERATED v1 by mix buenzli.rules_sync; x\n-->\n")
        self.write_rule("mine.md", b"# mine\n")
        r = self.fr()
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("deleted .claude/rules/android-old.md", r.stderr)
        self.assertEqual(self.rules(), [
            "android-digest.md", "android-room.md", "android-testing.md", "core-input.md",
            "core-time.md", "glob-table.json", "mine.md", "theirs.md"])
        self.assertEqual(self.fr("--check").returncode, 0)

    def test_header_must_start_at_byte_zero_or_right_after_frontmatter(self):
        # a leading blank line makes the file hand-written: left alone
        self.write_rule("android-lead.md", b"\n<!-- GENERATED v1 by core/scripts/fetch-rules; x\n-->\n")
        self.assertEqual(self.fr("--check").returncode, 0)

    def test_frontmatter_stops_at_its_first_closing_line(self):
        # a later `---` followed by a quoted header must not make a hand-written file generated
        for v in (1, 9):
            body = f"---\npaths:\n  - \"x/**\"\n---\n# Mine\n\n---\n<!-- GENERATED v{v} by core/scripts/fetch-rules; q\n-->\n".encode()
            self.write_rule("android-mine.md", body)
            self.assertEqual(self.fr("--check").returncode, 0, v)
            self.assertEqual(self.fr().returncode, 0, v)
            with open(os.path.join(self.proj, ".claude/rules/android-mine.md"), "rb") as f:
                self.assertEqual(f.read(), body)

    def test_glob_table_compare_ignores_key_order(self):
        p = os.path.join(self.proj, ".claude/rules/glob-table.json")
        with open(p) as f:
            table = json.load(f)
        with open(p, "w") as f:
            json.dump(dict(reversed(list(table.items()))), f, indent=2)
            f.write("\n")
        r = self.fr("--check")
        self.assertEqual((r.returncode, r.stdout.strip()), (0, "rules: generated files are up to date"))
        table["core-time.md"] = ["changed"]
        with open(p, "w") as f:
            json.dump(table, f)
        self.assertEqual(self.fr("--check").returncode, 1)


class RefResolution(Base):
    @classmethod
    def setUpClass(cls):
        super().setUpClass()
        with open(os.path.join(cls.repo, "stacks/android/rules/digest.md"), "a") as f:
            f.write("2. more\n")
        run(["git", "commit", "-q", "-am", "second"], cls.repo)
        cls.sha2 = run(["git", "rev-parse", "HEAD"], cls.repo).stdout.strip()
        run(["git", "tag", "-a", "-m", "release", "v2"], cls.repo)
        run(["git", "tag", "20261130"], cls.repo)
        run(["git", "branch", "topic"], cls.repo)

    def test_annotated_tag_resolves_to_the_commit(self):
        self.base_config(ref="v2", repo="file://" + self.repo)
        r = self.fr()
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn(self.sha2, self.read("android-digest.md"))
        tag_object = run(["git", "rev-parse", "v2"], self.repo).stdout.strip()
        self.assertNotEqual(tag_object, self.sha2)
        self.assertNotIn(tag_object, self.read("android-digest.md"))

    def test_all_digit_tag_is_a_tag_not_an_abbreviated_sha(self):
        self.base_config(ref="20261130", repo="file://" + self.repo)
        r = self.fr()
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn(self.sha2, self.read("android-digest.md"))

    def test_abbreviated_sha_without_a_matching_ref_is_refused(self):
        self.base_config(ref=self.sha2[:9], repo="file://" + self.repo)
        r = self.fr()
        self.assertEqual(r.returncode, 2)
        self.assertIn("full 40-character sha", r.stderr)

    def test_uppercase_sha_is_lowercased(self):
        self.base_config(ref=self.sha.upper(), repo="file://" + self.repo)
        r = self.fr()
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn(self.sha, self.read("android-testing.md"))

    def test_branch_ref_warns_on_stderr(self):
        self.base_config(ref="topic", repo="file://" + self.repo)
        r = self.fr()
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("is a branch", r.stderr)
        self.base_config(ref="v2", repo="file://" + self.repo)
        self.assertNotIn("is a branch", self.fr().stderr)

    def test_relative_local_repo_resolves_against_root_not_cwd(self):
        rel = os.path.relpath(self.repo, self.proj)
        self.base_config(ref="v1", repo=rel)
        elsewhere = tempfile.mkdtemp(dir=self.tmp)
        full = {k: v for k, v in os.environ.items() if k != "BUENZLI_CHECKOUT"}
        full.update(GENV)
        full.update(self.env)
        r = subprocess.run([SCRIPT, "--root", self.proj], cwd=elsewhere, env=full, capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stderr)

    def test_server_that_refuses_fetch_by_sha_falls_back_to_refs(self):
        srv = os.path.join(self.tmp, "strict")
        wc = os.path.join(self.tmp, "strict-wc")
        shutil.rmtree(srv, ignore_errors=True)
        shutil.rmtree(wc, ignore_errors=True)
        run(["git", "init", "-q", "--bare", "-b", "main", srv], self.tmp)
        run(["git", "clone", "-q", self.repo, wc], self.tmp)
        run(["git", "commit", "-q", "--allow-empty", "-m", "mid"], wc)
        mid = run(["git", "rev-parse", "HEAD"], wc).stdout.strip()
        run(["git", "commit", "-q", "--allow-empty", "-m", "tip"], wc)
        run(["git", "push", "-q", srv, "HEAD:refs/heads/main"], wc)
        run(["git", "config", "uploadpack.allowAnySHA1InWant", "false"], srv)
        run(["git", "config", "uploadpack.allowReachableSHA1InWant", "false"], srv)
        run(["git", "config", "uploadpack.allowTipSHA1InWant", "false"], srv)
        self.sha_mid = mid
        self.base_config(ref=mid, repo="file://" + srv)  # an ancestor of main, not a tip
        # Protocol v2 ignores the uploadpack.* limits; v0 enforces them.
        v0 = {"GIT_CONFIG_COUNT": "1", "GIT_CONFIG_KEY_0": "protocol.version", "GIT_CONFIG_VALUE_0": "0"}
        shutil.rmtree(os.path.join(self.tmp, "probe.git"), ignore_errors=True)
        run(["git", "init", "-q", "--bare", os.path.join(self.tmp, "probe.git")], self.tmp, v0)
        probe = run(["git", "fetch", "-q", "--depth", "1", "file://" + srv, mid],
                    os.path.join(self.tmp, "probe.git"), v0, check=False)
        self.assertNotEqual(probe.returncode, 0, "fixture server must refuse a fetch by sha")
        r = self.fr(env=v0)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn(mid, self.read("android-testing.md"))
        self.assertNotIn("promisor", r.stderr)


class Frontmatter(Base):
    def test_only_items_under_paths_are_globs(self):
        pb = os.path.join(self.tmp, "fm")
        shutil.rmtree(pb, ignore_errors=True)
        shutil.copytree(self.repo, pb)
        with open(os.path.join(pb, "stacks/android/rules/testing.md"), "w") as f:
            f.write('---\ntags:\n  - not-a-glob\npaths:\n  - "**/src/test/**"\n# note\n  - \'x/**\'\nother:\n  - nope\n---\n# Testing\n')
        run(["git", "commit", "-q", "-am", "fm"], pb)
        sha = run(["git", "rev-parse", "HEAD"], pb).stdout.strip()
        self.base_config(ref=sha)
        r = self.fr(env={"BUENZLI_CHECKOUT": pb})
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(json.loads(self.read("glob-table.json"))["android-testing.md"], ["**/src/test/**", "x/**"])
        t = self.read("android-testing.md")
        self.assertTrue(t.startswith('---\npaths:\n  - "**/src/test/**"\n  - "x/**"\n---\n<!-- GENERATED v1'), t)
        self.assertNotIn("tags", t)
        self.assertNotIn("nope", t)

    def test_a_playbook_file_name_with_whitespace_is_refused(self):
        pb = os.path.join(self.tmp, "ws")
        shutil.rmtree(pb, ignore_errors=True)
        shutil.copytree(self.repo, pb)
        with open(os.path.join(pb, "stacks/android/rules/my rule.md"), "w") as f:
            f.write("# x\n")
        run(["git", "add", "-A"], pb)
        run(["git", "commit", "-q", "-m", "ws"], pb)
        sha = run(["git", "rev-parse", "HEAD"], pb).stdout.strip()
        self.base_config(ref=sha)
        r = self.fr(env={"BUENZLI_CHECKOUT": pb})
        self.assertEqual(r.returncode, 2)
        self.assertIn("whitespace", r.stderr)
        self.assertFalse(os.path.exists(os.path.join(self.proj, ".claude/rules")))


    def test_a_core_file_name_with_whitespace_is_refused(self):
        pb = os.path.join(self.tmp, "ws-core")
        shutil.rmtree(pb, ignore_errors=True)
        shutil.copytree(self.repo, pb)
        with open(os.path.join(pb, "core/rules/core-my rule.md"), "w") as f:
            f.write("# x\n")
        run(["git", "add", "-A"], pb)
        run(["git", "commit", "-q", "-m", "ws"], pb)
        sha = run(["git", "rev-parse", "HEAD"], pb).stdout.strip()
        self.config(f'repo = "{self.repo}"\nref = "{sha}"\nstacks = ["android"]\n')
        r = self.fr(env={"BUENZLI_CHECKOUT": pb})
        self.assertEqual(r.returncode, 2)
        self.assertIn("whitespace", r.stderr)
        self.assertFalse(os.path.exists(os.path.join(self.proj, ".claude/rules")))


class Hardening(Base):
    def test_glob_table_symlink_is_not_written_through(self):
        outside = os.path.join(self.tmp, "outside.txt")
        with open(outside, "w") as f:
            f.write("keep\n")
        os.makedirs(os.path.join(self.proj, ".claude/rules"))
        os.symlink(outside, os.path.join(self.proj, ".claude/rules/glob-table.json"))
        self.base_config()
        r = self.fr()
        self.assertEqual(r.returncode, 2, r.stdout + r.stderr)
        with open(outside) as f:
            self.assertEqual(f.read(), "keep\n")

    def test_a_symlink_inside_the_project_is_refused_too(self):
        os.makedirs(os.path.join(self.proj, ".claude/rules"))
        with open(os.path.join(self.proj, "mine.json"), "w") as f:
            f.write("{}\n")
        os.symlink("../../mine.json", os.path.join(self.proj, ".claude/rules/glob-table.json"))
        self.base_config()
        self.assertEqual(self.fr().returncode, 2)
        with open(os.path.join(self.proj, "mine.json")) as f:
            self.assertEqual(f.read(), "{}\n")

    def test_rules_folder_symlinked_outside_is_refused(self):
        outside = os.path.join(self.tmp, "elsewhere")
        os.makedirs(outside)
        os.makedirs(os.path.join(self.proj, ".claude"))
        os.symlink(outside, os.path.join(self.proj, ".claude/rules"))
        self.base_config()
        self.assertEqual(self.fr().returncode, 2)
        self.assertEqual(os.listdir(outside), [])

    def test_check_refuses_a_symlinked_output(self):
        self.base_config()
        self.assertEqual(self.fr().returncode, 0)
        name = next(n for n in self.rules() if n.endswith(".md"))
        d = os.path.join(self.proj, ".claude/rules")
        keep = os.path.join(d, name[:-3] + ".keep")  # not *.md: never listed as stale
        shutil.copyfile(os.path.join(d, name), keep)
        with open(keep) as f:
            kept = f.read()
        os.remove(os.path.join(d, name))
        os.symlink(os.path.basename(keep), os.path.join(d, name))
        r = self.fr("--check")
        self.assertEqual(r.returncode, 2, r.stdout + r.stderr)
        self.assertIn("symlink", r.stderr)
        with open(keep) as f:
            self.assertEqual(f.read(), kept)

    def test_core_must_be_a_bool(self):
        for bad in ('"no"', "1", "[]"):
            self.config(f'repo = "{self.repo}"\nref = "{self.sha}"\nstacks = ["android"]\ncore = {bad}\n')
            r = self.fr()
            self.assertEqual(r.returncode, 2, bad)
            self.assertIn("core", r.stderr)
            self.assertEqual(self.rules(), [])

    def test_unknown_top_level_key_is_rejected(self):
        self.base_config(extra='module = "x"')
        r = self.fr()
        self.assertEqual(r.returncode, 2, r.stdout + r.stderr)
        self.assertIn("module", r.stderr)
        self.assertEqual(self.rules(), [])

    def cached(self, *parts):
        return os.path.join(self.cache, "agent-buenzli", self.sha, *parts)

    def test_a_cache_directory_without_a_stamp_is_refetched(self):
        os.makedirs(self.cached("core/rules"))
        with open(self.cached("core/rules/core-time.md"), "w") as f:
            f.write("# planted\n")
        self.base_config()
        r = self.fr()
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertNotIn("planted", self.read("core-time.md"))
        self.assertIn("TIME-01", self.read("core-time.md"))

    def test_a_hand_edited_cache_is_refetched_when_the_repo_is_there(self):
        self.base_config()
        self.assertEqual(self.fr().returncode, 0)
        with open(self.cached("core/rules/core-time.md"), "a") as f:
            f.write("- **TIME-99** planted\n")
        with open(self.cached("stacks/android/rules/extra.md"), "w") as f:
            f.write("# planted file\n")
        r = self.fr()
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertNotIn("planted", self.read("core-time.md"))
        self.assertFalse(os.path.exists(self.cached("stacks/android/rules/extra.md")))

    def test_a_hand_edited_cache_with_no_repo_is_an_error(self):
        self.base_config()
        self.assertEqual(self.fr().returncode, 0)
        with open(self.cached("core/rules/core-time.md"), "a") as f:
            f.write("planted\n")
        shutil.move(self.repo, self.repo + ".gone")
        try:
            r = self.fr("--check")
        finally:
            shutil.move(self.repo + ".gone", self.repo)
        self.assertEqual(r.returncode, 2, r.stdout + r.stderr)


class Init(Base):
    def test_init_writes_a_config_for_an_elixir_project_and_never_overwrites(self):
        with open(os.path.join(self.proj, "mix.exs"), "w") as f:
            f.write("defmodule Demo.MixProject do\n  def project, do: [app: :demo_app]\nend\n")
        r = self.fr("--init")
        self.assertEqual(r.returncode, 0, r.stderr)
        path = os.path.join(self.proj, "buenzli.toml")
        self.assertIn("wrote " + path + " (stacks: elixir)", r.stdout)
        with open(path) as f:
            text = f.read()
        self.assertIn('otp_app = "demo_app"', text)
        r = self.fr("--elixir-config")
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        r = self.fr("--init")
        self.assertEqual(r.returncode, 2, r.stdout)
        self.assertIn("buenzli.toml", r.stderr)
        with open(path) as f:
            self.assertEqual(f.read(), text)

    def test_init_with_no_known_stack_writes_core_only(self):
        r = self.fr("--init")
        self.assertEqual(r.returncode, 0, r.stderr)
        with open(os.path.join(self.proj, "buenzli.toml")) as f:
            text = f.read()
        self.assertIn("stacks = []\n", text)
        self.assertIn('repo   = "', text)


class Umbrella(Base):
    """Elixir mode reads mix.exs through the Elixir stack's one reader: apps_path in a heredoc is no umbrella."""

    def mix(self, body):
        self.config('stacks = ["elixir"]\notp_app = "demo_app"\n')
        with open(os.path.join(self.proj, "mix.exs"), "w") as f:
            f.write("defmodule Demo.MixProject do\n" + body + "end\n")
        return self.fr("--checkout", self.repo, "--sha", self.sha)

    def test_apps_path_in_a_heredoc_gives_no_warning(self):
        r = self.mix('  @moduledoc """\n  apps_path: "apps"\n  """\n  def project, do: [app: :demo_app]\n')
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertNotIn("umbrella", r.stderr)

    def test_apps_path_as_code_warns(self):
        r = self.mix('  def project, do: [apps_path: "apps"]\n')
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("(an umbrella)", r.stderr)


class CoreOnly(Base):
    @classmethod
    def files(cls):
        files = dict(FILES)
        files["core/rules/README.md"] = (
            "# core/rules\n\n## Globs per stack\n\n| Stack | `core-time.md` | `core-input.md` | `core-spec.md` |\n|---|---|---|---|\n"
            "| None | \u2014 | \u2014 | `docs/**/specs/*.md`, `docs/**/plans/*.md` |\n"
            "| Go | `internal/**/*.go` | `cmd/**/*.go` | `docs/**/specs/*.md`, `docs/**/plans/*.md` |\n\n## Other\n")
        files["core/rules/core-spec.md"] = "# Spec\n\n- **SPEC-01** rule\n"
        return files

    def test_empty_stacks_writes_core_spec_only_and_check_passes(self):
        self.config(f'repo = "{self.repo}"\nref = "{self.sha}"\nstacks = []\n')
        r = self.fr()
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(self.rules(), ["core-spec.md", "glob-table.json"])
        self.assertEqual(json.loads(self.read("glob-table.json")),
                         {"core-spec.md": ["docs/**/specs/*.md", "docs/**/plans/*.md"]})
        self.assertEqual(self.fr("--check").returncode, 0)

    def test_invalid_docs_choice_exits_2_naming_the_key(self):
        self.config(f'repo = "{self.repo}"\nref = "{self.sha}"\nstacks = []\n[docs]\nchoice = "mine"\n')
        r = self.fr()
        self.assertEqual(r.returncode, 2)
        self.assertIn("[docs] `choice`", r.stderr)


class GoTree(Base):
    """The real core/rules and stacks/go/rules of this checkout, delivered to a Go project."""

    CODE = ["/*.go", "**/internal/**/*.go", "**/cmd/**/*.go", "**/pkg/**/*.go"]

    @classmethod
    def files(cls):
        tree = os.environ["FETCH_RULES_TREE"]
        files = {}
        for folder in ("core/rules", "stacks/go/rules"):
            for name in sorted(os.listdir(os.path.join(tree, folder))):
                if name.endswith(".md"):
                    with open(os.path.join(tree, folder, name)) as f:
                        files[f"{folder}/{name}"] = f.read()
        return files

    def go_project(self, *paths, root_mod=True):
        for rel in (("go.mod",) if root_mod else ()) + paths:
            p = os.path.join(self.proj, rel)
            os.makedirs(os.path.dirname(p), exist_ok=True)
            with open(p, "w") as f:
                f.write("module example.invalid/demo\n" if rel.endswith("go.mod") else "package demo\n")

    def fetch(self, extra=""):
        self.config(f'repo = "{self.repo}"\nref = "{self.sha}"\nstacks = ["go"]\n{extra}')
        r = self.fr()
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(self.fr("--check").returncode, 0)
        return json.loads(self.read("glob-table.json"))

    def test_flat_module_table_has_root_globs_for_go_files_and_role_globs_for_core_files(self):
        self.go_project("main.go", "store.go", "store_test.go")
        table = self.fetch()
        self.assertEqual(self.rules(), [
            "core-fs.md", "core-input.md", "core-spec.md", "core-structure.md", "core-supply.md", "core-time-tests.md",
            "core-time.md", "core-writes.md",
            "glob-table.json", "go-api.md", "go-code.md", "go-commands.md", "go-concurrency.md",
            "go-design.md", "go-digest.md", "go-errors.md", "go-modules.md", "go-review.md", "go-security.md",
            "go-testing.md"])
        self.assertEqual(table["go-code.md"], ["**/*.go"])
        for name in ("go-errors.md", "go-concurrency.md", "go-security.md"):
            self.assertEqual(table[name], self.CODE, name)
            self.assertTrue(self.read(name).startswith('---\npaths:\n  - "/*.go"\n'), name)
        self.assertIn("/*.go", table["go-api.md"])
        self.assertIn("**/main.go", table["go-commands.md"])
        self.assertIn("**/*_test.go", table["go-testing.md"])
        self.assertNotIn("go-digest.md", table)  # always loaded: no paths
        self.assertTrue(self.read("go-digest.md").startswith("<!-- GENERATED v1 by core/scripts/fetch-rules; "))
        # the core Go row: role paths at any depth, nothing that matches a root file of a flat module
        self.assertEqual(table["core-writes.md"], ["**/internal/**/*.go", "**/cmd/**/*.go"])
        self.assertEqual(table["core-time.md"], ["**/internal/**/*.go"])
        self.assertEqual(table["core-input.md"], ["**/internal/**/*.go"])
        self.assertEqual(table["core-fs.md"], ["**/internal/**/*.go", "**/cmd/**/*.go"])
        self.assertEqual(table["core-time-tests.md"], ["**/*_test.go"])
        # core-structure.md loads on the Go code globs, the root of a flat module included
        self.assertEqual(table["core-structure.md"], self.CODE)
        self.assertEqual(table["go-review.md"], ["docs/**/specs/*.md", "docs/**/plans/*.md"])
        for name in ("core-writes.md", "core-time.md", "core-input.md", "core-fs.md"):
            self.assertFalse({"/*.go", "**/*.go", "*.go"} & set(table[name]), name)

    def test_init_stack_go_end_to_end_writes_the_binary_ref_and_delivers_the_go_rules(self):
        # the setup check's path for a Go project: --init --stack go, then a plain run of the written config
        self.go_project("main.go", "store_test.go")
        r = self.fr("--init", "--stack", "go")
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("(stacks: go)", r.stdout)
        with open(os.path.join(os.environ["FETCH_RULES_TREE"], "VERSION")) as f:
            version = f.read().strip()
        with open(os.path.join(self.proj, "buenzli.toml")) as f:
            text = f.read()
        # the Go rules must ship in the tag of the binary: ref is the binary's own version
        self.assertIn(f'ref    = "v{version}"\n', text)
        self.assertIn('stacks = ["go"]\n', text)
        self.assertIn('repo   = "https://github.com/', text)
        local = {"BUENZLI_CHECKOUT": self.repo}  # stands in for the public repo at that ref
        r = self.fr(env=local)
        self.assertEqual(r.returncode, 2, r.stdout)  # a checkout not at the binary's tag is refused
        self.assertIn(f"ref 'v{version}' does not match HEAD", r.stderr)
        run(["git", "tag", "-f", f"v{version}"], self.repo)  # the release tags the commit that holds the Go rules
        r = self.fr(env=local)
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(self.rules(), [
            "core-fs.md", "core-input.md", "core-spec.md", "core-structure.md", "core-supply.md", "core-time-tests.md",
            "core-time.md", "core-writes.md",
            "glob-table.json", "go-api.md", "go-code.md", "go-commands.md", "go-concurrency.md",
            "go-design.md", "go-digest.md", "go-errors.md", "go-modules.md", "go-review.md", "go-security.md",
            "go-testing.md"])
        self.assertIn("**GO-01**", self.read("go-code.md") + self.read("go-digest.md") + self.read("go-api.md"))
        self.assertEqual(self.fr("--check", env=local).returncode, 0)

    def test_init_stack_go_on_a_library_writes_the_code_table(self):
        self.go_project("auth/a.go", "hash/h.go", "examples/e.go")
        with open(os.path.join(self.proj, "examples", "e.go"), "w") as f:
            f.write("package main\n")
        r = self.fr("--init", "--stack", "go")
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn('not added (unclear): examples/ \u2014 add "examples/**/*.go" to [code] go if it is project code', r.stdout)
        with open(os.path.join(self.proj, "buenzli.toml")) as f:
            text = f.read()
        self.assertIn('[code]\ngo = ["auth/**/*.go", "hash/**/*.go"]\n# not added (unclear): examples/\n', text)

    def test_init_stack_go_treats_a_nested_module_root_as_code(self):
        # svc/ holds go.mod and only package main in main.go: a module root, never unclear
        self.go_project("svc/go.mod", "svc/main.go", "svc/main_test.go", root_mod=False)
        for rel in ("svc/main.go", "svc/main_test.go"):
            with open(os.path.join(self.proj, rel), "w") as f:
                f.write("package main\n")
        r = self.fr("--init", "--stack", "go")
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertNotIn("not added (unclear)", r.stdout)
        with open(os.path.join(self.proj, "buenzli.toml")) as f:
            text = f.read()
        self.assertIn('[code]\ngo = ["svc/**/*.go"]\n', text)

    def test_flat_module_override_loads_the_core_files_on_root_files(self):
        self.go_project("main.go")
        extra = "".join(f'[overrides."{n}"]\npaths = ["/*.go"]\n'
                        for n in ("core-writes.md", "core-time.md", "core-input.md", "core-fs.md"))
        table = self.fetch(extra)
        for name in ("core-writes.md", "core-time.md", "core-input.md", "core-fs.md"):
            self.assertEqual(table[name], ["/*.go"], name)
            self.assertTrue(self.read(name).startswith('---\npaths:\n  - "/*.go"\n---\n<!-- GENERATED v1'), name)

    def test_nested_only_module_table_has_any_depth_core_globs(self):
        # no go.mod at the project root: the only module sits in svc/
        self.go_project("svc/go.mod", "svc/internal/x.go", "svc/cmd/app/main.go", root_mod=False)
        self.assertFalse(os.path.exists(os.path.join(self.proj, "go.mod")))
        table = self.fetch()
        # every core glob starts with `**/`, so svc/internal/x.go and svc/cmd/app/main.go match
        # (the matching itself is pinned by core/go/globs TestCoreGoRowLoadsOn)
        self.assertEqual(table["core-writes.md"], ["**/internal/**/*.go", "**/cmd/**/*.go"])
        self.assertEqual(table["core-time.md"], ["**/internal/**/*.go"])
        self.assertEqual(table["core-input.md"], ["**/internal/**/*.go"])
        self.assertEqual(table["go-errors.md"], self.CODE)


class Modes(Base):
    def test_output_files_follow_the_umask_not_the_temp_file_mode(self):
        self.base_config()
        old = os.umask(0o022)
        try:
            r = self.fr()
        finally:
            os.umask(old)
        self.assertEqual(r.returncode, 0, r.stderr)
        # mkstemp makes 0600; the files must be 0666 & ~umask like any other written file
        for name in ("core-time.md", "glob-table.json"):
            mode = os.stat(os.path.join(self.proj, ".claude/rules", name)).st_mode & 0o777
            self.assertEqual(mode, 0o644, name)


unittest.main(argv=["fetch-rules-test"], verbosity=int(os.environ.get("FETCH_RULES_VERBOSITY", "1")))
PY
