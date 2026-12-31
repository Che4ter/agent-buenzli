package mixrefresh

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/fetchrules"
	"github.com/Che4ter/agent-buenzli/core/go/refresh"
	"github.com/Che4ter/agent-buenzli/core/go/refresh/refreshtest"
	"github.com/Che4ter/agent-buenzli/core/go/refreshplan"
	"github.com/Che4ter/agent-buenzli/stacks/elixir/hooks/mixscan"
)

const (
	branch    = "buenzli/refresh-v0.8.0"
	pinned    = `{:buenzli_elixir, git: "x", tag: "v0.7.0"}`
	ignores   = "ignored.txt\ndeps/\n_build/\nlocal-elixir\nmise.local.toml\n"
	changelog = "# Changelog\n\n## v0.8.0\n"
	miseToml  = "[tools]\nelixir = \"1.20\"\n"
)

// call is the start of a fake tool: one line of the log per call, with the variables the tests read.
const call = `#!/bin/sh
echo "$TOOL $*|$PWD|trust=$MISE_TRUSTED_CONFIG_PATHS|bin=$BUENZLI_BIN|unverified=$BUENZLI_BIN_UNVERIFIED|prompt=$GIT_TERMINAL_PROMPT|lock=$MIX_OS_CONCURRENCY_LOCK|dump=$ERL_CRASH_DUMP_BYTES|auto=$MISE_EXEC_AUTO_INSTALL" >>"$FAKE_LOG"
`

// fakeMix follows the variables of the real one. $FAKE_DO is code to run in a task, $FAKE_NEEDS a file
// without which it does not start, local-elixir its version in a folder. In $FAKE_USER, the user's
// folder, it leaves a crash dump as a killed BEAM does, unless ERL_CRASH_DUMP_BYTES is 0.
const fakeMix = `
if [ "$PWD" = "$FAKE_USER" ] && [ "$ERL_CRASH_DUMP_BYTES" != 0 ]; then echo dump >erl_crash.dump; fi
if [ -n "$FAKE_NEEDS" ] && [ ! -f "$FAKE_NEEDS" ]; then echo "No version is set"; exit 126; fi
if [ "$1" = --version ]; then
  version=1.20.5
  [ -f local-elixir ] && version=$(cat local-elixir)
  [ "$version" = none ] && printf 'Erlang/OTP 29\nwhat?\n' && exit 0
  printf 'started in %s\nErlang/OTP 29 [erts-17.0]\n\nMix %s\n' "$PWD" "$version"
  exit 0
fi
fail() { echo compiling; printf '** (Mix) %s\n  a hint\n' "$1" >&2; exit 1; }
eval "$FAKE_DO"
[ -z "$MIX_ENV$MIX_TARGET" ] || fail "no such task"
[ -z "$GIT_DIR" ] || fail "another repository"
case $(cat "${MIX_EXS:-${FAKE_PIN:-mix.exs}}") in *v0.8.0*) ;; *) fail "the pin did not move" ;; esac
deps=${MIX_DEPS_PATH:-deps}
build=${MIX_BUILD_PATH:-${MIX_BUILD_ROOT:-_build}}
case $1 in
deps.update)
  [ "$2" = buenzli_elixir ] || fail "$2"
  mkdir -p "$deps/buenzli_elixir" "$build"
  echo new >"$build/new"
  printf '# Changelog\n\n## v0.8.0\n' >"$deps/buenzli_elixir/CHANGELOG.md"
  lock=$(sed '/buenzli_elixir/s/v0.7.0/v0.8.0/' mix.lock)
  echo "$lock" >mix.lock ;;
deps.get) ;;
buenzli.rules_sync)
  if [ "$2" = --convert ]; then
    echo 'stacks = ["elixir"]' >buenzli.toml
    printf 'Compiling 3 files (.ex)\nbuenzli.toml: 1 entries became short\n  a.md: kept\n'
    exit 0
  fi
  grep -q elixir.files buenzli.toml 2>/dev/null && fail "the list is there"
  echo two >.claude/rules/a.md
  rm .claude/rules/b.md
  echo '{}' >.claude/rules/glob-table.json ;;
*) fail "$1" ;;
esac
`

// fakeMise manages Elixir where a configuration file is. $FAKE_TRUST is what "trust --show" prints
// (none: it fails), $FAKE_ENV what "env" prints. "exec" writes mise.lock, as an installation does,
// unless the automatic installation of "exec" is off.
const fakeMise = `
case "$1 $2" in
"trust --show") [ -n "$FAKE_TRUST" ] || exit 1; printf "$FAKE_TRUST"; echo "a script: untrusted" >&2; [ -z "$FAKE_TRUST_FAILS" ] ;;
"ls --current") if [ -f mise.toml ] || [ -f mise.local.toml ]; then echo '[{"version":"1.20"}]'; else echo '[]'; fi ;;
"which mix") ;;
"env --json") [ "$MISE_QUIET" = 1 ] || echo "mise WARN a notice"; echo loading >&2; echo "${FAKE_ENV:-{\}}"; [ -z "$FAKE_ENV_FAILS" ] ;;
"exec --") [ "$MISE_EXEC_AUTO_INSTALL" = false ] || echo installed >>mise.lock; shift 2; exec "$@" ;;
*) exit 9 ;;
esac
`

// repo is a Mix project in the repository of refreshtest.Fixture, and the fake tools on PATH.
type repo struct {
	top, root string
	temp      string // the temp folder of the refreshes
	bin       string
	log       string
}

func put(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

// newRepo commits files, over the ones every project here has, in the folder rel of the repository. The
// user's deps and _build are there and ignored.
func newRepo(t *testing.T, rel string, files map[string]string) repo {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake mix and mise are sh scripts")
	}
	top := refreshtest.Fixture(t)
	r := repo{top: top, root: filepath.Join(top, rel), temp: t.TempDir(), bin: t.TempDir()}
	r.log = filepath.Join(r.bin, "log")
	for _, tool := range []string{"sh", "git", "cat", "sed", "mkdir", "rm", "sleep", "head", "tr"} {
		path, err := exec.LookPath(tool)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(r.bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
	put(t, filepath.Join(r.bin, "mix"), strings.Replace(call, "$TOOL", "mix", 1)+fakeMix, 0o700)
	t.Setenv("PATH", r.bin)
	t.Setenv("FAKE_LOG", r.log)
	t.Setenv("FAKE_USER", r.root)
	for _, name := range slices.Concat(placeVars, modeVars, []string{miseTrustVar, binaryVar, "BUENZLI_BIN_UNVERIFIED", "MISE_QUIET", "MISE_EXEC_AUTO_INSTALL", "ERL_CRASH_DUMP_BYTES"}) {
		t.Setenv(name, "")
	}
	all := map[string]string{
		".gitignore": ignores, mixExs: deps(pinned), mixLock: lockText(lockOwn, lockJason),
		".claude/rules/a.md": "one\n", ".claude/rules/b.md": "gone in v0.8.0\n", ".claude/rules/own.md": "mine\n",
	}
	maps.Copy(all, files)
	r.commit(t, all)
	put(t, filepath.Join(r.root, "deps", mixscan.Dependency, "CHANGELOG.md"), "the user's\n", 0o600)
	put(t, filepath.Join(r.root, "_build", "old"), "the user's\n", 0o600)
	return r
}

func (r repo) mise(t *testing.T) {
	t.Helper()
	put(t, filepath.Join(r.bin, "mise"), strings.Replace(call, "$TOOL", "mise", 1)+fakeMise, 0o700)
}

// commit writes files below the project and commits them and nothing else.
func (r repo) commit(t *testing.T, files map[string]string) {
	t.Helper()
	names := slices.Sorted(maps.Keys(files))
	for _, name := range names {
		put(t, filepath.Join(r.root, filepath.FromSlash(name)), files[name], 0o600)
	}
	refreshtest.Git(t, r.root, append([]string{"add", "--"}, names...)...)
	refreshtest.Git(t, r.root, append([]string{"commit", "-q", "-m", "project", "--"}, names...)...)
}

func (r repo) options() refresh.Options {
	return refresh.Options{Version: "0.8.0", TempDir: r.temp, Movers: map[string]refresh.Mover{"elixir": Mover{}}}
}

// run is one refresh of r; it checks that nothing of the user's changed and nothing is left.
func (r repo) run(t *testing.T, ctx context.Context, o refresh.Options) (refresh.Result, string, error) {
	t.Helper()
	check := refreshtest.Watch(t, r.top, r.temp)
	var stderr strings.Builder
	res, err := o.Run(ctx, r.root, &stderr)
	check(res.Branch)
	return res, stderr.String(), err
}

// calls are the log lines of the fake tools, as the fields between "|".
func (r repo) calls(t *testing.T) [][]string {
	t.Helper()
	data, err := os.ReadFile(r.log)
	if err != nil {
		t.Fatal(err)
	}
	var out [][]string
	for line := range strings.Lines(string(data)) {
		out = append(out, strings.Split(strings.TrimSuffix(line, "\n"), "|"))
	}
	return out
}

// noTask fails when a Mix task ran.
func (r repo) noTask(t *testing.T) {
	t.Helper()
	if _, err := os.Stat(r.log); errors.Is(err, os.ErrNotExist) {
		return
	}
	for _, c := range r.calls(t) {
		if strings.HasPrefix(c[0], "mix ") && c[0] != "mix --version" {
			t.Errorf("%s ran, want no Mix task", c[0])
		}
	}
}

func rules(names ...string) []string {
	for i, name := range names {
		names[i] = ".claude/rules/" + name
	}
	return names
}

func TestMoveMakesTheBranch(t *testing.T) {
	r := newRepo(t, ".", nil)
	got, stderr, err := r.run(t, t.Context(), r.options())
	want := refresh.Result{
		Branch: branch, Base: strings.TrimSpace(refreshtest.Git(t, r.top, "rev-parse", "HEAD")), Old: oldTag, New: newTag,
		BaseBranch: strings.TrimSpace(refreshtest.Git(t, r.top, "symbolic-ref", "--short", "HEAD")),
		Files:      append(rules("a.md", "b.md", "glob-table.json"), mixExs, mixLock),
		Notes:      []string{"Rule files changed by hand are rewritten on this branch, and the command cannot name them: read the diff of .claude/rules"},
		Changelog:  []byte(changelog),
	}
	if diff := cmp.Diff(want, got); err != nil || diff != "" {
		t.Fatalf("Run error %v, result (-want +got):\n%s", err, diff)
	}
	show := func(name string) string { return refreshtest.Git(t, r.top, "show", branch+":"+name) }
	if diff := cmp.Diff(strings.Replace(deps(pinned), oldTag, newTag, 1), show(mixExs)); diff != "" {
		t.Errorf("mix.exs of the branch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(lockText(strings.Replace(lockOwn, oldTag, newTag, 1), lockJason), show(mixLock)); diff != "" {
		t.Errorf("mix.lock of the branch (-want +got):\n%s", diff)
	}
	if want := "running mix deps.update buenzli_elixir\nrunning mix deps.get\nrunning mix buenzli.rules_sync\n"; stderr != want {
		t.Errorf("stderr = %q, want %q", stderr, want)
	}
}

// TestListIsConverted: the branch holds the config in the form the new version reads, and the report
// says what the conversion printed.
func TestListIsConverted(t *testing.T) {
	r := newRepo(t, ".", map[string]string{"buenzli.toml": "stacks = [\"elixir\"]\notp_app = \"demo\"\n[[elixir.files]]\nname = \"a.md\"\nsources = [\"stacks/elixir/rules/a.md\"]\n"})
	got, _, err := r.run(t, t.Context(), r.options())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(got.Files, "buenzli.toml") {
		t.Errorf("Files = %q, want buenzli.toml among them", got.Files)
	}
	if diff := cmp.Diff([]string{"buenzli.toml: 1 entries became short", "a.md: kept"}, got.Notes[1:]); diff != "" {
		t.Errorf("notes after the first (-want +got):\n%s", diff)
	}
	if text := refreshtest.Git(t, r.top, "show", branch+":buenzli.toml"); text != "stacks = [\"elixir\"]\n" {
		t.Errorf("buenzli.toml of the branch = %q", text)
	}
}

func TestUnknownChecksAreANote(t *testing.T) {
	r := newRepo(t, ".", map[string]string{"config/.credo.exs": "# Buenzli.Credo\n"})
	t.Setenv("FAKE_DO", `[ "$1" = deps.get ] && mkdir -p deps/buenzli_elixir/stacks/elixir/checks && `+
		`echo '{Module.concat(g, NewCheck), []}' >deps/buenzli_elixir/stacks/elixir/checks/config.credo.exs.example`)
	got, _, err := r.run(t, t.Context(), r.options())
	if err != nil || len(got.Notes) != 2 || !strings.Contains(got.Notes[1], "config/.credo.exs does not name: NewCheck. ") {
		t.Errorf("Run notes = %q, %v, want one that names NewCheck", got.Notes, err)
	}
}

func TestNoChangelogIsANote(t *testing.T) {
	r := newRepo(t, ".", nil)
	t.Setenv("FAKE_DO", `[ "$1" = buenzli.rules_sync ] && rm deps/buenzli_elixir/CHANGELOG.md`)
	got, _, err := r.run(t, t.Context(), r.options())
	if err != nil || got.Changelog != nil || len(got.Notes) != 2 || !strings.HasPrefix(got.Notes[1], "The upgrading sections could not be read: ") {
		t.Errorf("Run = %+v, %v, want the branch and a note", got, err)
	}
	t.Run("over the cap", func(t *testing.T) {
		r := newRepo(t, ".", nil)
		t.Setenv("FAKE_DO", `[ "$1" = buenzli.rules_sync ] && head -c 4194305 /dev/zero >deps/buenzli_elixir/CHANGELOG.md`)
		got, _, err := r.run(t, t.Context(), r.options())
		if err != nil || got.Changelog != nil || len(got.Notes) != 2 {
			t.Errorf("Run = %d bytes of CHANGELOG, notes %q, %v, want none and two notes (cap %d)", len(got.Changelog), got.Notes, err, fetchrules.MaxChangelog)
		}
	})
}

// `mise exec` installs what is missing and can rewrite mise.lock, and a BEAM that outlives a killed
// refresh writes erl_crash.dump: neither in the user's folder.
func TestChildrenWriteNothingInTheUsersFolder(t *testing.T) {
	files := map[string]string{"mise.toml": miseToml, "mise.lock": "# the user's\n"}
	t.Run("a refresh", func(t *testing.T) {
		r := newRepo(t, ".", files)
		r.mise(t)
		// an installation the user's own environment asks for is off there, too
		t.Setenv("MISE_EXEC_AUTO_INSTALL", "true")
		// nor the size of a dump the user's environment allows
		t.Setenv("ERL_CRASH_DUMP_BYTES", "-1")
		if got, _, err := r.run(t, t.Context(), r.options()); err != nil || got.Branch != branch {
			t.Errorf("Run = %+v, %v, want the branch", got, err)
		}
		// also for the children that install nothing today, such as `mise trust --show`
		inUser := 0
		for _, c := range r.calls(t) {
			// in the temporary worktree too: ERL_CRASH_DUMP can name a file of the user's
			if got := c[len(c)-2]; got != "dump=0" {
				t.Errorf("%s in %s has %q, want %q", c[0], c[1], got, "dump=0")
			}
			if c[1] != r.root {
				continue
			}
			inUser++
			if got := c[len(c)-1]; got != "auto=false" {
				t.Errorf("%s in the user's folder has %q, want %q", c[0], got, "auto=false")
			}
		}
		if inUser == 0 {
			t.Error("no child ran in the user's folder")
		}
	})
	t.Run("a refusal", func(t *testing.T) {
		r := newRepo(t, ".", files)
		r.mise(t)
		put(t, filepath.Join(r.root, "local-elixir"), "1.19.0\n", 0o600)
		r.refusedRun(t, "a checkout of HEAD has", mixExs)
	})
}

// The tag is at the target only in the working tree: the commit counts.
func TestTagOnlyInWorkingTree(t *testing.T) {
	r := newRepo(t, ".", nil)
	put(t, filepath.Join(r.root, mixExs), strings.Replace(deps(pinned), oldTag, newTag, 1)+"# mine\n", 0o600)
	got, _, err := r.run(t, t.Context(), r.options())
	if err != nil || got.Old != oldTag || !slices.Equal(got.Dirty, []string{mixExs}) {
		t.Errorf("Run = %+v, %v, want a move from %s with mix.exs named as uncommitted", got, err, oldTag)
	}
}

func TestMixExsNotCommitted(t *testing.T) {
	for _, tc := range []struct{ name, committed, untracked string }{
		{"the root's", "README.md", mixExs},
		{"an app's", mixExs, "apps/web/mix.exs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRepo(t, ".", map[string]string{mixExs: umbrella, "apps/README.md": "x\n"})
			if tc.committed != mixExs {
				refreshtest.Git(t, r.top, "rm", "-q", mixExs)
				refreshtest.Git(t, r.top, "commit", "-q", "-m", "no mix.exs", "--", mixExs)
			}
			put(t, filepath.Join(r.root, filepath.FromSlash(tc.untracked)), deps(pinned), 0o600)
			res, _, err := r.run(t, t.Context(), r.options())
			var refused *refresh.Refused
			if !errors.As(err, &refused) || !strings.Contains(refused.Reason, "HEAD holds no agent-buenzli pin") || len(refused.Steps) == 0 {
				t.Errorf("Run = %+v, %v, want a refusal with steps", res, err)
			}
			r.noTask(t)
		})
	}
}

// refusedRun is one refresh of r that must be refused before a Mix task runs.
func (r repo) refusedRun(t *testing.T, reason, file string) {
	t.Helper()
	_, _, err := r.run(t, t.Context(), r.options())
	checkRefused(t, "Run", err, reason, file)
	r.noTask(t)
}

func TestTwoPinsChangeNothing(t *testing.T) {
	r := newRepo(t, ".", map[string]string{mixExs: deps(pinned + ", " + pinned)})
	r.refusedRun(t, "2 :buenzli_elixir dependencies", mixExs)
}

// A lock file, deps or _build elsewhere is not in the temporary copy, or not where it is read.
func TestMovedPlacesAreRefused(t *testing.T) {
	for _, tc := range []struct{ option, name string }{
		{`lockfile: "../mix.lock"`, "lockfile"},
		{`deps_path: "/shared/deps"`, "deps_path"},
		{`build_path: "/shared/build"`, "build_path"},
		{`{ :lockfile , "x.lock"}`, "lockfile"},
		{`"lockfile": "x.lock"`, "lockfile"},
		{`"deps_path": "x"`, "deps_path"},
		{`{:"build_path", "x"}`, "build_path"},
	} {
		t.Run(tc.option, func(t *testing.T) {
			text := strings.Replace(deps(pinned), "app: :demo", "app: :demo, "+tc.option, 1)
			_, found, err := readPin(t.Context(), refreshplan.Dir(project(t, map[string]string{mixExs: text})), newTag)
			if found {
				t.Error("readPin found the pin, want a refusal")
			}
			checkRefused(t, "readPin", err, "mix.exs has the option "+tc.name+":", mixExs)
		})
	}
	t.Run("in the root, the pin in an app", func(t *testing.T) {
		root := project(t, map[string]string{mixExs: strings.Replace(umbrella, `"apps"`, `"apps", lockfile: "x"`, 1), "apps/web/mix.exs": deps(pinned)})
		_, _, err := readPin(t.Context(), refreshplan.Dir(root), newTag)
		checkRefused(t, "readPin", err, "mix.exs has the option lockfile:", "apps/web/mix.exs")
	})
	t.Run("in an app, a comment and another name", func(t *testing.T) {
		root := project(t, map[string]string{
			mixExs:             "# lockfile: \"x\", \"deps_path\": 1\n" + strings.Replace(umbrella, `"apps"`, `"apps", my_lockfile: "x"`, 1),
			"apps/web/mix.exs": strings.Replace(deps(pinned), "app: :demo", `app: :demo, lockfile: "../../mix.lock"`, 1),
		})
		if _, found, err := readPin(t.Context(), refreshplan.Dir(root), newTag); !found || err != nil {
			t.Errorf("readPin = found %v, %v, want the pin", found, err)
		}
	})
}

// Each variable leads to the user's files or to a run without the dependency.
func TestUserDepsAndBuildUntouched(t *testing.T) {
	for name, value := range map[string]string{
		"MIX_EXS": mixExs, "MIX_DEPS_PATH": "deps", "MIX_BUILD_PATH": "_build", "MIX_BUILD_ROOT": "_build", "GIT_DIR": ".git",
	} {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t, ".", nil)
			t.Setenv(name, filepath.Join(r.root, value))
			if got, _, err := r.run(t, t.Context(), r.options()); err != nil || got.Branch != branch {
				t.Errorf("Run with %s = %+v, %v, want the branch", name, got, err)
			}
		})
	}
	for _, name := range []string{"MIX_ENV", "MIX_TARGET"} {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t, ".", nil)
			t.Setenv(name, "prod")
			if got, _, err := r.run(t, t.Context(), r.options()); err != nil || got.Branch != branch {
				t.Errorf("Run with %s = %+v, %v, want the branch", name, got, err)
			}
		})
	}
}

func TestOtherLockEntryRefused(t *testing.T) {
	for _, task := range []string{"deps.update", "deps.get"} {
		t.Run(task, func(t *testing.T) {
			r := newRepo(t, ".", nil)
			t.Setenv("FAKE_DO", `[ "$1" = `+task+` ] && lock=$(sed s/1.4.5/1.4.6/ mix.lock) && echo "$lock" >mix.lock`)
			_, _, err := r.run(t, t.Context(), r.options())
			checkRefused(t, "Run", err, "changes other entries of mix.lock: jason", mixExs)
			for _, c := range r.calls(t) {
				if c[0] == "mix buenzli.rules_sync" {
					t.Error("rules_sync ran after the lock file changed")
				}
			}
		})
	}
	t.Run("a lock of another shape after the update", func(t *testing.T) {
		r := newRepo(t, ".", nil)
		t.Setenv("FAKE_DO", `[ "$1" = deps.get ] && echo x >mix.lock`)
		_, _, err := r.run(t, t.Context(), r.options())
		checkRefused(t, "Run", err, "not written as Mix writes it", mixExs)
	})
}

// The readers of the lock file and the rules know only the root's mix.exs; the steps name the app's.
func TestRefusalNamesTheFileOfThePin(t *testing.T) {
	const app = "apps/web/mix.exs"
	r := newRepo(t, ".", map[string]string{mixExs: umbrella, app: deps(pinned), mixLock: "%{}\n"})
	r.refusedRun(t, "mix.lock is not written as Mix writes it", app)
}

func TestUmbrellaPinMoves(t *testing.T) {
	const app = "apps/web/mix.exs"
	r := newRepo(t, ".", map[string]string{mixExs: umbrella, app: deps(pinned)})
	t.Setenv("FAKE_PIN", app)
	got, _, err := r.run(t, t.Context(), r.options())
	if want := append(rules("a.md", "b.md", "glob-table.json"), app, mixLock); err != nil || !slices.Equal(got.Files, want) {
		t.Errorf("Run = %q, %v, want the files %q", got.Files, err, want)
	}
}

func TestLinkedRulesAreRefused(t *testing.T) {
	r := newRepo(t, ".", nil)
	refreshtest.Git(t, r.top, "mv", ".claude/rules", "agentrules")
	link(t, "../agentrules", filepath.Join(r.root, ".claude", "rules"))
	refreshtest.Git(t, r.top, "add", ".claude/rules")
	refreshtest.Git(t, r.top, "commit", "-q", "-m", "link")
	r.refusedRun(t, ".claude/rules is a link in HEAD", mixExs)
}

// Mix writes to deps and _build: through a link in HEAD that is outside the temporary worktree.
func TestLinkedDepsAndBuildAreRefused(t *testing.T) {
	for _, place := range []string{"deps", "deps/" + mixscan.Dependency, "deps/jason", "_build", "_build/dev", "_build/dev/lib/demo"} {
		t.Run(place, func(t *testing.T) {
			r := newRepo(t, ".", nil)
			outside := t.TempDir()
			for _, name := range []string{"CHANGELOG.md", mixscan.Dependency + "/CHANGELOG.md"} {
				put(t, filepath.Join(outside, name), "the user's\n", 0o600)
			}
			want := treeOf(t, outside)
			path := filepath.Join(r.root, filepath.FromSlash(place))
			if err := os.RemoveAll(path); err != nil {
				t.Fatal(err)
			}
			link(t, outside, path)
			refreshtest.Git(t, r.top, "add", "-f", place)
			refreshtest.Git(t, r.top, "commit", "-q", "-m", "link", "--", place)
			r.refusedRun(t, place+" is a link in HEAD", mixExs)
			if diff := cmp.Diff(want, treeOf(t, outside)); diff != "" {
				t.Errorf("the folder behind the link (-want +got):\n%s", diff)
			}
		})
	}
}

// A file that HEAD holds below deps or _build is no link.
func TestCommittedFilesBelowDepsAndBuildPass(t *testing.T) {
	r := newRepo(t, ".", nil)
	for _, name := range []string{"deps/jason/mix.exs", "_build/dev/keep"} {
		put(t, filepath.Join(r.root, filepath.FromSlash(name)), "x\n", 0o600)
		refreshtest.Git(t, r.top, "add", "-f", name)
	}
	refreshtest.Git(t, r.top, "commit", "-q", "-m", "committed", "--", "deps/jason", "_build/dev")
	if got, _, err := r.run(t, t.Context(), r.options()); err != nil || got.Branch != branch {
		t.Errorf("Run = %+v, %v, want the branch", got, err)
	}
}

// treeOf returns the text of each file below dir.
func treeOf(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		files[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestMixFailureLeavesNothing(t *testing.T) {
	for _, task := range []string{"deps.update buenzli_elixir", "deps.get", "buenzli.rules_sync"} {
		t.Run(task, func(t *testing.T) {
			r := newRepo(t, ".", nil)
			t.Setenv("FAKE_DO", `[ "$*" = "`+task+`" ] && fail "broken $1"`)
			_, stderr, err := r.run(t, t.Context(), r.options())
			name, _, _ := strings.Cut(task, " ")
			if want := "mix " + task + ": exit status 1: ** (Mix) broken " + name; err == nil || err.Error() != want {
				t.Errorf("Run = %v, want %q", err, want)
			}
			if want := "running mix " + task + "\ncompiling\n** (Mix) broken " + name + "\n  a hint\n"; !strings.HasSuffix(stderr, want) {
				t.Errorf("stderr = %q, want it to end with %q", stderr, want)
			}
		})
	}
}

func TestFailedTaskShowsTheEndOfItsOutput(t *testing.T) {
	r := newRepo(t, ".", nil)
	t.Setenv("FAKE_DO", `i=0; while [ $i -lt 60 ]; do i=$((i+1)); printf 'line\t%s\033[1m\n' $i; done; exit 1`)
	_, stderr, err := r.run(t, t.Context(), r.options())
	if lines := strings.Split(stderr, "\n"); len(lines) != shownLines+2 || lines[1] != "line\t11[1m" {
		t.Errorf("stderr = %q, want the last %d lines without control characters", stderr, shownLines)
	}
	if err == nil || !strings.HasSuffix(err.Error(), ": line\t60[1m") {
		t.Errorf("Run = %v, want the last line", err)
	}
}

// One time limit covers everything Mix does.
func TestMoveIsBounded(t *testing.T) {
	r := newRepo(t, ".", nil)
	t.Setenv("FAKE_DO", `[ "$1" = deps.get ] && sleep 60`)
	o := r.options()
	o.Movers = map[string]refresh.Mover{"elixir": Mover{timeout: time.Second}}
	if _, _, err := r.run(t, t.Context(), o); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Run = %v, want context.DeadlineExceeded", err)
	}
}

func TestDepsNotIgnoredAreNotCommitted(t *testing.T) {
	r := newRepo(t, ".", map[string]string{".gitignore": "ignored.txt\n"})
	got, _, err := r.run(t, t.Context(), r.options())
	if want := append(rules("a.md", "b.md", "glob-table.json"), mixExs, mixLock); err != nil || !slices.Equal(got.Files, want) {
		t.Errorf("Run = %q, %v, want the files %q", got.Files, err, want)
	}
}

func TestBinaryIsPassedUnverifiedIsNot(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, unverified := range []string{"", "1"} {
		t.Run("inherited "+unverified, func(t *testing.T) {
			r := newRepo(t, ".", nil)
			t.Setenv(binaryVar, "/another/buenzli")
			t.Setenv("BUENZLI_BIN_UNVERIFIED", unverified)
			if _, _, err := r.run(t, t.Context(), r.options()); err != nil {
				t.Fatal(err)
			}
			calls := r.calls(t)
			last := calls[len(calls)-1]
			want := []string{"mix buenzli.rules_sync", last[1], "trust=", "bin=" + self, "unverified=" + unverified, "prompt=0", "lock=0", "dump=0", "auto="}
			if diff := cmp.Diff(want, last); diff != "" {
				t.Errorf("the last call (-want +got):\n%s", diff)
			}
		})
	}
}

func TestMiseTrustOnlyForAnAlreadyTrustedRoot(t *testing.T) {
	for _, tc := range []struct {
		name, show, inherited string
		trusted               bool
	}{
		{"trusted", "/p: trusted\n/p/apps/shop: trusted\n", "", true},
		{"trusted, with a list of the user's", "/p: trusted\n", "/own", true},
		{"one file untrusted", "/p: untrusted\n/p/apps/shop: trusted\n", "", false},
		{"one file untrusted, the last", "/p: trusted\n/p/apps/shop: untrusted\n", "/own", false},
		{"trusted, then a notice", "/p: trusted\nmise WARN a notice\n", "", true},
		{"no file", "mise No trusted config files found.\n", "", false},
		{"no answer", "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRepo(t, "apps/shop", map[string]string{"mise.toml": miseToml})
			r.mise(t)
			t.Setenv("FAKE_TRUST", tc.show)
			t.Setenv(miseTrustVar, tc.inherited)
			if _, _, err := r.run(t, t.Context(), r.options()); err != nil {
				t.Fatal(err)
			}
			tasks := 0
			for _, c := range r.calls(t) {
				want := "trust=" + tc.inherited
				if top, isCopy := strings.CutSuffix(c[1], "/apps/shop"); isCopy && top != r.top && tc.trusted {
					want = "trust=" + top
					if tc.inherited != "" {
						want += ":" + tc.inherited
					}
				}
				if c[2] != want {
					t.Errorf("%s in %s has %s, want %s", c[0], c[1], c[2], want)
				}
				if strings.HasPrefix(c[0], "mise trust") && c[0] != "mise trust --show" {
					t.Errorf("%s ran", c[0])
				}
				if strings.HasPrefix(c[0], "mise exec -- mix ") && !strings.HasSuffix(c[0], "--version") {
					tasks++
				}
			}
			if tasks != 3 {
				t.Errorf("%d tasks ran through Mise, want 3", tasks)
			}
		})
	}
}

func TestFailedTrustLookupIsNoTrust(t *testing.T) {
	r := newRepo(t, ".", map[string]string{"mise.toml": miseToml})
	r.mise(t)
	t.Setenv("FAKE_TRUST", "/p: trusted\n")
	t.Setenv("FAKE_TRUST_FAILS", "1")
	if _, _, err := r.run(t, t.Context(), r.options()); err != nil {
		t.Fatal(err)
	}
	for _, c := range r.calls(t) {
		if c[2] != "trust=" {
			t.Errorf("%s has %s, want no trust", c[0], c[2])
		}
	}
}

func TestMiseOnlyInTheUsersRootIsRefused(t *testing.T) {
	r := newRepo(t, ".", nil)
	r.mise(t)
	put(t, filepath.Join(r.root, "mise.local.toml"), miseToml, 0o600)
	const version = "Erlang/OTP 29 [erts-17.0], Mix 1.20.5"
	r.refusedRun(t, "your folder has "+version+" through Mise, a checkout of HEAD has "+version+" from the PATH: ", mixExs)
}

func TestOtherElixirInTheWorktreeIsRefused(t *testing.T) {
	r := newRepo(t, ".", nil)
	put(t, filepath.Join(r.root, "local-elixir"), "1.19.0", 0o600)
	r.refusedRun(t, "Mix 1.19.0 from the PATH, a checkout of HEAD has Erlang/OTP 29 [erts-17.0], Mix 1.20.5 from the PATH: ", mixExs)

	t.Run("none", func(t *testing.T) {
		r := newRepo(t, ".", nil)
		put(t, filepath.Join(r.root, "local-elixir"), "1.20.5", 0o600)
		t.Setenv("FAKE_NEEDS", "local-elixir")
		r.refusedRun(t, "Mix does not run in a checkout of HEAD (mix --version: exit status 126: No version is set)", mixExs)
	})
}

// Mix that does not run for the user either is a failure, not a refusal.
func TestNoMixIsAnError(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(*testing.T, repo)
		want    string
	}{
		{"it fails", func(t *testing.T, _ repo) { t.Setenv("FAKE_NEEDS", "x") }, "mix --version: exit status 126: No version is set"},
		{"no version", func(t *testing.T, r repo) { put(t, filepath.Join(r.root, "local-elixir"), "none", 0o600) }, "mix --version names no version: what?"},
		{"not installed", func(t *testing.T, r repo) {
			if err := os.Remove(filepath.Join(r.bin, "mix")); err != nil {
				t.Fatal(err)
			}
		}, "mix --version: exec: "},
		{"Mise fails", func(t *testing.T, r repo) { put(t, filepath.Join(r.bin, "mise"), "#!/bin/sh\nexit 1\n", 0o700) }, "mise ls: exit 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRepo(t, ".", nil)
			tc.prepare(t, r)
			_, _, err := r.run(t, t.Context(), r.options())
			if want := "find Mix in " + r.root + ": " + tc.want; err == nil || errors.As(err, new(*refresh.Refused)) || !strings.HasPrefix(err.Error(), want) {
				t.Errorf("Run = %v, want an error that starts with %q", err, want)
			}
		})
	}
}

// Mise's configuration wins over the environment of the child.
func TestMiseThatMovesAPlaceIsRefused(t *testing.T) {
	for _, name := range []string{"MIX_EXS", "MIX_DEPS_PATH", "MIX_BUILD_PATH", "MIX_BUILD_ROOT"} {
		t.Run(name, func(t *testing.T) {
			r := newRepo(t, ".", map[string]string{"mise.toml": miseToml})
			r.mise(t)
			t.Setenv("FAKE_ENV", `{"PATH": "/bin", "`+name+`": "/shared"}`)
			r.refusedRun(t, "Mise sets "+name+" for this project", mixExs)
		})
	}
	for _, tc := range []struct{ name, variable, value, want string }{
		{"no JSON", "FAKE_ENV", "x", "mise env: invalid character"},
		{"a failure", "FAKE_ENV_FAILS", "1", "mise env: exit status 1: loading"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRepo(t, ".", map[string]string{"mise.toml": miseToml})
			r.mise(t)
			t.Setenv(tc.variable, tc.value)
			if _, _, err := r.run(t, t.Context(), r.options()); err == nil || !strings.HasPrefix(err.Error(), tc.want) {
				t.Errorf("Run = %v, want an error that starts with %q", err, tc.want)
			}
		})
	}
}

// The refresh ends at each step in turn; repo.run compares the user's state.
func TestUserStateUnchanged(t *testing.T) {
	for _, step := range []refresh.Step{
		refresh.StepLooked, refresh.StepPlanned, refresh.StepWorktreeAdded, refresh.StepMoved, refresh.StepCommitted, refresh.StepWorktreeRemoved,
	} {
		t.Run("cancel after "+string(step), func(t *testing.T) {
			r := newRepo(t, ".", nil)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			o := r.options()
			o.After = func(s refresh.Step) {
				if s == step {
					cancel()
				}
			}
			if got, _, err := r.run(t, ctx, o); !errors.Is(err, context.Canceled) {
				t.Errorf("Run = %+v, %v, want context.Canceled", got, err)
			}
		})
	}
	t.Run("the pin is gone after it was read", func(t *testing.T) {
		r := newRepo(t, ".", nil)
		o := r.options()
		o.After = func(s refresh.Step) {
			if s != refresh.StepWorktreeAdded {
				return
			}
			found, err := filepath.Glob(filepath.Join(r.temp, "*", "wt", mixExs))
			if err != nil || len(found) != 1 {
				t.Fatalf("mix.exs in the temporary worktree = %q, %v", found, err)
			}
			put(t, found[0], deps(""), 0o600)
		}
		if _, _, err := r.run(t, t.Context(), o); err == nil || err.Error() != "move the pin: it is gone" {
			t.Errorf("Run = %v, want the pin gone", err)
		}
	})
}

func TestWorktreeTop(t *testing.T) {
	root := project(t, map[string]string{".git": "gitdir: x\n", "a/b/mix.exs": ""})
	for _, dir := range []string{".", "a/b"} {
		if got, err := worktreeTop(filepath.Join(root, dir)); err != nil || got != root {
			t.Errorf("worktreeTop(%s) = %q, %v, want %q", dir, got, err, root)
		}
	}
	if got, err := worktreeTop(filepath.VolumeName(root) + string(filepath.Separator)); err == nil {
		t.Errorf("worktreeTop(the root of the system) = %q, want an error", got)
	}
}

func TestOutputOverTheCapSaysSo(t *testing.T) {
	r := newRepo(t, ".", nil)
	out, err := mixIn{dir: r.root, env: os.Environ()}.run(t.Context(), "sh", "-c", "head -c 16777217 /dev/zero | tr '\\0' x")
	if err != nil || len(out) > maxOutput+100 || !strings.HasSuffix(out, "x\n(the rest of the output was dropped)\n") {
		t.Errorf("run = %d bytes, %v, want the cap and a line that says so", len(out), err)
	}
}

// PWD is the folder as given: sh keeps a PWD that leads to its folder, and else prints the real path.
func TestChildGetsItsFolderAsPWD(t *testing.T) {
	r := newRepo(t, ".", nil)
	dir := filepath.Join(t.TempDir(), "link")
	link(t, r.root, dir)
	out, err := mixIn{dir: dir, env: os.Environ()}.run(t.Context(), "sh", "-c", "echo $PWD")
	if err != nil || out != dir+"\n" {
		t.Errorf("PWD = %q, %v, want %q", out, err, dir)
	}
}

func TestErrorLine(t *testing.T) {
	for _, tc := range []struct{ name, out, want string }{
		{"nothing", " \n\n", "no output"},
		{"the last line", "a\r\n b \n\n", "b"},
		{"the last error of Mix", "** (Mix) one\n** (Mix) two\nhint\n", "** (Mix) two"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := errorLine(tc.out); got != tc.want {
				t.Errorf("errorLine(%q) = %q, want %q", tc.out, got, tc.want)
			}
		})
	}
}
