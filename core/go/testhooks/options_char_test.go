//go:build goldentest

package testhooks

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Che4ter/agent-buenzli/core/go/model"
	"github.com/google/go-cmp/cmp"
)

// rawOptions decodes the options object {rest, "name": value} as dispatch.json is decoded
// (json.Number for numbers); value "" leaves the option out.
func rawOptions(t *testing.T, name, value, rest string) map[string]any {
	t.Helper()
	parts := []string{}
	if rest != "" {
		parts = append(parts, rest)
	}
	if value != "" {
		parts = append(parts, `"`+name+`": `+value)
	}
	text := "{" + strings.Join(parts, ", ") + "}"
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		t.Fatalf("rawOptions(%s) = %v", text, err)
	}
	return m
}

// optionValues are the JSON values every option is tried with; "" leaves the option out.
var optionValues = []string{`-1`, `0`, `true`, `false`, `"100"`, `"x"`, `1.5`, `null`, `[]`, `{}`, ``, `""`}

// stringOrNot is want for a value that is a JSON string (its text, through f) and other for any other value.
func stringOrNot(v string, f func(s string) string, other string) string {
	if strings.HasPrefix(v, `"`) {
		return f(strings.Trim(v, `"`))
	}
	return other
}

// filesIn is the names in dir, sorted.
func filesIn(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	slices.Sort(names)
	return names
}

// TestOptionCoercionTextAndRepeat pins options.text (a string, else no output) and options.repeat
// (a JSON integer, saturated at the int range, else once; a negative or overflowing count panics,
// which dispatch logs).
func TestOptionCoercionTextAndRepeat(t *testing.T) {
	run := func(raw map[string]any) (out string) {
		defer func() {
			if r := recover(); r != nil {
				out = "panic"
			}
		}()
		s, ok := repeatedText(raw)
		if !ok {
			return "none"
		}
		return "[" + s + "]"
	}
	for _, v := range optionValues {
		want := stringOrNot(v, func(s string) string { return "[" + s + "]" }, "none")
		if diff := cmp.Diff(want, run(rawOptions(t, "text", v, ""))); diff != "" {
			t.Errorf("repeated(text=%s) (-want +got):\n%s", v, diff)
		}
	}
	repeats := map[string]string{`-1`: "panic", `0`: "[]", `3`: "[ababab]", `99999999999999999999`: "panic", `1e1`: "[ab]"}
	values := append([]string{`3`, `99999999999999999999`, `1e1`}, optionValues...)
	for _, v := range values {
		want, ok := repeats[v]
		if !ok {
			want = "[ab]"
		}
		if diff := cmp.Diff(want, run(rawOptions(t, "repeat", v, `"text": "ab"`))); diff != "" {
			t.Errorf("repeated(repeat=%s) (-want +got):\n%s", v, diff)
		}
	}
}

// captureStdout is what f writes to os.Stdout (and a child inheriting it).
func captureStdout(t *testing.T, f func()) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stdout")
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = out
	f()
	os.Stdout = old
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// TestOptionCoercionRecordAndPrint pins options.record, options.print and options.print_child of
// test.record: a JSON string is used ("" too), any other value is no such option.
func TestOptionCoercionRecordAndPrint(t *testing.T) {
	ev := model.Event{Kind: model.PostEdit, Harness: model.Claude, Cwd: "/w", Start: "/w"}
	for _, v := range optionValues {
		dir := t.TempDir()
		t.Chdir(dir)
		_, err := record(t.Context(), ev, testEnv(rawOptions(t, "record", v, "")))
		got := fmt.Sprint(filesIn(t, dir))
		if err != nil {
			got = "error"
		}
		want := stringOrNot(v, func(s string) string {
			if s == "" {
				return "error"
			}
			return "[" + s + "]"
		}, "[]")
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("record(record=%s) files (-want +got):\n%s", v, diff)
		}
	}
	for _, name := range []string{"print", "print_child"} {
		for _, v := range optionValues {
			got := captureStdout(t, func() {
				if _, err := record(t.Context(), ev, testEnv(rawOptions(t, name, v, ""))); err != nil {
					t.Errorf("record(%s=%s) = %v", name, v, err)
				}
			})
			want := stringOrNot(v, func(s string) string { return s + "\n" }, "")
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("record(%s=%s) stdout (-want +got):\n%s", name, v, diff)
			}
		}
	}
}

// TestOptionCoercionSleepMark pins options.mark of test.sleep: a JSON string names the file it
// writes ("" fails the handler), any other value writes none. The handler sleeps on after the
// mark; the test does not wait for it.
func TestOptionCoercionSleepMark(t *testing.T) {
	for _, v := range optionValues {
		dir := t.TempDir()
		t.Chdir(dir)
		done := make(chan error, 1)
		env := testEnv(rawOptions(t, "mark", v, ""))
		go func() {
			_, err := sleep(t.Context(), model.Event{}, env)
			done <- err
		}()
		got := "[]"
		deadline := time.After(100 * time.Millisecond)
		if strings.HasPrefix(v, `"`) && v != `""` {
			deadline = time.After(5 * time.Second)
		}
	wait:
		for {
			select {
			case err := <-done:
				got = "error: " + fmt.Sprint(err != nil)
				break wait
			case <-deadline:
				break wait
			case <-time.After(5 * time.Millisecond):
				if names := filesIn(t, dir); len(names) > 0 {
					got = fmt.Sprint(names)
					break wait
				}
			}
		}
		want := stringOrNot(v, func(s string) string {
			if s == "" {
				return "error: true"
			}
			return "[" + s + "]"
		}, "[]")
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("sleep(mark=%s) files (-want +got):\n%s", v, diff)
		}
	}
}

// TestOptionCoercionSetupDetectorOptions pins options.v and options.root of the test setup
// detectors: a JSON string is used ("" too), any other value is none.
func TestOptionCoercionSetupDetectorOptions(t *testing.T) {
	missing := SetupDetectors()["test.missing"]
	for _, v := range optionValues {
		res, err := missing(t.Context(), testProbe(rawOptions(t, "v", v, "")))
		if err != nil {
			t.Fatalf("test.missing(v=%s) = %v", v, err)
		}
		want := stringOrNot(v, func(s string) string { return fmt.Sprint(map[string]string{"v": s}) }, fmt.Sprint(map[string]string(nil)))
		if diff := cmp.Diff(want, fmt.Sprint(res.Vars)); diff != "" {
			t.Errorf("test.missing(v=%s) vars (-want +got):\n%s", v, diff)
		}
		res, err = missing(t.Context(), testProbe(rawOptions(t, "root", v, "")))
		if err != nil {
			t.Fatalf("test.missing(root=%s) = %v", v, err)
		}
		if diff := cmp.Diff(stringOrNot(v, func(s string) string { return s }, ""), res.Root); diff != "" {
			t.Errorf("test.missing(root=%s) root (-want +got):\n%s", v, diff)
		}
	}
}
