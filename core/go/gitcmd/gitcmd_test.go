package gitcmd

import (
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/go-cmp/cmp"
)

func TestCommits(t *testing.T) {
	one := []Invocation{{}}
	inX := []Invocation{{Dir: "x"}}
	tests := []struct {
		name string
		in   string
		want []Invocation
	}{
		{"plain", `git commit -m x`, one},
		{"and-list with quoted operators", `git add . && git commit -am "a && b"`, one},
		{"dir", `git -C sub commit`, []Invocation{{Dir: "sub"}}},
		{"cd", `cd x; git commit`, inX},
		{"echo", `echo git commit`, nil},
		{"commit-tree", `git commit-tree x`, nil},
		{"pipe grep", `git log | grep commit`, nil},
		{"env prefix", `GIT_AUTHOR_NAME=x git commit`, one},
		{"GIT_DIR prefix", `GIT_DIR=x git commit`, nil},
		{"GIT_WORK_TREE prefix", `GIT_WORK_TREE=y git commit`, nil},
		{"GIT_DIR prefix of another command", `GIT_DIR=x git log && git commit`, one},
		{"sh -c is a limit", `sh -c 'git commit'`, nil},
		{"-c option", `git -c user.name=a commit`, one},
		{"empty", ``, nil},
		{"blank", "  \t ", nil},
		{"or-list", `make || git commit -m x`, one},
		{"newline", "git add .\ngit commit -m x", one},
		{"two commits", `git commit -m a && git -C d commit -m b`, []Invocation{{}, {Dir: "d"}}},
		{"background", `sleep 1 & git commit`, one},
		{"no-pager", `git --no-pager commit`, one},
		{"git-dir equals", `git --git-dir=x commit`, nil},
		{"git-dir separate", `git --git-dir x commit`, nil},
		{"work-tree equals", `git --work-tree=y commit`, nil},
		{"work-tree separate", `git --work-tree y commit`, nil},
		{"git-dir of another command", `git --git-dir=x log && git commit`, one},
		{"two -C join", `git -C a -C b commit`, []Invocation{{Dir: "a/b"}}},
		{"absolute -C resets", `git -C a -C /b commit`, []Invocation{{Dir: "/b"}}},
		{"quoted -C", `git -C "my dir" commit`, []Invocation{{Dir: "my dir"}}},
		{"single-quoted subcommand", `git 'commit' -m x`, one},
		{"commit as argument", `git log commit`, nil},
		{"commit as message", `git tag -m commit`, nil},
		{"commit in quotes only", `echo "x; git commit"`, nil},
		{"backslash escaped space", `git -C my\ dir commit`, []Invocation{{Dir: "my dir"}}},
		{"escaped semicolon", `echo a\; git commit`, nil},
		{"comment", `echo hi # git commit`, nil},
		{"hash inside word", `echo a#b; git commit`, one},
		{"line continuation", "git \\\ncommit", one},
		{"unterminated quote", `git commit -m "oops`, one},
		{"env only", `FOO=bar`, nil},
		{"git alone", `git`, nil},
		{"-C without value", `git -C`, nil},
		{"subshell is a limit", `(git commit)`, nil},
		{"command substitution is a limit", `echo $(git commit)`, nil},
		{"alias is a limit", `gc -m x`, nil},
		{"env wrapper is a limit", `env FOO=1 git commit`, nil},
		{"path to git is a limit", `/usr/bin/git commit`, nil},
		{"git-commit dashed", `git-commit -m x`, nil},
		{"semicolon without spaces", `git add .;git commit`, one},
		{"namespace separate", `git --namespace ns commit`, one},
		{"namespace value commit", `git --namespace commit log`, nil},
		{"if then", `if x; then git commit; fi`, one},
		{"if condition", `if git commit -m x; then echo ok; fi`, one},
		{"brace group", `{ git commit; }`, one},
		{"negation", `! git commit`, one},
		{"time", `time git commit`, one},
		{"while do", `while true; do git commit; done`, one},
		{"else", `if x; then y; else git -C d commit; fi`, []Invocation{{Dir: "d"}}},
		{"redirect after", `git commit >out`, one},
		{"redirect fd dup", `git commit -m x 2>&1 | tee log`, one},
		{"redirect fd dup then next command", `git status 2>&1 && git commit`, one},
		{"redirect both", `git commit &>out`, one},
		{"redirect before subcommand", `git >log commit`, one},
		{"redirect operator and target", `git 2> err commit`, one},
		{"redirect target named commit", `git > commit status`, nil},
		{"dup into background is still a separator", `git commit -m x & git status`, one},
		{"redirect glued to a word", `git commit>out`, one},
		{"redirect first", `2>/dev/null git commit`, one},
		{"quoted angle bracket is no redirect", `git -C '<a>' commit`, []Invocation{{Dir: "<a>"}}},

		{"cd and-list", `cd x && git commit`, inX},
		{"cd newline", "cd x\ngit commit", inX},
		{"cd and-list over a newline", "cd x &&\n  git commit", inX},
		{"cd later in the and-list", `make && cd x && git commit`, inX},
		{"cd absolute", `cd /b && git commit`, []Invocation{{Dir: "/b"}}},
		{"cd chained", `cd a && cd b; git commit`, []Invocation{{Dir: "a/b"}}},
		{"cd up", `cd a && cd ../b && git commit`, []Invocation{{Dir: "b"}}},
		{"cd double quotes", `cd "my dir" && git commit`, []Invocation{{Dir: "my dir"}}},
		{"cd single quotes keep a dollar", `cd '$x' && git commit`, []Invocation{{Dir: "$x"}}},
		{"cd escaped", `cd my\ dir && git commit`, []Invocation{{Dir: "my dir"}}},
		{"cd then -C", `cd x && git -C y commit`, []Invocation{{Dir: "x/y"}}},
		{"cd then absolute -C", `cd x && git -C /b commit`, []Invocation{{Dir: "/b"}}},
		{"cd between commits", `git commit; cd x; git commit`, []Invocation{{}, {Dir: "x"}}},
		{"cd with option", `cd -P -- x && git commit`, inX},
		{"cd with redirection", `cd x >/dev/null 2>&1 && git commit`, inX},
		{"cd with glued redirection", `cd x>/dev/null && git commit`, inX},
		{"cd then a pipeline", `cd x && make | tee log && git commit`, inX},
		{"cd then a commit in a pipeline", `cd x && git commit | cat`, inX},
		{"cd then a background list", `cd x; sleep 1 & git commit`, inX},
		{"cd with its commit in the background", `cd x && git commit & git commit`, inX},
		{"cd as argument", `echo cd x && git commit`, one},
		{"cd in if branch", `if a; then cd x; git commit; fi`, inX},
		{"cd in brace group", `{ cd x && git commit; }`, inX},
		{"cd in a loop", `for i in 1 2; do cd x && git commit; done`, inX},

		{"cd variable", `cd $x && git commit`, nil},
		{"cd quoted variable", `cd "$x/y" && git commit`, nil},
		{"cd command substitution", `cd "$(git rev-parse --show-toplevel)" && git commit`, nil},
		{"cd bare command substitution", `cd $(cat dir) && git commit`, nil},
		{"cd backticks", "cd `cat dir` && git commit", nil},
		{"cd back", `cd - && git commit`, nil},
		{"cd home of a user", `cd ~user && git commit`, nil},
		{"cd below home", `cd ~/x && git commit`, nil},
		{"cd glob", `cd x* && git commit`, nil},
		{"cd braces", `cd {a,b} && git commit`, nil},
		{"cd without argument", `cd && git commit`, nil},
		{"cd two arguments", `cd a b; git commit`, nil},
		{"cd or", `cd x || git commit`, nil},
		{"cd or later in the list", `cd x && make || git commit`, nil},
		{"or cd", `make || cd x; git commit`, nil},
		{"cd pipe", `cd x | git commit`, nil},
		{"cd at the end of a pipe", `echo | cd x; git commit`, nil},
		{"cd pipe with stderr", `cd x |& cat; git commit`, nil},
		{"cd background", `cd x & git commit`, nil},
		{"cd and-list in the background", `cd x && make & git commit`, nil},
		{"cd and brace group in the background", `cd x && { make; } & git commit`, nil},
		{"cd negated", `! cd x; git commit`, nil},
		{"cd in the other branch", `if a; then cd x; else git commit; fi`, nil},
		{"cd in a branch that may not run", `if a; then cd x; fi; git commit`, nil},
		{"cd in a loop, commit after it", `while a; do cd x; done; git commit`, nil},
		{"cd in a brace group of a pipe", `{ cd x; } | cat; git commit`, nil},
		{"cd in a case branch", `case $1 in a) cd x; git commit;; esac`, nil},
		{"cd in a function", `f() { cd x; git commit -m y; }`, nil},
		{"cd in a function with a blank", `f () { cd x; git commit -m y; }`, nil},
		{"cd in a function, keyword form", `function f { cd x; git commit -m y; }`, nil},
		{"cd through command", `command cd x && git commit`, nil},
		{"cd through builtin", `builtin cd x && git commit`, nil},
		{"-C variable", `git -C $x commit; git commit`, one},

		{"cd in a subshell", `(cd x && git commit -m y)`, nil},
		{"cd in a subshell ends with it", `(cd x && make) && git commit`, one},
		{"parenthesis in single quotes in a subshell", `(echo ')'; cd x) && git commit`, one},
		{"parenthesis in double quotes in a subshell", `(echo ")"; cd x) && git commit`, one},
		{"escaped parenthesis in a subshell", `(echo \); cd x) && git commit`, one},
		{"parenthesis in a comment in a subshell", "(echo # don't )\ncd x) && git commit", one},
		{"nested subshells", `((a); cd x); git commit`, one},
		{"cd in a substitution ends with it", `d=$(cd x; cd y; pwd); git commit`, one},
		{"cd in backticks ends with them", "d=`cd x; cd y; pwd`; git commit", one},
		{"cd in a heredoc body", "cat > f <<'EOF'\ncd x\nEOF\ngit commit", one},
		{"commit in a heredoc body", "cat <<EOF >f\ngit commit\nEOF\ngit -C x commit", inX},
		{"two heredocs", "cat <<A <<\"B\"\ncd x\nA\ncd y\nB\ngit commit", one},
		{"here-string is no heredoc", "cat <<< a\ncd x\ngit commit", inX},

		{"pushd", `pushd x && git commit`, nil},
		{"popd", `popd && git commit`, nil},
		{"export GIT_DIR", `export GIT_DIR=x; git commit`, nil},
		{"export GIT_WORK_TREE by name", `export A=1 GIT_WORK_TREE; git commit`, nil},
		{"declare GIT_DIR", `declare -x GIT_DIR=x; git commit`, nil},
		{"assign GIT_DIR", `GIT_DIR=x; git commit`, nil},
		{"assign GIT_WORK_TREE", `A=1 GIT_WORK_TREE=x; git commit`, nil},
		{"commit before the export", `git commit; export GIT_DIR=x; git commit`, one},
		{"export of another variable", `export GIT_EDITOR=true; git commit`, one},

		{"nested quotes in a quoted substitution", `echo "$(ssh host "source env && cd /srv && make")" && git commit -m x`, one},
		{"nested quotes in quoted backticks", "echo \"`ssh host " + `"env && cd /srv && make"` + "`\" && git commit -m x", one},
		{"nested quotes in a quoted parameter", `echo "${x:-"a; cd y; b"}"; git commit`, one},
		{"commit message from a heredoc", "git commit -m \"$(cat <<'EOF'\nsay \"a\ncd app\nb\" (c) it's\nEOF\n)\" && git -C lib commit -m y", []Invocation{{}, {Dir: "lib"}}},
		{"escaped substitution in double quotes", `echo "\$(" && git commit`, one},
		{"escaped quote in double quotes", `echo "\"; cd x; \"" && git commit`, one},
		{"blanks in a parameter", `echo ${x:-; cd y; }; git commit`, one},
		{"brace in quotes in a parameter", `echo ${x:-'}'; cd y; "}"; cd z; \}; cd w; $(echo }); cd v; }; git commit`, one},
		{"escapes in dollar quotes", `echo $'it\'s; cd x; \'' ; git commit`, one},
		{"cd dollar quotes", `cd $'x' && git commit`, nil},
		{"escaped backtick in backticks", "echo `echo \\`a; cd x; b\\``; git commit", one},
		{"case in a substitution", `v=$(case $1 in a) cd x;; esac); git commit`, nil},
		{"commit in a case in a substitution", `v=$(cd x; case $1 in a) git commit;; esac)`, nil},
		{"quoted case in a substitution", `v=$(git log --grep 'case' x); git commit`, one},
		{"stray parenthesis", `a ) git commit`, nil},
		{"heredoc in a substitution", "x=$(cat <<'E'\na )\ncd z\nE\n); git commit", one},
		{"heredoc body after its subshell", "(cat <<E) && a\ncd x\nE\ngit commit", one},
		{"shift in arithmetic", "echo $((1 << 2))\ngit commit", one},
		{"shift in nested arithmetic", "(( ((1 << 2)) ))\necho $(((1 << 2) + 1))\ngit commit", one},
		{"heredoc body after two subshells", "((a); (cat <<E))\ncd x\nE\ngit commit", one},
		{"function with a blank in the parentheses", `f( ) { cd x; git commit; }`, nil},

		{"quoted parentheses are no function", `echo '()'; git commit`, one},
		{"double-quoted parentheses are no function", `echo "()"; git commit`, one},
		{"escaped parentheses are no function", `echo \(\); git commit`, one},
		{"quoted command name with parentheses", `'f()'; git commit`, one},
		{"shift in an inner parenthesis over a newline", "echo $(( (1<<2) +\n3 )); git commit", one},
		{"shift in an arithmetic command over a newline", "(( (1<<2) +\n3 )); git commit", one},
		{"heredoc in a substitution in arithmetic", "echo $(( $(cat <<E\n\"\nE\n) + 1 )); git commit", one},

		{"heredoc with stripped tabs", "cat <<-E\n\ta\n\tE\ngit commit", one},
		{"heredoc keeps its tabs", "cat <<E\n\tE\ncd x\nE\ngit commit", one},
		{"blank before the heredoc delimiter", "cat << E\ncd x\nE\ngit commit", one},
		{"backslash in the heredoc delimiter", "cat <<\\E\ncd x\nE\ngit commit", one},
		{"empty heredoc delimiter", "<<'' git commit\ncd x\n\ngit commit", []Invocation{{}, {}}},
		{"heredoc with CRLF", "cat <<E\r\ncd x\r\nE\r\ngit commit\r\n", one},
		{"heredoc is read once", "cat <<E\na\nE\ncd x\ngit commit", inX},
		{"quoted number is no descriptor", `git "2">f commit`, nil},
		{"redirect both before subcommand", `git &>f commit`, one},
		{"trailing backslash", `git commit \`, one},

		{"cd before an if", `cd x; if a; then b; fi; git commit`, inX},
		{"cd before a while", `cd x; while a; do b; done; git commit`, inX},
		{"cd before an until", `cd x; until a; do b; done; git commit`, inX},
		{"cd before a for", `cd x; for i in 1; do b; done; git commit`, inX},
		{"cd before a select", `cd x; select i in 1; do b; done; git commit`, inX},
		{"cd before a brace group", `cd x; { a; }; git commit`, inX},
		{"end of a loop that is not open", `done; git commit`, one},
		{"cd as an until condition", `until cd x; do git commit; done`, nil},
		{"cd in a branch before elif", `if a; then cd x; elif b; then git commit; fi`, nil},
		{"cd with -L", `cd -L x && git commit`, inX},
		{"cd empty", `cd "" && git commit`, nil},
		{"cd quoted backticks", "cd \"`cat d`\" && git commit", nil},
		{"cd glob of one character", `cd x? && git commit`, nil},
		{"cd glob of a set", `cd [x] && git commit`, nil},
		{"cd tilde inside the name", `cd a~ && git commit`, []Invocation{{Dir: "a~"}}},
		{"cd after time", `time cd x; git commit`, inX},
		{"cd after time -p", `time -p cd x; git commit`, inX},
		{"commit after time -p", `time -p git commit`, one},
		{"case with whole parentheses", `case $1 in (a) cd x; git commit;; esac`, nil},
		{"-C variable then literal", `git -C $x -C y commit`, nil},
		{"redirect both glued to a word", `git commit&>f`, one},
		{"redirect input dup", `git <&3 commit`, one},
		{"backslash that escapes nothing in double quotes", `git -C "a\b" commit`, []Invocation{{Dir: `a\b`}}},
		{"heredoc body inside a later subshell", "cat <<A && (a\ncd x )\nA\ncd y)\ngit commit", one},
		{"brace in backticks in a parameter", "echo ${x:-`echo }`; cd y; }; git commit", one},
		{"descriptor after a quoted word", `echo 'a'; git 2>f commit`, one},
		{"pushd through command", `command pushd x; git commit`, nil},
		{"popd through builtin", `builtin popd; git commit`, nil},
		{"typeset GIT_DIR", `typeset -x GIT_DIR=x; git commit`, nil},
		{"readonly GIT_DIR", `readonly GIT_DIR=x; git commit`, nil},
		{"GIT_DIR before another assignment", `GIT_DIR=x A=1 git commit`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if diff := cmp.Diff(tt.want, Commits(tt.in)); diff != "" {
				t.Errorf("Commits(%q) mismatch (-want +got):\n%s", tt.in, diff)
			}
		})
	}
}

func FuzzCommits(f *testing.F) {
	for _, s := range []string{``, `git commit`, `git -C "a b" commit && x`, `'`, `"\`, `\`, `a;b|c||d&&e&`, "git\ncommit", `# git commit`,
		`cd a && git commit`, "cat <<E\ncd a\nE\ngit commit", `(cd a) && { git commit; }`, "`", `$(`, `"$(a "b")" ${c:-"d"} $((1<<2))`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got := Commits(s)
		// a complete command before it changes nothing
		if diff := cmp.Diff(got, Commits("true; "+s)); diff != "" {
			t.Errorf("Commits(%q) mismatch against Commits(%q) (-want +got):\n%s", "true; "+s, s, diff)
		}
		// a Dir is made of the input's bytes (and the / that joins folders)
		for _, inv := range got {
			for _, b := range []byte(inv.Dir) {
				if b != '/' && !strings.ContainsRune(s, rune(b)) && b < utf8.RuneSelf {
					t.Errorf("Commits(%q) Dir %q holds %q, not in the input", s, inv.Dir, b)
				}
			}
		}
	})
}

// The bound is far from both sides: read in one pass each takes some milliseconds, and the open
// parentheses took over ten seconds when each was searched for its end on its own.
func TestCommitsLargeInputIsBounded(t *testing.T) {
	for name, tc := range map[string]struct {
		in   string
		want int
	}{
		"many commits":     {strings.Repeat(`git -C "a b" commit -m 'x y' && `, 2048), 2048},
		"open parentheses": {"git commit; " + strings.Repeat("(", 1<<18), 1},
		"open arithmetic":  {"git commit; " + strings.Repeat("$((", 1<<16), 1},
	} {
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			got := Commits(tc.in)
			if d := time.Since(start); d > 5*time.Second {
				t.Errorf("Commits(%d bytes) took %v, want under 5s", len(tc.in), d)
			}
			if len(got) != tc.want {
				t.Errorf("len(Commits(%d bytes)) = %d, want %d", len(tc.in), len(got), tc.want)
			}
		})
	}
}

func TestCommitDirs(t *testing.T) {
	abs := "/x" // absolute on this host: Windows needs a volume
	if runtime.GOOS == "windows" {
		abs = "C:/x"
	}
	cases := []struct {
		name, command string
		want          []string
	}{
		{"plain", "git commit -m x", []string{filepath.Clean("/w")}},
		{"relative -C", "git -C sub commit", []string{filepath.Join("/w", "sub")}},
		{"absolute -C", "git -C " + abs + " commit", []string{filepath.Clean(abs)}},
		{"twice", "git commit && git commit --amend", []string{filepath.Clean("/w")}},
		{"no commit", "git status", nil},
		{"relative cd", "cd sub && git commit", []string{filepath.Join("/w", "sub")}},
		{"absolute cd", "cd '" + abs + "' && git commit", []string{filepath.Clean(abs)}},
		{"cd that cannot be followed", "cd $D && git commit", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := CommitDirs(c.command, "/w")
			if !slices.Equal(got, c.want) {
				t.Errorf("CommitDirs(%q) = %v, want %v", c.command, got, c.want)
			}
		})
	}
}

func TestDriveFolder(t *testing.T) {
	for _, tc := range []struct{ goos, dir, want string }{
		{"windows", "/c/work/app", "c:/work/app"},
		{"windows", "/D", "D:/"},
		{"windows", "/tmp/app", "/tmp/app"},
		{"windows", "sub/c/x", "sub/c/x"},
		{"windows", "C:/work", "C:/work"},
		{"linux", "/c/work", "/c/work"},
	} {
		if got := driveFolder(tc.goos, tc.dir); got != tc.want {
			t.Errorf("driveFolder(%q, %q) = %q, want %q", tc.goos, tc.dir, got, tc.want)
		}
	}
}
