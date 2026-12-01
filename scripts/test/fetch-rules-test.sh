#!/bin/sh
# Tests for core/scripts/fetch-rules. Builds a throwaway git repo as the playbook
# fixture (names and rules invented for the test) and runs the script against it:
# local checkout (BUENZLI_CHECKOUT), local path, file:// URL, --check, overrides, errors.
# Usage: scripts/test/fetch-rules-test.sh   Exit 0 when every case passes.
set -eu
here=$(cd "$(dirname "$0")/.." && pwd)
export FETCH_RULES="$here/../core/scripts/fetch-rules"
exec python3 -I - <<'PY'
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
        for rel, text in FILES.items():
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
    def tearDownClass(cls):
        shutil.rmtree(cls.tmp, ignore_errors=True)

    def setUp(self):
        self.proj = tempfile.mkdtemp(dir=self.tmp)
        self.cache = tempfile.mkdtemp(dir=self.tmp)
        self.env = {"XDG_CACHE_HOME": self.cache}

    def config(self, text):
        os.makedirs(os.path.join(self.proj, ".claude"), exist_ok=True)
        with open(os.path.join(self.proj, ".claude/buenzli.toml"), "w") as f:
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
            f.write("<!-- GENERATED v1 by mix guardrails.rules_sync; x. Sources, in order:\n  a b c\n-->\n")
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
        self.config(f'repo = "{self.repo}"\nref = "{self.sha}"\nstacks = ["elixir"]\n')
        r = self.fr()
        self.assertEqual(r.returncode, 2)
        self.assertIn("mix guardrails.rules_sync", r.stderr)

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
        self.assertIn("no globs row for stack 'android'", r.stderr)

    def test_bad_argv(self):
        self.base_config()
        self.assertEqual(self.fr("--nope").returncode, 2)


class CoreOnly(Base):
    """Elixir project: core rules alone (`stacks = []`, `core_stack = "elixir"`)."""

    def core_config(self, extra="", stacks="[]", core_stack='core_stack = "elixir"\notp_app = "shop"\n', repo=None, ref=None):
        self.config(f'repo = "{repo or self.repo}"\nref = "{ref or self.sha}"\nstacks = {stacks}\n{core_stack}{extra}')

    def mix_files(self):
        d = os.path.join(self.proj, ".claude/rules")
        os.makedirs(d, exist_ok=True)
        with open(os.path.join(d, "liveview.md"), "w") as f:
            f.write('---\npaths:\n  - "lib/my_app_web/**"\n---\n<!-- GENERATED v1 by mix guardrails.rules_sync; do not edit. Sources, in order:\n  house - rules/house/liveview.md\n-->\n\nx\n')
        with open(os.path.join(d, "glob-table.json"), "w") as f:
            json.dump({"liveview.md": ["lib/my_app_web/**"]}, f)

    def test_writes_only_core_files_with_the_stack_row(self):
        self.core_config()
        r = self.fr()
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertEqual(self.rules(), ["core-input.md", "core-time.md", "glob-table.json"])
        t = self.read("core-time.md")
        self.assertTrue(t.startswith('---\npaths:\n  - "lib/shop/**"\n---\n<!-- GENERATED v1 by core/scripts/fetch-rules; '), t)
        self.assertIn(f"  agent-buenzli {self.sha} core/rules/core-time.md\n-->", t)
        self.assertEqual(json.loads(self.read("glob-table.json")), {
            "core-time.md": ["lib/shop/**"], "core-input.md": ["lib/shop/**", "test/**"]})
        self.assertEqual(os.listdir(os.path.join(self.cache, "agent-buenzli", self.sha, "core")), ["rules"])
        self.assertFalse(os.path.isdir(os.path.join(self.cache, "agent-buenzli", self.sha, "stacks")))

    def test_keeps_the_table_entries_of_the_mix_task_and_leaves_its_files(self):
        self.mix_files()
        self.core_config()
        self.assertEqual(self.fr().returncode, 0)
        self.assertEqual(json.loads(self.read("glob-table.json")), {
            "liveview.md": ["lib/my_app_web/**"],
            "core-time.md": ["lib/shop/**"], "core-input.md": ["lib/shop/**", "test/**"]})
        self.assertIn("rules_sync", self.read("liveview.md"))
        self.assertEqual(self.fr("--check").returncode, 0)

    def test_check_clean_and_drifted(self):
        self.core_config()
        self.assertEqual(self.fr().returncode, 0)
        r = self.fr("--check")
        self.assertEqual((r.returncode, r.stdout.strip()), (0, "rules: generated files are up to date"))
        with open(os.path.join(self.proj, ".claude/rules/core-time.md"), "a") as f:
            f.write("edit\n")
        r = self.fr("--check")
        self.assertEqual(r.returncode, 1)
        self.assertIn("core-time.md is changed", r.stdout)
        os.remove(os.path.join(self.proj, ".claude/rules/core-input.md"))
        self.assertIn("core-input.md is missing", self.fr("--check").stdout)
        self.fr()
        os.remove(os.path.join(self.proj, ".claude/rules/glob-table.json"))
        self.assertIn("glob-table.json is missing", self.fr("--check").stdout)

    def test_override_applies(self):
        self.core_config(extra='[overrides."core-time.md"]\npaths = ["src/**"]\n')
        self.assertEqual(self.fr().returncode, 0)
        self.assertEqual(json.loads(self.read("glob-table.json"))["core-time.md"], ["src/**"])

    def test_core_stack_needs_empty_stacks(self):
        self.core_config(stacks='["android"]')
        r = self.fr()
        self.assertEqual(r.returncode, 2)
        self.assertIn("only with `stacks = []`", r.stderr)
        self.assertEqual(self.rules(), [])

    def test_core_stack_needs_otp_app_and_otp_app_needs_core_stack(self):
        self.core_config(core_stack='core_stack = "elixir"\n')
        r = self.fr()
        self.assertEqual((r.returncode, "otp_app =" in r.stderr), (2, True))
        self.core_config(core_stack='core_stack = "elixir"\notp_app = "Bad-Name"\n')
        self.assertEqual(self.fr().returncode, 2)
        self.core_config(core_stack='otp_app = "shop"\n')
        r = self.fr()
        self.assertEqual((r.returncode, "only with `core_stack`" in r.stderr), (2, True))

    def test_core_stack_needs_core(self):
        self.core_config(core_stack='core_stack = "elixir"\notp_app = "shop"\ncore = false\n')
        r = self.fr()
        self.assertEqual(r.returncode, 2)
        self.assertIn("needs `core = true`", r.stderr)

    def test_unknown_core_stack_is_named(self):
        self.core_config(core_stack='core_stack = "cobol"\notp_app = "shop"\n')
        r = self.fr()
        self.assertEqual(r.returncode, 2)
        self.assertIn("'cobol'", r.stderr)

    def test_empty_stacks_without_core_stack_is_refused(self):
        self.core_config(core_stack="")
        self.assertEqual(self.fr().returncode, 2)

    def test_modules_are_refused(self):
        self.core_config(extra='[modules]\nelixir = ["oban"]\n')
        self.assertEqual(self.fr().returncode, 2)

    def test_stacks_elixir_still_points_at_the_mix_task_and_core_stack(self):
        self.core_config(stacks='["elixir"]', core_stack="")
        r = self.fr()
        self.assertEqual(r.returncode, 2)
        self.assertIn("mix guardrails.rules_sync", r.stderr)
        self.assertIn("core_stack", r.stderr)

    def test_missing_row_names_the_gap(self):
        copy = os.path.join(self.tmp, "pb3")
        shutil.rmtree(copy, ignore_errors=True)
        shutil.copytree(self.repo, copy)
        p = os.path.join(copy, "core/rules/README.md")
        with open(p) as f:
            text = f.read().replace("| Elixir |", "| Other |")
        with open(p, "w") as f:
            f.write(text)
        run(["git", "commit", "-q", "-am", "no row"], copy)
        sha = run(["git", "rev-parse", "HEAD"], copy).stdout.strip()
        self.core_config(ref=sha)
        r = self.fr(env={"BUENZLI_CHECKOUT": copy})
        self.assertEqual(r.returncode, 2)
        self.assertIn("no globs row for stack 'elixir'", r.stderr)
        self.assertEqual(self.rules(), [])


    def test_a_core_file_without_a_column_is_refused_unless_overridden(self):
        copy = os.path.join(self.tmp, "pb-nocol")
        shutil.rmtree(copy, ignore_errors=True)
        shutil.copytree(self.repo, copy)
        with open(os.path.join(copy, "core/rules/core-extra.md"), "w") as f:
            f.write('---\npaths:\n  - "lib/my_app/**"\n---\n# Extra\n')
        run(["git", "add", "-A"], copy)
        run(["git", "commit", "-q", "-m", "extra"], copy)
        sha = run(["git", "rev-parse", "HEAD"], copy).stdout.strip()
        self.core_config(ref=sha)
        r = self.fr(env={"BUENZLI_CHECKOUT": copy})
        self.assertEqual(r.returncode, 2)
        self.assertIn("core-extra.md", r.stderr)
        self.assertIn("Globs per stack", r.stderr)
        self.assertEqual(self.rules(), [])
        self.base_config(ref=sha)  # the same in multi-stack mode
        self.assertEqual(self.fr(env={"BUENZLI_CHECKOUT": copy}).returncode, 2)
        self.core_config(ref=sha, extra='[overrides."core-extra.md"]\npaths = ["lib/shop/x/**"]\n')
        r = self.fr(env={"BUENZLI_CHECKOUT": copy})
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn('"lib/shop/x/**"', self.read("core-extra.md"))

    def test_a_file_of_another_generator_is_never_overwritten_or_checked(self):
        self.mix_files()
        with open(os.path.join(self.proj, ".claude/rules/core-time.md"), "w") as f:
            f.write("<!-- GENERATED v1 by mix guardrails.rules_sync; do not edit. Sources, in order:\n  house - x.md\n-->\n\nmine\n")
        self.core_config()
        for args in ((), ("--check",)):
            r = self.fr(*args)
            self.assertEqual(r.returncode, 2)
            self.assertIn("core-time.md", r.stderr)
            self.assertIn("mix guardrails.rules_sync", r.stderr)
        self.assertIn("mine", self.read("core-time.md"))
        self.assertNotIn("core-input.md", self.rules())

    def test_umbrella_without_overrides_warns_and_with_them_does_not(self):
        with open(os.path.join(self.proj, "mix.exs"), "w") as f:
            f.write("defmodule Umb.MixProject do\n  def project, do: [apps_path: \"apps\"]\nend\n")
        self.core_config()
        r = self.fr()
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("warning", r.stderr)
        self.assertIn("apps_path", r.stderr)
        self.assertEqual(self.fr("--check").returncode, 0)
        self.core_config(extra='[overrides."core-time.md"]\npaths = ["apps/shop/lib/**"]\n')
        r = self.fr()
        self.assertIn("core-input.md", r.stderr)
        self.assertNotIn("core-time.md", r.stderr)
        self.core_config(extra='[overrides."core-time.md"]\npaths = ["apps/shop/lib/**"]\n'
                               '[overrides."core-input.md"]\npaths = ["apps/shop/lib/**"]\n')
        r = self.fr()
        self.assertEqual((r.returncode, "warning" in r.stderr), (0, False))
        with open(os.path.join(self.proj, "mix.exs"), "w") as f:
            f.write("defmodule Shop.MixProject do\n  # apps_path: \"apps\" (not an umbrella)\n  def project, do: []\nend\n")
        self.core_config()
        self.assertEqual("warning" in self.fr().stderr, False)
        os.remove(os.path.join(self.proj, "mix.exs"))
        self.core_config()
        self.assertEqual("warning" in self.fr().stderr, False)

    def test_my_app_in_a_rule_body_is_left_alone(self):
        copy = os.path.join(self.tmp, "pb-body")
        shutil.rmtree(copy, ignore_errors=True)
        shutil.copytree(self.repo, copy)
        with open(os.path.join(copy, "core/rules/core-time.md"), "a") as f:
            f.write("\nSee `lib/my_app/clock.ex`.\n")
        run(["git", "commit", "-q", "-am", "body"], copy)
        sha = run(["git", "rev-parse", "HEAD"], copy).stdout.strip()
        self.core_config(ref=sha)
        self.assertEqual(self.fr(env={"BUENZLI_CHECKOUT": copy}).returncode, 0)
        t = self.read("core-time.md")
        self.assertIn("See `lib/my_app/clock.ex`.", t)
        self.assertTrue(t.startswith('---\npaths:\n  - "lib/shop/**"\n---\n'))

    def test_a_skip_override_prunes_the_stale_file_and_spares_the_mix_files(self):
        self.mix_files()
        self.core_config()
        self.assertEqual(self.fr().returncode, 0)
        self.core_config(extra='[overrides."core-input.md"]\nskip = true\n')
        r = self.fr()
        self.assertEqual(r.returncode, 0, r.stderr)
        self.assertIn("deleted .claude/rules/core-input.md", r.stderr)
        self.assertEqual(self.rules(), ["core-time.md", "glob-table.json", "liveview.md"])
        self.assertEqual(sorted(json.loads(self.read("glob-table.json"))), ["core-time.md", "liveview.md"])

    def test_checkout_refuses_dirty_core_rules_but_allows_dirty_stacks(self):
        pb = self.copy("co-core-dirty")
        with open(os.path.join(pb, "stacks/android/rules/testing.md"), "a") as f:
            f.write("local edit\n")
        self.core_config()
        r = self.fr(env={"BUENZLI_CHECKOUT": pb})
        self.assertEqual(r.returncode, 0, r.stderr)
        with open(os.path.join(pb, "core/rules/core-time.md"), "a") as f:
            f.write("local edit\n")
        r = self.fr(env={"BUENZLI_CHECKOUT": pb})
        self.assertEqual(r.returncode, 2)
        self.assertIn("uncommitted changes", r.stderr)

    def copy(self, name):
        dest = os.path.join(self.tmp, name)
        shutil.rmtree(dest, ignore_errors=True)
        shutil.copytree(self.repo, dest)
        return dest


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
        cfg = os.path.join(self.proj, ".claude/buenzli.toml")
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
        self.write_rule("other.md", b"<!-- GENERATED v2 by mix guardrails.rules_sync; x\n-->\n")
        r = self.fr()
        self.assertEqual(r.returncode, 2)
        self.assertIn("other.md", r.stderr)

    def test_write_deletes_own_generated_files_no_longer_configured(self):
        self.write_rule("android-old.md", b"<!-- GENERATED v1 by core/scripts/fetch-rules; x. Sources, in order:\n  a b c\n-->\n")
        self.write_rule("theirs.md", b"<!-- GENERATED v1 by mix guardrails.rules_sync; x\n-->\n")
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


def load_module():
    import importlib.machinery, importlib.util
    loader = importlib.machinery.SourceFileLoader("fetch_rules_mod", SCRIPT)
    mod = importlib.util.module_from_spec(importlib.util.spec_from_loader("fetch_rules_mod", loader))
    loader.exec_module(mod)
    return mod


def tiny_repo(tmp):
    repo = os.path.join(tmp, "pb")
    os.makedirs(os.path.join(repo, "core"))
    with open(os.path.join(repo, "core", "a.md"), "w") as f:
        f.write("x\n")
    run(["git", "init", "-q", "-b", "main"], repo)
    run(["git", "add", "-A"], repo)
    run(["git", "commit", "-q", "-m", "c"], repo)
    return repo, run(["git", "rev-parse", "HEAD"], repo).stdout.strip()


class Races(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.tmp, True)
        self.old_cache = os.environ.get("XDG_CACHE_HOME")
        os.environ["XDG_CACHE_HOME"] = os.path.join(self.tmp, "cache")
        self.addCleanup(self.restore)

    def restore(self):
        if self.old_cache is None:
            os.environ.pop("XDG_CACHE_HOME", None)
        else:
            os.environ["XDG_CACHE_HOME"] = self.old_cache

    def test_the_stamp_exists_before_the_folder_is_moved_into_place(self):
        mod = load_module()
        repo, sha = tiny_repo(self.tmp)
        real, seen = mod.os.rename, []

        def spying(src, dst):
            seen.append(os.path.isfile(mod.stamp_path(os.path.dirname(dst), "core")))
            real(src, dst)

        mod.os.rename = spying
        try:
            dest = mod.fetch(repo, sha, ["core"])
        finally:
            mod.os.rename = real
        self.assertEqual(seen, [True], "a folder must never be visible without its stamp")
        self.assertTrue(mod.cache_ok(dest, "core"))

    def test_a_winner_with_wrong_content_is_an_error_not_a_cache_hit(self):
        mod = load_module()
        repo, sha = tiny_repo(self.tmp)
        real = mod.os.rename

        def racing(src, dst):
            os.makedirs(dst)  # the other process "wins" with other content
            with open(os.path.join(dst, "a.md"), "w") as f:
                f.write("tampered\n")
            raise OSError(39, "Directory not empty")

        mod.os.rename = racing
        try:
            with self.assertRaises(mod.Error):
                mod.fetch(repo, sha, ["core"])
        finally:
            mod.os.rename = real

    def test_a_lost_rename_race_uses_the_winners_directory(self):
        import importlib.machinery, importlib.util
        loader = importlib.machinery.SourceFileLoader("fetch_rules_mod", SCRIPT)
        spec = importlib.util.spec_from_loader("fetch_rules_mod", loader)
        mod = importlib.util.module_from_spec(spec)
        loader.exec_module(mod)
        tmp = tempfile.mkdtemp()
        try:
            repo = os.path.join(tmp, "pb")
            os.makedirs(os.path.join(repo, "core"))
            with open(os.path.join(repo, "core/x.md"), "w") as f:
                f.write("x\n")
            run(["git", "init", "-q", "-b", "main"], repo)
            run(["git", "add", "-A"], repo)
            run(["git", "commit", "-q", "-m", "c"], repo)
            sha = run(["git", "rev-parse", "HEAD"], repo).stdout.strip()
            cache = os.path.join(tmp, "cache")
            os.environ["XDG_CACHE_HOME"] = cache
            real = os.rename

            def racing(src, dst):
                shutil.copytree(src, dst)  # the other process wins
                raise OSError(39, "Directory not empty")

            mod.os.rename = racing
            try:
                dest = mod.fetch(repo, sha, ["core"])
            finally:
                mod.os.rename = real
            self.assertTrue(os.path.isdir(os.path.join(dest, "core")))
        finally:
            shutil.rmtree(tmp, ignore_errors=True)


unittest.main(argv=["fetch-rules-test"], verbosity=1)
PY
