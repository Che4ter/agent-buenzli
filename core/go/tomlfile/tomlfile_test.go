package tomlfile

import (
	"errors"
	"math"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
)

// unlimited lets a scan count to the end of the text.
var unlimited = limits{depth: math.MaxInt, arrays: math.MaxInt, cost: math.MaxInt}

// dotted is a key of n parts.
func dotted(n int) string { return strings.Repeat("a.", n-1) + "a" }

// nested is a value of n inline tables inside each other, each with a key of one part; the
// innermost holds 1.
func nested(n int) string { return strings.Repeat("{a=", n) + "1" + strings.Repeat("}", n) }

func TestDecodeRefusesDepth(t *testing.T) {
	const deep = "keys nested deeper than 32 levels; shorten the dotted key"
	for _, tc := range []struct {
		name string
		text func(n int) string // a text whose deepest key has n parts, on line 2
	}{
		{"dotted key", func(n int) string { return "\n" + dotted(n) + " = 1\n" }},
		{"dotted key in capitals", func(n int) string { return "\n" + strings.ToUpper(dotted(n)) + " = 1\n" }},
		{"after a blank line that ends in CRLF", func(n int) string { return "\r\n" + dotted(n) + " = 1\n" }},
		{"table name indented with a tab", func(n int) string { return "\n\t[" + dotted(n) + "]\n" }},
		{"inline tables after a tab", func(n int) string { return "\nk =\t" + nested(n-1) + "\n" }},
		{"after a basic string that starts with quotes", func(n int) string {
			return `k = """""a"""` + "\n" + dotted(n) + " = 1\n"
		}},
		{"after a literal string that starts with quotes", func(n int) string {
			return "k = '''''a'''\n" + dotted(n) + " = 1\n"
		}},
		{"table name", func(n int) string { return "\n[" + dotted(n) + "]\n" }},
		{"array of tables", func(n int) string { return "\n[[" + dotted(n) + "]]\n" }},
		{"inline tables", func(n int) string { return "\nk = " + nested(n-1) + "\n" }},
		{"inline tables over lines", func(n int) string {
			return "\nk = {" + strings.TrimPrefix(nested(n-1), "{") + " # } ]\n"
		}},
		{"inline table in an array", func(n int) string { return "\nk = [1, [" + nested(n-1) + "]]\n" }},
		{"after a closed array and table", func(n int) string { return "\nk = {b = [[1], {c = 2}], " + dotted(n-1) + " = 1}\n" }},
		{"table name, dotted key and inline tables", func(n int) string {
			return "[" + dotted(10) + "]\n" + dotted(10) + " = " + nested(n-20) + "\n"
		}},
		{"quoted parts and blanks", func(n int) string {
			return "\n" + strings.Repeat("\"x.y\" \t.\t 'z' . ", (n-1)/2) + dotted(n-(n-1)/2*2) + " = 1\n"
		}},
		{"dotted key before an error", func(n int) string { return "\n" + dotted(n) + " = 1\nk = \"open\n" }},
		{"after a byte order mark", func(n int) string { return "\ufeff\n" + dotted(n) + " = 1\n" }},
		{"after a UTF-16 mark", func(n int) string { return "\xff\xfe\n" + dotted(n) + " = 1\n" }},
		{"after the other UTF-16 mark", func(n int) string { return "\xfe\xff\n" + dotted(n) + " = 1\n" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var v map[string]any
			_, err := Decode(tc.text(33), &v)
			var got *DepthError
			if !errors.As(err, &got) || *got != (DepthError{Line: 2, Limit: 32}) || err.Error() != "line 2: "+deep {
				t.Errorf("Decode(33 parts) = %v, want line 2: %s", err, deep)
			}
			_, err = Decode(tc.text(32), &v)
			_, want := toml.Decode(tc.text(32), &map[string]any{})
			if diff := cmp.Diff(errText(want), errText(err)); diff != "" {
				t.Errorf("Decode(32 parts): the library's result is wanted (-want +got):\n%s", diff)
			}
		})
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// The log line of a hook that skips a file names the kind of its error.
func TestErrorKinds(t *testing.T) {
	for want, err := range map[errkind.Kind][]error{
		errkind.Refused:  {&DepthError{}, &CostError{}},
		errkind.TooLarge: {&SizeError{}},
	} {
		for _, e := range err {
			if got := errkind.Of(e); got != want {
				t.Errorf("errkind.Of(%T) = %s, want %s", e, got, want)
			}
		}
	}
}

func TestDecodeRefusesNestedArrays(t *testing.T) {
	const deep = "line 2: arrays nested deeper than 128 levels; flatten the value"
	for _, tc := range []struct {
		name string
		text func(n int) string // n arrays open inside each other
	}{
		{"arrays", func(n int) string { return "\na = " + strings.Repeat("[", n) + strings.Repeat("]", n) + "\n" }},
		{"through an inline table", func(n int) string {
			return "\na = [{b = " + strings.Repeat("[", n-1) + strings.Repeat("]", n-1) + "}]\n"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var v map[string]any
			_, err := Decode(tc.text(129), &v)
			var got *DepthError
			if !errors.As(err, &got) || *got != (DepthError{Line: 2, Limit: 128, Arrays: true}) || err.Error() != deep {
				t.Errorf("Decode(129 arrays) = %v, want %s", err, deep)
			}
			if _, err := Decode(tc.text(128), &v); err != nil {
				t.Errorf("Decode(128 arrays) = %v, want nil", err)
			}
		})
	}
	flat := "a = [" + strings.Repeat("[1], ", 200) + "]\n"
	if _, err := Decode(flat, &map[string]any{}); err != nil {
		t.Errorf("Decode(200 arrays beside each other) = %v, want nil", err)
	}
}

func TestDecodeSkipsStringsAndComments(t *testing.T) {
	deep := dotted(40) + " = 1"
	for _, tc := range []struct{ name, text string }{
		{"comment", "# " + deep + " [[[ {{{\nk = 1 # " + deep + "\n"},
		{"comment in an array", "k = [ # " + strings.Repeat("[", 200) + "\n1]\n"},
		{"basic string", `k = "\" ` + deep + ` \\"` + "\n"},
		{"literal string", `k = '" ` + deep + ` \'` + "\n"},
		{"multi-line basic string", "k = \"\"\"\n" + deep + "\n\\\"\"\" " + deep + "\n\"\" \\\\\"\"\"\"\"\n"},
		{"multi-line literal string", "k = '''\n" + deep + "\n'' \\'''''\n"},
		{"empty strings", "k = [\"\", '', \"\"\"\"\"\", '''''']\n"},
		{"dots in a quoted key", `"` + dotted(40) + `" = 1` + "\n['" + dotted(41) + "']\n"},
		{"floats and dates", "k = [1.5, 1979-05-27 07:32:00.5]\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got, want map[string]any
			if _, err := toml.Decode(tc.text, &want); err != nil {
				t.Fatalf("the case is not valid TOML: %v", err)
			}
			if _, err := Decode(tc.text, &got); err != nil || !cmp.Equal(want, got) {
				t.Errorf("Decode(%q) = %v, %v; want %v, nil", tc.text, got, err, want)
			}
		})
	}
}

func TestDecodeRefusesSize(t *testing.T) {
	text := strings.Repeat("#", MaxBytes)
	if _, err := Decode(text, &map[string]any{}); err != nil {
		t.Errorf("Decode(%d bytes) = %v, want nil", len(text), err)
	}
	_, err := Decode(text+"#", &map[string]any{})
	const want = "the text has 1048577 bytes, more than the limit of 1048576; split the file"
	var got *SizeError
	if !errors.As(err, &got) || *got != (SizeError{Size: MaxBytes + 1, Limit: MaxBytes}) || err.Error() != want {
		t.Errorf("Decode(%d bytes) = %v, want %s", len(text)+1, err, want)
	}
}

// below is head, then item(0), item(1), ... up to size bytes, then tail.
func below(size int, head string, item func(i int) string, tail string) string {
	var b strings.Builder
	b.WriteString(head)
	for i := 0; ; i++ {
		s := item(i)
		if b.Len()+len(s)+len(tail) > size {
			break
		}
		b.WriteString(s)
	}
	b.WriteString(tail)
	return b.String()
}

// shortKey is the i-th key line of a table.
func shortKey(i int) string { return "k" + strconv.FormatInt(int64(i), 36) + "=1\n" }

func TestDecodeRefusesCost(t *testing.T) {
	name := strings.Repeat("x", 4000)
	for _, tc := range []struct{ name, text string }{
		{"keys below a long table name", below(64<<10, "["+name+"]\n", shortKey, "")},
		{"arrays of a long key", below(64<<10, name+" = [", func(int) string { return "[]," }, "]")},
		{"inline tables of a long key", below(64<<10, name+" = [", func(int) string { return "{}," }, "]")},
		{"keys below a deep table name", below(256<<10, "["+dotted(31)+"]\n", shortKey, "")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Decode(tc.text, &map[string]any{})
			var got *CostError
			if !errors.As(err, &got) {
				t.Fatalf("Decode = %v, want a *CostError", err)
			}
			want := "line " + strconv.Itoa(got.Line) + ": too many keys, tables and arrays below long or deep key names; shorten the names or split the file"
			if err.Error() != want || got.Line < 1 || got.Line > 1+strings.Count(tc.text, "\n") {
				t.Errorf("Decode = %q, want %q with a line of the text", err, want)
			}
		})
	}
	t.Run("a large config is accepted", func(t *testing.T) {
		text := below(MaxBytes, "", func(i int) string {
			return "[projects.\"/srv/checkouts/some-project-" + strconv.Itoa(i) + "\"]\ntrust_level = \"trusted\"\n"
		}, "")
		if _, err := Decode(text, &map[string]any{}); err != nil {
			t.Errorf("Decode(1 MiB of tables with long names) = %v, want nil", err)
		}
	})
}

// scalarBytes is what the scalars of a text cost the library at most, for each byte of the text;
// times in an array ("00:00,") are the worst, and the race detector adds to them.
const scalarBytes = 135

// TestCostCoversAllocation: the estimate of the scan and the share of the scalars are never below
// what the library allocates in total, so maxCost + scalarBytes*MaxBytes (199 MiB) bounds one decode.
// The texts are small, so that a wrong estimate stays cheap.
//
// Measured on 2026-12-23 with toml v1.6.0 and Go 1.27.5, without the bounds: 64 KB below a table
// name of 32 parts 33 to 64 MB in total; 40 KB of short keys below a name of 20,000 bytes 75 MB and
// below one of 20,000 tabs 438 MB, growing with the square of the size; 1 MiB of open arrays 512 MB
// of stack and 1,040 MB from the system; 1 MiB of times 113 MB. With them, the worst accepted texts
// of 1 MiB (keys up to maxCost, then times) allocate 125 to 165 MB in 0.2 to 0.4 s.
func TestCostCoversAllocation(t *testing.T) {
	const size = 16 << 10
	deep, long, tabs := dotted(31), strings.Repeat("x", 4000), `"`+strings.Repeat("\t", 4000)+`"`
	escapes := `"` + strings.Repeat(`\e`, 2000) + `"` // each two bytes of text come back as six
	repeat := func(s string) func(int) string { return func(int) string { return s } }
	for _, tc := range []struct{ name, text string }{
		{"short keys", below(size, "", shortKey, "")},
		{"keys below a deep table", below(size, "["+deep+"]\n", shortKey, "")},
		{"deep keys", below(size, "", func(i int) string { return "k" + strconv.Itoa(i) + "." + deep + "=1\n" }, "")},
		{"deep tables", below(size, "", func(i int) string { return "[k" + strconv.Itoa(i) + "." + deep + "]\n" }, "")},
		{"one array of deep tables", below(size, "", repeat("[["+deep+"]]\n"), "")},
		{"inline tables", below(size, "q=[", repeat("{a=1},"), "]")},
		{"empty inline tables", below(size, "q=[", repeat("{},"), "]")},
		{"empty arrays", below(size, "q=[", repeat("[],"), "]")},
		{"deep inline tables", below(size, "["+dotted(30)+"]\nq=[", repeat("{a=1},"), "]")},
		{"deep empty inline tables", below(size, "["+dotted(30)+"]\nq=[", repeat("{},"), "]")},
		{"deep empty arrays", below(size, "["+dotted(30)+"]\nq=[", repeat("[],"), "]")},
		{"keys below a long name", below(size, "["+long+"]\n", shortKey, "")},
		{"keys below a long quoted name", below(size, "["+tabs+"]\n", shortKey, "")},
		{"keys below a long name of escapes", below(size, "["+escapes+"]\n", shortKey, "")},
		{"empty arrays of a long name of escapes", below(size, escapes+"=[", repeat("[],"), "]")},
		{"empty arrays of a long quoted name", below(size, tabs+"=[", repeat("[],"), "]")},
		{"empty inline tables of a long quoted name", below(size, tabs+"=[", repeat("{},"), "]")},
		{"times", below(size, "q=[", repeat("00:00,"), "]")},
		{"numbers", below(size, "q=[", repeat("1,"), "]")},
	} {
		for target, v := range map[string]any{"map": &map[string]any{}, "typed": &map[string]map[string]any{}} {
			t.Run(tc.name+" into a "+target, func(t *testing.T) {
				used, err := scan(tc.text, unlimited)
				if err != nil {
					t.Fatalf("scan = %v", err)
				}
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				_, _ = toml.Decode(tc.text, v) // a type mismatch of the typed target ends the decoding early
				runtime.ReadMemStats(&after)
				got, bound := int(after.TotalAlloc-before.TotalAlloc), used.cost+scalarBytes*len(tc.text)
				t.Logf("allocated %d of %d bytes", got, bound)
				if got > bound {
					t.Errorf("toml.Decode allocated %d bytes, the scan allows %d", got, bound)
				}
			})
		}
	}
	if total := maxCost + scalarBytes*MaxBytes; total > 200<<20 {
		t.Errorf("one decode may allocate %d bytes, want at most 200 MiB", total)
	}
}

func TestDecodeKeepsLibraryErrors(t *testing.T) {
	for _, text := range []string{
		"k = \"open\n", "k = \"\"\"open", "k = '''open''", "[a", "[[a]", "a..b = 1", "a. = 1", "= 1", "a", "a =", "a = \n1",
		"a = [1", "a = [}", "a = {b = 1]", "a = 1\na = 2", "[]", "k = 'a\\", "k = \"a\\", "a = \"\"\"\\", "é = 1", "a = ,", "]", "a = 1 }",
	} {
		t.Run(text, func(t *testing.T) {
			_, want := toml.Decode(text, &map[string]any{})
			var parse toml.ParseError
			if !errors.As(want, &parse) {
				t.Fatalf("the library accepts %q", text)
			}
			_, err := Decode(text, &map[string]any{})
			var got toml.ParseError
			if !errors.As(err, &got) || got.Error() != parse.Error() {
				t.Errorf("Decode(%q) = %v, want %v", text, err, want)
			}
		})
	}
}

// Text after the first error is not judged: the user reads the library's error, not a limit.
func TestDecodeStopsAtTheFirstError(t *testing.T) {
	deep := dotted(40) + " = 1\n"
	for _, tc := range []struct{ name, text string }{
		{"a second byte order mark", "\xff\xfe\ufeff" + deep},
		{"an array closed as a table", "a = [}\n" + deep},
		{"a table closed as an array", "a = {]\n" + deep},
		{"an empty key part", "a." + strings.Repeat(".a", 40) + " = 1\n"},
		{"a key without =", "a ! " + nested(40) + "\n"},
		{"a string over two lines", "k = \"a\nb\"\n" + deep},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Decode(tc.text, &map[string]any{})
			var got toml.ParseError
			if !errors.As(err, &got) {
				t.Errorf("Decode(%q) = %v, want the library's error", tc.text, err)
			}
		})
	}
}

// The scan keeps nothing of the text: its allocations do not grow with the size, and it moves only
// forward.
func TestScanIsLinear(t *testing.T) {
	line := "[a.\"b.c\"] # x\nk.l = [{m = \"\"\"n\"\"\"}, 'o']\n"
	allocs := func(n int) float64 {
		text := strings.Repeat(line, n)
		return testing.AllocsPerRun(5, func() {
			if _, err := scan(text, unlimited); err != nil {
				t.Errorf("scan = %v", err)
			}
		})
	}
	if small, large := allocs(10), allocs(10000); large > small {
		t.Errorf("scan allocates %v times for 10 tables and %v times for 10000", small, large)
	}
}

// FuzzScanDepth: when the library accepts a text, the scan counted exactly its deepest key and its
// deepest array nesting. A text the scan reads as shallower is the attack; one it reads as deeper
// would be refused for nothing.
func FuzzScanDepth(f *testing.F) {
	for _, seed := range []string{
		"a.b = 1\r\n[c.d]\r\ne = 2\r\n",
		"k = \"\"\"a\"\"\"\"\"\nb.c = 1\n",
		"k = \"\"\"\\\"\"\"\"\"\"\nb.c = 1\n",
		"k = \"\"\"\\\\\"\"\"\"\"\"\nb.c = 1\n",
		"k = \"\"\"a\\\r\n  b\"\"\"\nb.c = 1\n",
		"k = '''a\\'''\nb.c = 1\n",
		"k = '''a'''''\nb.c = 1\n",
		"k = \"a\\\"\\\\\"\nb.c = 1\n",
		"a . b\t.\tc = 1\n[ d . \"e\" ]\n",
		"\"a.b\".'c.d' = 1\n\"\".x = 2\n",
		"a = 1 # [[[ {b.c.d = 1\n# e.f.g = 1\nh.i = 1\n",
		"k = \"open\nb.c = 1\n",
		"k = [{a.b = 1}, [{c = {d.e = {}}}], # ]\n]\n",
		"k = {a = [\n1,\n], b.c = 'x', }\n[[l.m]]\n[[l.m]]\nn = [[], [[]]]\n",
		"a-b.c_d.0 = 1\n",
		"A.Bc.D = 1\n",
		"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-.b = 1\n",
		"\r\nb.c = 1\n",
		"\t[b.c]\nd =\t{e.f = 1}\n",
		"k = \"\"\"\"\"a\"\"\"\nb.c = 1\n",
		"k = '''''a'''\nb.c = 1\n",
		"k = [1# ], 2\n]\nb.c = 1\n",
		"k = 'a\\'\nb.c = 1\n",
		"\ufeffa.b = 1\n",
		"\xff\xfea.b = 1\n",
		"\xfe\xffa.b = 1\n",
		"k = [1979-05-27 07:32:00Z, +inf, 0x1F, true]\nb.c = 1.5e3\n",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, text string) {
		if len(text) > 2<<10 {
			t.Skip("over 2 KB: a text the scan misreads must stay cheap to decode")
		}
		used, err := scan(text, unlimited)
		if err != nil {
			t.Fatalf("scan(%q) without limits = %v", text, err)
		}
		var v map[string]any
		md, err := toml.Decode(text, &v)
		if err != nil {
			return
		}
		got, want := usage{depth: used.depth, arrays: used.arrays}, usage{depth: tableDepth(v), arrays: arrayDepth(v)}
		for _, k := range md.Keys() {
			want.depth = max(want.depth, len(k))
		}
		if got != want {
			t.Errorf("scan(%q) = %+v, the library reads %+v", text, got, want)
		}
	})
}

// tableDepth is the number of keys on the longest way from v to a value; tables of an array count
// as values of its key.
func tableDepth(v any) int {
	n := 0
	switch t := v.(type) {
	case map[string]any:
		for _, x := range t {
			n = max(n, 1+tableDepth(x))
		}
	case []map[string]any:
		for _, x := range t {
			n = max(n, tableDepth(x))
		}
	case []any:
		for _, x := range t {
			n = max(n, tableDepth(x))
		}
	}
	return n
}

// arrayDepth is the most arrays inside each other in v; a [[table]] is none.
func arrayDepth(v any) int {
	n := 0
	switch t := v.(type) {
	case map[string]any:
		for _, x := range t {
			n = max(n, arrayDepth(x))
		}
	case []map[string]any:
		for _, x := range t {
			n = max(n, arrayDepth(x))
		}
	case []any:
		for _, x := range t {
			n = max(n, arrayDepth(x))
		}
		n++
	}
	return n
}
