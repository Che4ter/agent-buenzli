package fmtchanged

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/checkrun"
)

// The outputs are what rustfmt 1.11.0 printed (the form with "at line": 1.7.0) for `--check --color never` with the file on
// standard input.
func TestHunks(t *testing.T) {
	tests := []struct {
		name, out string
		want      []checkrun.Hunk
	}{
		{"two groups under one header", "Diff in <stdin>:1:\n fn main() {\n-    let a=1;\n+    let a = 1;\n     let b = 2;\n-    let c=3;\n+    let c = 3;\n }\n \n",
			[]checkrun.Hunk{{First: 2, Last: 2}, {First: 4, Last: 4}}},
		{"the first hunk removes lines, the second keeps its number", "Diff in <stdin>:1:\n fn a() {}\n \n-\n-\n-\n fn b() {\n     let x = 1;\n     let y = 2;\nDiff in <stdin>:13:\n     let t = 3;\n }\n \n-fn c(){}\n+fn c() {}\n \n",
			[]checkrun.Hunk{{First: 3, Last: 5}, {First: 16, Last: 16}}},
		{"the first hunk adds lines, the second keeps its number", "Diff in <stdin>:1:\n-fn a(){ let q = 1; }\n+fn a() {\n+    let q = 1;\n+}\n \n fn b() {\n     let x = 1;\nDiff in <stdin>:10:\n     let t = 3;\n }\n \n-fn c(){}\n+fn c() {}\n \n",
			[]checkrun.Hunk{{First: 1, Last: 1}, {First: 13, Last: 13}}},
		{"line named with words", "Diff in <stdin> at line 1:\n fn main() {\n-    let a=1;\n+    let a = 1;\n     let b = 2;\n-    let c=3;\n+    let c = 3;\n }\n \n",
			[]checkrun.Hunk{{First: 2, Last: 2}, {First: 4, Last: 4}}},
		{"only added lines", "Diff in <stdin>:4:\n a\n b\n+c\n d\n", []checkrun.Hunk{{First: 5, Last: 6}}},
		{"added after the last line", "Diff in <stdin>:20:\n }\n+\n", []checkrun.Hunk{{First: 20, Last: 20}}},
		{"added before the first line", "Diff in <stdin>:1:\n+\n+\n", []checkrun.Hunk{{First: 1, Last: 1}}},
		{"crlf output", "Diff in <stdin>:2:\r\n a\r\n-b\r\n+B\r\n c\r\n", []checkrun.Hunk{{First: 3, Last: 3}}},
		{"a header inside the file text", "Diff in <stdin>:1:\n fn a() {\n-  let s = \"\n+    let s = \"\n -x\n Diff in <stdin>:9:\n +y\";\n",
			[]checkrun.Hunk{{First: 2, Last: 2}}},
		{"a header within a line", "Diff in <stdin>:1:\n Diff in <stdin>:9:\n-a\n", []checkrun.Hunk{{First: 2, Last: 2}}},
		{"whole file without a header", "#![rustfmt::skip]\nfn main(){ let a=1; }\n-x\n+y\n", nil},
		{"newline style only", "Incorrect newline style in <stdin>\n", nil},
		{"a header cut off", "Diff in <stdin>:1", nil},
		{"a number out of range", "Diff in <stdin>:99999999999999999999:\n-a\n", nil},
		{"line zero", "Diff in <stdin>:0:\n-a\n", nil},
		{"empty", "", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if diff := cmp.Diff(tc.want, checkrun.Hunks([]byte(tc.out), diffHeader, 20)); diff != "" {
				t.Errorf("Hunks(%q) (-want +got):\n%s", tc.out, diff)
			}
		})
	}
}

// A file without a line, just created, has nothing unformatted, though rustfmt wants a line break in
// it: a finding would be the one that this file gets.
func TestHunksOfAnEmptyFile(t *testing.T) {
	const out = "Diff in <stdin>:1:\n+\n"
	if got := checkrun.Hunks([]byte(out), diffHeader, 0); got != nil {
		t.Errorf("Hunks(%q) of an empty file = %v, want none", out, got)
	}
}

func FuzzHunks(f *testing.F) {
	f.Add([]byte("Diff in <stdin>:1:\n fn main() {}\n+\n"))
	f.Add([]byte("Diff in <stdin>:13:\n a\n-b\r\n+c\n \n-d\nDiff in <stdin>:1:\n+e\n"))
	f.Add([]byte("Diff in <stdin>:9223372036854775807:\n a\n-b\n"))
	f.Add([]byte("Diff in <stdin> at line 3:\n-a\n"))
	f.Add([]byte("Incorrect newline style in <stdin>\n"))
	f.Fuzz(func(t *testing.T, out []byte) {
		for _, h := range checkrun.Hunks(out, diffHeader, 20) {
			if h.First < 1 || h.Last < h.First {
				t.Fatalf("Hunks(%q): lines %+v, want them ascending and at least 1", out, h)
			}
		}
	})
}
