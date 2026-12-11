package model

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// decodeOptions decodes text as dispatch.json is decoded (json.Number for numbers).
func decodeOptions(t *testing.T, text string) Options {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		t.Fatalf("decodeOptions(%s) = %v", text, err)
	}
	return NewOptions(m)
}

// optionText is the options object {"o": value}; value "" is the option absent.
func optionText(value string) string {
	if value == "" {
		return `{}`
	}
	return `{"o": ` + value + `}`
}

// The coercion contract, one row per JSON value: what each accessor gives for option "o".
func TestOptionsAccessors(t *testing.T) {
	type got struct {
		Has        bool
		String     string
		StringOK   bool
		Bool       bool
		Strings    []string
		Int        int
		IntInRange int
		SubV       string
		Objects    []bool
	}
	cases := []struct {
		value string
		want  got
	}{
		{`-1`, got{Has: true, String: "def", Bool: true, Strings: []string{"def"}, Int: -1, IntInRange: -1}},
		{`0`, got{Has: true, String: "def", Bool: true, Strings: []string{"def"}, Int: 0, IntInRange: 0}},
		{`true`, got{Has: true, String: "def", Bool: true, Strings: []string{"def"}, Int: 7, IntInRange: 7}},
		{`false`, got{Has: true, String: "def", Bool: false, Strings: []string{"def"}, Int: 7, IntInRange: 7}},
		{`"100"`, got{Has: true, String: "100", StringOK: true, Bool: true, Strings: []string{"def"}, Int: 7, IntInRange: 7}},
		{`""`, got{Has: true, String: "", StringOK: true, Bool: true, Strings: []string{"def"}, Int: 7, IntInRange: 7}},
		{`1.5`, got{Has: true, String: "def", Bool: true, Strings: []string{"def"}, Int: 7, IntInRange: 7}},
		{`1e2`, got{Has: true, String: "def", Bool: true, Strings: []string{"def"}, Int: 7, IntInRange: 7}},
		{`99999999999999999999`, got{Has: true, String: "def", Bool: true, Strings: []string{"def"}, Int: math.MaxInt64, IntInRange: 7}},
		{`-99999999999999999999`, got{Has: true, String: "def", Bool: true, Strings: []string{"def"}, Int: math.MinInt64, IntInRange: 7}},
		{`null`, got{Has: true, String: "def", Bool: true, Strings: []string{"def"}, Int: 7, IntInRange: 7}},
		{`[]`, got{Has: true, String: "def", Bool: true, Int: 7, IntInRange: 7, Objects: []bool{}}},
		{`["a", 1, null, "b", {}]`, got{Has: true, String: "def", Bool: true, Strings: []string{"a", "b"}, Int: 7, IntInRange: 7, Objects: []bool{false, false, false, false, true}}},
		{`{}`, got{Has: true, String: "def", Bool: true, Strings: []string{"def"}, Int: 7, IntInRange: 7}},
		{`{"v": "x"}`, got{Has: true, String: "def", Bool: true, Strings: []string{"def"}, Int: 7, IntInRange: 7, SubV: "x"}},
		{``, got{String: "def", Bool: true, Strings: []string{"def"}, Int: 7, IntInRange: 7}},
	}
	for _, c := range cases {
		o := decodeOptions(t, optionText(c.value))
		g := got{Has: o.Has("o"), String: o.String("o", "def"), Bool: o.Bool("o", true), Strings: o.Strings("o", []string{"def"}),
			Int: o.Int("o", 7), IntInRange: o.IntInRange("o", 7), SubV: o.Sub("o").String("v", "")}
		_, g.StringOK = o.StringOK("o")
		if objs := o.Objects("o"); objs != nil {
			g.Objects = []bool{}
			for _, obj := range objs {
				g.Objects = append(g.Objects, obj.OK)
			}
		}
		if diff := cmp.Diff(c.want, g); diff != "" {
			t.Errorf("Options accessors of %s (-want +got):\n%s", optionText(c.value), diff)
		}
	}
}

// TestOptionsGoValues: a map built in Go (tests, the setup check's own items) may hold Go numbers.
func TestOptionsGoValues(t *testing.T) {
	o := NewOptions(map[string]any{"int": 5, "int64": int64(6), "float": 2.9})
	got := []int{o.Int("int", 0), o.Int("int64", 0), o.Int("float", 0), o.IntInRange("int", 0), o.IntInRange("int64", 0), o.IntInRange("float", 0)}
	if diff := cmp.Diff([]int{5, 6, 0, 5, 0, 2}, got); diff != "" {
		t.Errorf("Int and IntInRange of int 5, int64 6, float64 2.9 (-want +got):\n%s", diff)
	}
}

// TestOptionsZero: the zero Options and a nil map have no names.
func TestOptionsZero(t *testing.T) {
	for _, o := range []Options{{}, NewOptions(nil)} {
		if o.Has("x") || o.Len() != 0 || o.String("x", "d") != "d" || o.Sub("x").Len() != 0 || o.Objects("x") != nil {
			t.Errorf("Options %+v: want no names", o)
		}
	}
}
