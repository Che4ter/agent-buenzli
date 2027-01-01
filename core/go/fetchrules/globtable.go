package fetchrules

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/fileio"
	"github.com/Che4ter/agent-buenzli/core/go/rulerequest"
)

// jsonObject is a decoded JSON object that keeps its key order.
type jsonObject struct {
	keys []string
	vals map[string]any
}

func decodeValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		if t == '[' {
			list := []any{}
			for dec.More() {
				v, err := decodeValue(dec)
				if err != nil {
					return nil, err
				}
				list = append(list, v)
			}
			_, err := dec.Token()
			return list, err
		}
		obj := &jsonObject{vals: map[string]any{}}
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return nil, err
			}
			key := kt.(string)
			v, err := decodeValue(dec)
			if err != nil {
				return nil, err
			}
			if _, dup := obj.vals[key]; !dup {
				obj.keys = append(obj.keys, key)
			}
			obj.vals[key] = v
		}
		_, err := dec.Token()
		return obj, err
	}
	return tok, nil
}

// parseJSON reads one JSON value, with nothing after it but white space.
func parseJSON(data []byte) (any, bool) {
	if !utf8.Valid(data) {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := decodeValue(dec)
	if err != nil {
		return nil, false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, false
	}
	return v, true
}

// sameNumber reports whether x and y are the same number; integers are compared at any size.
func sameNumber(x, y json.Number) bool {
	a, aInt := new(big.Int).SetString(x.String(), 10)
	b, bInt := new(big.Int).SetString(y.String(), 10)
	if aInt && bInt {
		return a.Cmp(b) == 0
	}
	fx, errX := x.Float64()
	fy, errY := y.Float64()
	return errX == nil && errY == nil && fx == fy
}

// writeJSON writes a decoded value with two spaces of indent, the keys in their order.
func writeJSON(b *strings.Builder, v any, indent string) {
	switch t := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(t))
	case string:
		b.WriteString(jsonStr(t))
	case json.Number:
		b.WriteString(t.String())
	case []string:
		list := make([]any, len(t))
		for i, s := range t {
			list[i] = s
		}
		writeJSON(b, list, indent)
	case []any:
		if len(t) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteString("[\n")
		for i, x := range t {
			b.WriteString(indent + "  ")
			writeJSON(b, x, indent+"  ")
			if i < len(t)-1 {
				b.WriteString(",")
			}
			b.WriteString("\n")
		}
		b.WriteString(indent + "]")
	case *jsonObject:
		if len(t.keys) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteString("{\n")
		for i, k := range t.keys {
			b.WriteString(indent + "  " + jsonStr(k) + ": ")
			writeJSON(b, t.vals[k], indent+"  ")
			if i < len(t.keys)-1 {
				b.WriteString(",")
			}
			b.WriteString("\n")
		}
		b.WriteString(indent + "}")
	}
}

// tableJSON is the text of glob-table.json: two spaces of indent, the rows in their order and a
// newline at the end. Projects commit the file, so its bytes stay (tests pin them).
func tableJSON(entries []tableEntry, foreign *jsonObject) string {
	obj := &jsonObject{vals: map[string]any{}}
	for _, e := range entries {
		obj.keys = append(obj.keys, e.name)
		obj.vals[e.name] = e.paths
	}
	if foreign != nil {
		for _, k := range foreign.keys {
			obj.keys = append(obj.keys, k)
			obj.vals[k] = foreign.vals[k]
		}
	}
	var b strings.Builder
	writeJSON(&b, obj, "")
	return b.String() + "\n"
}

// jsonEqual compares two decoded JSON values (objects without regard to key order).
func jsonEqual(a, b any) bool {
	switch x := a.(type) {
	case *jsonObject:
		y, ok := b.(*jsonObject)
		if !ok || len(x.keys) != len(y.keys) {
			return false
		}
		for k, v := range x.vals {
			w, has := y.vals[k]
			if !has || !jsonEqual(v, w) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !jsonEqual(x[i], y[i]) {
				return false
			}
		}
		return true
	case json.Number:
		y, ok := b.(json.Number)
		if !ok {
			return false
		}
		return x == y || sameNumber(x, y)
	}
	return a == b
}

// foreignEntries are the entries of the existing glob table for files another generator wrote, sorted.
func foreignEntries(root string, own map[string]bool, req *rulerequest.Request) (*jsonObject, error) {
	data, err := fileio.Read(filepath.Join(root, outDir, "glob-table.json"), MaxReadBytes)
	if err != nil {
		return nil, nil
	}
	old, ok := parseJSON(data)
	if !ok {
		return nil, nil
	}
	obj, isObj := old.(*jsonObject)
	if !isObj {
		return nil, nil
	}
	keys := append([]string(nil), obj.keys...)
	slices.Sort(keys)
	out := &jsonObject{vals: map[string]any{}}
	for _, k := range keys {
		if own[k] {
			continue
		}
		if _, isList := obj.vals[k].([]any); !isList {
			continue
		}
		gen, err := generatorOf(joinRooted(filepath.Join(root, outDir), k))
		if err != nil {
			return nil, err
		}
		if gen != "" && !owns(req, gen) {
			out.keys = append(out.keys, k)
			out.vals[k] = obj.vals[k]
		}
	}
	return out, nil
}

// jsonStr is s as a JSON string: only the quote, the backslash and the control characters are escaped.
func jsonStr(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		case r < 0x20:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
