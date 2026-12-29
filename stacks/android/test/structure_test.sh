#!/usr/bin/env bash
# Compiles stacks/android/templates/StructureTest.kt with its cases (StructureTestCases.kt) and runs them on JUnit 4.
# Kotlin and the JDK image are the pins of harnesses/toolchains.txt; what is downloaded is checked against its hash and
# kept in ${XDG_CACHE_HOME:-~/.cache}/buenzli-kotlin. Needs podman, unzip and, the first time, the network.
set -euo pipefail
# shellcheck source=scripts/test/leave_hook_repository.sh
. "$(dirname "$0")/../../../scripts/test/leave_hook_repository.sh"
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../../.." && pwd)
command -v podman >/dev/null || { echo "podman not on PATH (required for the gate)"; exit 1; }

pins=$root/harnesses/toolchains.txt
image=$(awk '$1 == "jdk" {print $2 "@" $3}' "$pins")
kotlin=$(awk '$1 == "kotlin" {print $2}' "$pins")
kotlin_sum=$(awk '$1 == "kotlin" {sub("sha256:", "", $3); print $3}' "$pins")
[ -n "$image" ] && [ -n "$kotlin" ] && [ -n "$kotlin_sum" ] || { echo "$pins: no jdk or kotlin row"; exit 1; }

tmp=$(mktemp -d)
cache=${XDG_CACHE_HOME:-$HOME/.cache}/buenzli-kotlin
mkdir -p "$cache"
trap 'rm -rf "$tmp"' EXIT

# get <url> <sha256> <file>: into the cache, only with the right hash
get() {
  [ -f "$cache/$3" ] || curl -fsSL --retry 2 -o "$tmp/$3" "$1"
  local file=$cache/$3
  [ -f "$file" ] || file=$tmp/$3
  echo "$2  $file" | sha256sum -c --quiet - || { echo "$3: wrong hash"; exit 1; }
  [ "$file" = "$cache/$3" ] || mv "$file" "$cache/$3"
}
maven=https://repo1.maven.org/maven2
get "$maven/junit/junit/4.13.2/junit-4.13.2.jar" \
  8e495b634469d64fb8acfa3495a065cbacc8a0fff55ce1e31007be4c16dc57d3 junit-4.13.2.jar
get "$maven/org/hamcrest/hamcrest-core/1.3/hamcrest-core-1.3.jar" \
  66fdef91e9739348df7a096aa384a5685f4e875584cce89386a7a47251c4d8e9 hamcrest-core-1.3.jar
get "https://github.com/JetBrains/kotlin/releases/download/v$kotlin/kotlin-compiler-$kotlin.zip" \
  "$kotlin_sum" "kotlin-compiler-$kotlin.zip"

unzip -q "$cache/kotlin-compiler-$kotlin.zip" -d "$tmp"
cp "$here/../templates/StructureTest.kt" "$here/StructureTestCases.kt" "$cache"/*.jar "$tmp"
# -Werror: the file goes into projects that build with it
podman run --rm --network none --security-opt label=disable -v "$tmp:/w" -w /w "$image" sh -ec '
  kotlinc/bin/kotlinc -Werror -cp junit-4.13.2.jar -d classes StructureTest.kt StructureTestCases.kt
  java -cp classes:junit-4.13.2.jar:hamcrest-core-1.3.jar:kotlinc/lib/kotlin-stdlib.jar \
    org.junit.runner.JUnitCore com.example.app.StructureTestCases'
