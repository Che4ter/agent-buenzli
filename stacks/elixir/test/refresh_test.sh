#!/bin/sh
# End-to-end test of `buenzli refresh` on an Elixir project with the real Mix, Git and Hex. Runnable
# from anywhere in this repo:
#   sh stacks/elixir/test/refresh_test.sh
# A temp playbook repo (this tree's core/ and stacks/) has two tags: an older one and the release of
# VERSION. A temp Mix project pins the older one by git: and a local URL and lists its rule files as
# before 0.15; a binary built here with the release version moves it. Cases: success (one commit with
# the tag, one lock entry, the rules and the short buenzli.toml; the project's tree, index, deps and
# _build as before; rules_sync --check passes on the branch), a second run (refused, exit 1), an umbrella
# with the dependency in one app, no list, `otp_app` and a rule file of its own, a release tag that does not exist (exit 2, no branch).
# Needs elixir/mix, go and git; fetches Credo from Hex unless the Hex cache holds it. It writes below
# its temp folder only (HOME, MIX_HOME, HEX_HOME and TMPDIR are in it; the Go build cache is not).
# BUENZLI_REFRESH_TEST_KEEP=1 keeps the temp folder and prints its path.
set -u
# shellcheck source=scripts/test/leave_hook_repository.sh
. "$(dirname "$0")/../../../scripts/test/leave_hook_repository.sh"
repo=$(cd "$(dirname "$0")/../../.." && pwd -P)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/refresh-test.XXXXXX") || exit 1
tmp=$(cd "$tmp" && pwd -P)
if [ "${BUENZLI_REFRESH_TEST_KEEP:-}" = 1 ]; then echo "temp folder: $tmp"; else trap 'rm -rf "$tmp"' EXIT; fi
die() { echo "FAIL $*" >&2; exit 1; }

# The version without its pre-release part: the binary of a release candidate refuses every refresh.
version=$(tr -d '[:space:]' <"$repo/VERSION") || die "setup: read VERSION"
version=${version%%-*}
old=v0.1.0
new=v$version
branch=buenzli/refresh-$new
bin="$tmp/buenzli"
"$repo/scripts/build-binary" "$bin" -- -ldflags \
  "-X github.com/Che4ter/agent-buenzli/core/go/internal/version.binary=$version" || die "setup: build the binary"

# buenzli refresh runs Mix through Mise when Mise is on the PATH and manages Elixir or Erlang for the
# project (stacks/elixir/hooks/mixrun).
# The suite keeps Mise and its folders out (policy): the tools Mise manages go on the PATH themselves,
# and `mise` is hidden.
if command -v mise >/dev/null 2>&1; then
  tools=
  for tool in erl elixir mix; do
    found=$(mise which "$tool" 2>/dev/null) && tools=$tools$(dirname "$found"):
  done
  # shellcheck source=stacks/elixir/test/hide_mise.sh
  . "$repo/stacks/elixir/test/hide_mise.sh"
  hide_mise "$tmp/path" || die "setup: the links that take mise off the PATH"
  PATH=$tools$PATH
  if command -v mise >/dev/null 2>&1; then die "setup: mise is still on the PATH"; fi
fi
command -v mix >/dev/null 2>&1 || die "setup: no mix on the PATH"

mix_home=$(elixir -e 'IO.write Mix.Utils.mix_home()') || die "setup: find the Mix home"
hex_home=${HEX_HOME:-$HOME/.hex}
mkdir -p "$tmp/home" "$tmp/mix" "$tmp/hex" "$tmp/tmp" || die "setup: temp folders"
if [ -d "$mix_home" ]; then cp -R "$mix_home/." "$tmp/mix" || die "setup: copy the Mix home"; fi
if [ -d "$hex_home/packages" ]; then cp -R "$hex_home/packages" "$tmp/hex" || die "setup: copy the Hex cache"; fi
# Mise sets MIX_ARCHIVES, which wins over MIX_HOME: Hex would be replaced for every Mix on the machine.
unset MIX_ENV MIX_TARGET MIX_EXS MIX_DEPS_PATH MIX_BUILD_PATH MIX_BUILD_ROOT MIX_LOCKFILE MIX_XDG MIX_ARCHIVES \
  XDG_CACHE_HOME XDG_CONFIG_HOME XDG_DATA_HOME XDG_STATE_HOME GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE
: >"$tmp/gitconfig"
export HOME="$tmp/home" MIX_HOME="$tmp/mix" HEX_HOME="$tmp/hex" TMPDIR="$tmp/tmp" \
  GIT_CONFIG_GLOBAL="$tmp/gitconfig" GIT_CONFIG_NOSYSTEM=1 \
  BUENZLI_BIN="$bin" BUENZLI_BIN_UNVERIFIED=1
mix local.hex --force --if-missing >/dev/null || die "setup: install Hex"

new_repo() {
  git init -q -b main "$1" && git -C "$1" config user.name Test && git -C "$1" config user.email test@example.invalid
}
commit() { git -C "$1" add -A && git -C "$1" commit -qm "$2"; }

# The playbook: the older release is this tree; the newer one adds a rule line and its CHANGELOG.
play="$tmp/play"
new_repo "$play" || die "setup: the playbook repo"
git -C "$repo" ls-files -z -- core stacks | (cd "$repo" && tar --null -T - -cf -) | tar -xf - -C "$play" ||
  die "setup: copy the tree"
printf '# Changelog\n' >"$play/CHANGELOG.md"
{ commit "$play" old && git -C "$play" tag "$old"; } || die "setup: the older release"
echo "A line that the newer release adds." >>"$play/stacks/elixir/rules/elixir.md"
printf '# Changelog\n\n## %s\n\n### Upgrading from 0.1.0\n\nDo what the newer release says.\n' "$new" >"$play/CHANGELOG.md"
{ commit "$play" new && git -C "$play" tag "$new"; } || die "setup: the newer release"

dependency="{:buenzli_elixir, git: \"file://$play\", tag: \"$old\", subdir: \"stacks/elixir/checks\",
      only: [:dev, :test], runtime: false}"
# list_file <project>: the buenzli.toml as a project has it before 0.15, with one of the rule files
list_file() {
  cat >"$1/buenzli.toml" <<'TOML'
stacks  = ["elixir"]
otp_app = "demo"

[elixir]

[[elixir.files]]
name    = "elixir.md"
sources = ["stacks/elixir/rules/elixir.md"]
paths   = ["lib/**"]
TOML
}
# no_list <project>: what 0.14 took from an umbrella that wants the core rules only
no_list() {
  printf 'stacks  = ["elixir"]\notp_app = "web"\n' >"$1/buenzli.toml"
  (cd "$1/.claude/rules" && find . -name '*.md' ! -name 'core-*' -exec rm {} +)
  echo "# Our own words" >"$1/.claude/rules/testing.md"
}
# Mix's lock is off for the calls of the test itself, as `buenzli refresh` has it for its own: in a new
# folder the second call can wait for itself for ever (childEnv in stacks/elixir/hooks/mixrefresh).
# set_up <project> <function that writes its config>: fetches, writes the rules of the older release and commits all. The older release is
# this tree, so its generator gets the short form, and the config of the case takes its place for the commit.
set_up() {
  printf '/deps/\n/_build/\n' >"$1/.gitignore"
  printf 'stacks = ["elixir"]\n' >"$1/buenzli.toml"
  if ! (cd "$1" && export MIX_OS_CONCURRENCY_LOCK=0 && mix deps.get && mix buenzli.rules_sync) >"$tmp/setup.log" 2>&1; then
    cat "$tmp/setup.log" >&2
    die "setup: the project at the older release"
  fi
  "$2" "$1"
  commit "$1" project || die "setup: commit the project"
}
# refresh <project>: sets code; the report is in $tmp/out, the rest in $tmp/err
refresh() {
  "$bin" refresh --root "$1" >"$tmp/out" 2>"$tmp/err"
  code=$?
}
shown() { cat "$tmp/out" "$tmp/err" >&2; die "$@"; }
# state <project>: all that a refresh must leave as it is
state() {
  (cd "$1" && git --no-optional-locks status --porcelain --untracked-files=all && cksum <.git/index &&
    git symbolic-ref HEAD && git rev-parse HEAD && git stash list && git diff &&
    find deps _build | LC_ALL=C sort && find deps _build -type f -exec cksum {} + | LC_ALL=C sort)
}
nothing_left() { # nothing_left <case> <project>
  [ "$(git -C "$2" worktree list | wc -l)" -eq 1 ] || die "$1: a worktree is left"
  [ -z "$(find "$TMPDIR" -maxdepth 1 -name 'buenzli-refresh-*')" ] || die "$1: a temp folder is left"
}
# moved <case> <project> <mix.exs of the dependency>: the branch is one commit on HEAD that changes the
# tag, one lock entry, the rules and the form of buenzli.toml, and nothing else; $config is that file
moved() {
  [ "$code" = 0 ] || shown "$1: exit $code, want 0"
  grep -qx "Branch: $branch" "$tmp/out" || shown "$1: the report names no branch"
  [ "$(git -C "$2" rev-parse "$branch^")" = "$(git -C "$2" rev-parse HEAD)" ] || die "$1: the branch is not one commit on HEAD"
  files=$(git -C "$2" diff --name-only HEAD "$branch") || die "$1: diff"
  other=$(printf '%s\n' "$files" | grep -v -e "^$3\$" -e '^mix\.lock$' -e '^buenzli\.toml$' -e '^\.claude/rules/')
  [ -z "$other" ] || die "$1: the commit changes $other"
  git -C "$2" show "HEAD:$3" | sed "s/tag: \"$old\"/tag: \"$new\"/" >"$tmp/want"
  git -C "$2" show "$branch:$3" | cmp -s - "$tmp/want" || die "$1: $3 differs in more or less than the tag"
  [ "$(git -C "$2" diff --numstat HEAD "$branch" -- mix.lock)" = "$(printf '1\t1\tmix.lock')" ] ||
    die "$1: mix.lock does not differ in one line"
  git -C "$2" diff HEAD "$branch" -- mix.lock | grep -q '^+ *"buenzli_elixir":' || die "$1: the lock entry is another's"
  git -C "$2" grep -q 'A line that the newer release adds.' "$branch" -- .claude/rules || die "$1: the rules are not the new ones"
  config=$(git -C "$2" show "$branch:buenzli.toml") || die "$1: buenzli.toml"
  nothing_left "$1" "$2"
}

proj="$tmp/proj"
new_repo "$proj" || die "setup: the project repo"
cat >"$proj/mix.exs" <<MIX
defmodule Demo.MixProject do
  use Mix.Project

  def project do
    [app: :demo, version: "0.1.0", elixir: "~> 1.20", deps: deps()]
  end

  defp deps do
    [$dependency]
  end
end
MIX
echo "a project" >"$proj/README.md"
set_up "$proj" list_file
echo "changed, not committed" >>"$proj/README.md"
echo "not tracked" >"$proj/notes.txt"

state "$proj" >"$tmp/before" || die "setup: the state of the project"
refresh "$proj"
moved success "$proj" mix.exs
case $config in
*elixir.files*) die "success: buenzli.toml still lists the files" ;;
*'[overrides."elixir.md"]'*) ;;
*) die "success: the globs of elixir.md are gone: $config" ;;
esac
grep -q '^- buenzli.toml: 1 entries of ' "$tmp/out" || shown "success: the report does not name the conversion"
grep -q 'Do what the newer release says.' "$tmp/out" || shown "success: the report lacks the upgrading section"
state "$proj" >"$tmp/after" || die "success: the state of the project"
diff "$tmp/before" "$tmp/after" >&2 || die "success: the project changed"

checkout="$tmp/checkout"
git clone -q -b "$branch" "$proj" "$checkout" || die "check of the branch: clone"
cp -R "$proj/deps" "$proj/_build" "$checkout" || die "check of the branch: copy deps and _build"
(cd "$checkout" && export MIX_OS_CONCURRENCY_LOCK=0 && mix deps.get && mix buenzli.rules_sync --check) >"$tmp/out" 2>"$tmp/err" ||
  shown "check of the branch: mix buenzli.rules_sync --check failed"

at=$(git -C "$proj" rev-parse "$branch")
refresh "$proj"
[ "$code" = 1 ] || shown "second run: exit $code, want 1"
grep -q "refused: the branch $branch is there already" "$tmp/err" || shown "second run: another reason"
[ "$(git -C "$proj" rev-parse "$branch")" = "$at" ] || die "second run: the branch moved"

umbrella="$tmp/umbrella"
new_repo "$umbrella" || die "setup: the umbrella repo"
mkdir -p "$umbrella/apps/web"
cat >"$umbrella/mix.exs" <<'MIX'
defmodule Umbrella.MixProject do
  use Mix.Project

  def project do
    [apps_path: "apps", version: "0.1.0", deps: []]
  end
end
MIX
cat >"$umbrella/apps/web/mix.exs" <<MIX
defmodule Web.MixProject do
  use Mix.Project

  def project do
    [app: :web, version: "0.1.0", elixir: "~> 1.20", build_path: "../../_build",
     deps_path: "../../deps", lockfile: "../../mix.lock", deps: deps()]
  end

  defp deps do
    [$dependency]
  end
end
MIX
cp -R "$proj/_build" "$umbrella" || die "setup: copy _build"
set_up "$umbrella" no_list
state "$umbrella" >"$tmp/before" || die "setup: the state of the umbrella"
refresh "$umbrella"
moved umbrella "$umbrella" apps/web/mix.exs
[ "$config" = "$(printf 'stacks  = ["elixir"]\n\n[overrides."testing.md"]\nskip = true')" ] || die "umbrella: buenzli.toml is $config"
git -C "$umbrella" diff --quiet HEAD "$branch" -- .claude/rules/testing.md || die "umbrella: its own rule file changed"
grep -q '^- new, and loaded from now on: .*ecto.md' "$tmp/out" || shown "umbrella: the report does not name the new files"
state "$umbrella" >"$tmp/after" || die "umbrella: the state of the project"
diff "$tmp/before" "$tmp/after" >&2 || die "umbrella: the project changed"

git -C "$proj" branch -q -D "$branch" || die "setup: delete the branch"
git -C "$play" tag -d "$new" >/dev/null || die "setup: delete the release tag"
refresh "$proj"
[ "$code" = 2 ] || shown "missing tag: exit $code, want 2"
grep -q 'mix deps.update buenzli_elixir: ' "$tmp/err" || shown "missing tag: another reason"
[ -z "$(git -C "$proj" branch --list "$branch")" ] || die "missing tag: a branch was made"
nothing_left "missing tag" "$proj"

echo "buenzli refresh with real Mix: 4 cases passed"
