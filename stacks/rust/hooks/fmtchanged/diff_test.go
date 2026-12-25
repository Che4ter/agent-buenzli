package fmtchanged

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

// The outputs are what rustfmt 1.11.0 printed (the form with "at line": 1.7.0) for `--check --color never` with the file on
// standard input.
func TestParseHunks(t *testing.T) {
	tests := []struct {
		name, out string
		want      []hunk
	}{
		{"two groups under one header", "Diff in <stdin>:1:\n fn main() {\n-    let a=1;\n+    let a = 1;\n     let b = 2;\n-    let c=3;\n+    let c = 3;\n }\n \n",
			[]hunk{{[]int{2}}, {[]int{4}}}},
		{"the first hunk removes lines, the second keeps its number", "Diff in <stdin>:1:\n fn a() {}\n \n-\n-\n-\n fn b() {\n     let x = 1;\n     let y = 2;\nDiff in <stdin>:13:\n     let t = 3;\n }\n \n-fn c(){}\n+fn c() {}\n \n",
			[]hunk{{[]int{3, 4, 5}}, {[]int{16}}}},
		{"the first hunk adds lines, the second keeps its number", "Diff in <stdin>:1:\n-fn a(){ let q = 1; }\n+fn a() {\n+    let q = 1;\n+}\n \n fn b() {\n     let x = 1;\nDiff in <stdin>:10:\n     let t = 3;\n }\n \n-fn c(){}\n+fn c() {}\n \n",
			[]hunk{{[]int{1}}, {[]int{13}}}},
		{"line named with words", "Diff in <stdin> at line 1:\n fn main() {\n-    let a=1;\n+    let a = 1;\n     let b = 2;\n-    let c=3;\n+    let c = 3;\n }\n \n",
			[]hunk{{[]int{2}}, {[]int{4}}}},
		{"only added lines", "Diff in <stdin>:4:\n a\n b\n+c\n d\n", []hunk{{[]int{5, 6}}}},
		{"missing final newline", "Diff in <stdin>:1:\n fn main() {}\n+\n", []hunk{{[]int{1, 2}}}},
		{"added before the first line", "Diff in <stdin>:1:\n+\n+\n", []hunk{{[]int{1}}}},
		{"crlf output", "Diff in <stdin>:2:\r\n a\r\n-b\r\n+B\r\n c\r\n", []hunk{{[]int{3}}}},
		{"a header inside the file text", "Diff in <stdin>:1:\n fn a() {\n-  let s = \"\n+    let s = \"\n -x\n Diff in <stdin>:9:\n +y\";\n",
			[]hunk{{[]int{2}}}},
		{"a header within a line", "Diff in <stdin>:1:\n Diff in <stdin>:9:\n-a\n", []hunk{{[]int{2}}}},
		{"whole file without a header", "#![rustfmt::skip]\nfn main(){ let a=1; }\n-x\n+y\n", nil},
		{"newline style only", "Incorrect newline style in <stdin>\n", nil},
		{"a header cut off", "Diff in <stdin>:1", nil},
		{"a number out of range", "Diff in <stdin>:99999999999999999999:\n-a\n", nil},
		{"line zero", "Diff in <stdin>:0:\n-a\n", nil},
		{"empty", "", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if diff := cmp.Diff(tc.want, parseHunks([]byte(tc.out))); diff != "" {
				t.Errorf("parseHunks(%q) (-want +got):\n%s", tc.out, diff)
			}
		})
	}
}

func FuzzParseHunks(f *testing.F) {
	f.Add([]byte("Diff in <stdin>:1:\n fn main() {}\n+\n"))
	f.Add([]byte("Diff in <stdin>:13:\n a\n-b\r\n+c\n \n-d\nDiff in <stdin>:1:\n+e\n"))
	f.Add([]byte("Diff in <stdin>:9223372036854775807:\n a\n-b\n"))
	f.Add([]byte("Diff in <stdin> at line 3:\n-a\n"))
	f.Add([]byte("Incorrect newline style in <stdin>\n"))
	f.Fuzz(func(t *testing.T, out []byte) {
		for _, h := range parseHunks(out) {
			if len(h.Lines) == 0 {
				t.Fatalf("parseHunks(%q): a hunk without a line", out)
			}
			for i, n := range h.Lines {
				if n < 1 || (i > 0 && n != h.Lines[i-1]+1) {
					t.Fatalf("parseHunks(%q): lines %v, want unbroken and at least 1", out, h.Lines)
				}
			}
		}
	})
}
