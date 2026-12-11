package model

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Options is an entry's `options` object of dispatch.json (and a setup item's nested `options`),
// read through accessors that coerce one value each. The coercion contract: an accessor takes a
// value only when it has the JSON type the accessor names; any other value (a number for a string,
// a string for a number, null, a list for an object) and an absent name give the caller's default,
// never an error. So a handler with a wrong-typed option behaves as without it, as the golden
// `options` cases (-1, true, "100", 1.5) pin. Numbers arrive as json.Number (dispatch decodes with
// UseNumber, so an option keeps its exact digits); the int accessors also take an int or int64 a Go
// caller puts in the map.
//
// The zero Options has no names. Each handler reads its options once into its own typed struct
// (readOptions) and reads only that struct.
type Options struct {
	raw map[string]any
}

// NewOptions wraps a decoded JSON object; nil is no options.
func NewOptions(raw map[string]any) Options { return Options{raw: raw} }

// Has reports whether name is present, whatever its value (null too).
func (o Options) Has(name string) bool {
	_, ok := o.raw[name]
	return ok
}

// Len is the number of names present.
func (o Options) Len() int { return len(o.raw) }

// String is the value of name when it is a JSON string ("" included), else def.
func (o Options) String(name, def string) string {
	if s, ok := o.raw[name].(string); ok {
		return s
	}
	return def
}

// StringOK is the value of name and true when it is a JSON string ("" included), else "" and false:
// for an option whose empty string means something other than its absence.
func (o Options) StringOK(name string) (string, bool) {
	s, ok := o.raw[name].(string)
	return s, ok
}

// Bool is the value of name when it is a JSON boolean, else def.
func (o Options) Bool(name string, def bool) bool {
	if b, ok := o.raw[name].(bool); ok {
		return b
	}
	return def
}

// Strings is the string items of name when it is a JSON list, in order, the other items dropped
// (nil when there are none); def when name is not a list.
func (o Options) Strings(name string, def []string) []string {
	list, ok := o.raw[name].([]any)
	if !ok {
		return def
	}
	var out []string
	for _, item := range list {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// Sub is name as Options when it is a JSON object, else no options.
func (o Options) Sub(name string) Options {
	m, _ := o.raw[name].(map[string]any)
	return Options{raw: m}
}

// Objects is name's items when it is a JSON list: an object item as Options with ok true, any
// other item as no options with ok false; nil when name is not a list.
func (o Options) Objects(name string) []Object {
	list, ok := o.raw[name].([]any)
	if !ok {
		return nil
	}
	out := make([]Object, len(list))
	for i, item := range list {
		m, isObject := item.(map[string]any)
		out[i] = Object{Options: Options{raw: m}, OK: isObject}
	}
	return out
}

// Object is one item of Options.Objects.
type Object struct {
	Options Options
	OK      bool // the item is a JSON object
}

var integerText = regexp.MustCompile(`^-?[0-9]+$`)

// Int is name when it is a JSON integer (digits only, no fraction or exponent), saturated at the
// int range (the JSON integer is unbounded); def for any other value, 1.5 and 1e2 included.
func (o Options) Int(name string, def int) int {
	switch n := o.raw[name].(type) {
	case json.Number:
		if !integerText.MatchString(n.String()) {
			return def
		}
		i, err := strconv.ParseInt(n.String(), 10, 64)
		if err != nil { // beyond int64
			if strings.HasPrefix(n.String(), "-") {
				return math.MinInt64
			}
			return math.MaxInt64
		}
		return int(i)
	case int:
		return n
	case int64:
		return int(n)
	}
	return def
}

// IntInRange is name when it is a JSON integer in the int64 range (strconv.ParseInt of its text);
// def for any other value, an integer beyond int64 included (Int saturates it instead). A float64 a
// Go caller puts in the map is truncated.
func (o Options) IntInRange(name string, def int) int {
	switch n := o.raw[name].(type) {
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return int(i)
		}
	case float64:
		return int(n)
	case int:
		return n
	}
	return def
}
