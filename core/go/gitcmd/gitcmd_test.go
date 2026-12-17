package gitcmd

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/go-cmp/cmp"
)

func TestCommits(t *testing.T) {
	one := []Invocation{{}}
	tests := []struct {
		name string
		in   string
		want []Invocation
	}{
		{"plain", `git commit -m x`, one},
		{"and-list with quoted operators", `git add . && git commit -am "a && b"`, one},
		{"dir", `git -C sub commit`, []Invocation{{Dir: "sub"}}},
		{"cd is not tracked", `cd x; git commit`, one},
		{"echo", `echo git commit`, nil},
		{"commit-tree", `git commit-tree x`, nil},
		{"pipe grep", `git log | grep commit`, nil},
		{"env prefix", `GIT_DIR=x git commit`, one},
		{"sh -c is a limit", `sh -c 'git commit'`, nil},
		{"-c option", `git -c user.name=a commit`, one},
		{"empty", ``, nil},
		{"blank", "  \t ", nil},
		{"or-list", `make || git commit -m x`, one},
		{"newline", "git add .\ngit commit -m x", one},
		{"two commits", `git commit -m a && git -C d commit -m b`, []Invocation{{}, {Dir: "d"}}},
		{"background", `sleep 1 & git commit`, one},
		{"no-pager", `git --no-pager commit`, one},
		{"git-dir equals", `git --git-dir=x --work-tree=y commit`, one},
		{"git-dir separate", `git --git-dir x commit`, one},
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
	for _, s := range []string{``, `git commit`, `git -C "a b" commit && x`, `'`, `"\`, `\`, `a;b|c||d&&e&`, "git\ncommit", `# git commit`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got := Commits(s)
		// a complete command before it changes nothing
		if diff := cmp.Diff(got, Commits("true; "+s)); diff != "" {
			t.Errorf("Commits(%q) mismatch against Commits(%q) (-want +got):\n%s", "true; "+s, s, diff)
		}
		// a Dir is made of the input's bytes (and the / that joins several -C)
		for _, inv := range got {
			for _, b := range []byte(inv.Dir) {
				if b != '/' && !strings.ContainsRune(s, rune(b)) && b < utf8.RuneSelf {
					t.Errorf("Commits(%q) Dir %q holds %q, not in the input", s, inv.Dir, b)
				}
			}
		}
	})
}

func TestCommitsLargeInputIsBounded(t *testing.T) {
	in := strings.Repeat(`git -C "a b" commit -m 'x y' && `, 2048) // about 64 KiB
	start := time.Now()
	got := Commits(in)
	if len(got) != 2048 {
		t.Errorf("len(Commits(large)) = %d, want 2048", len(got))
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("Commits(large) took %v, want under 2s", d)
	}
}
