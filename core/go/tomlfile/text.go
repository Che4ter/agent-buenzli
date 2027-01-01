package tomlfile

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// maxTextRunes bounds a printed value (policy): a longer one ends in " ...".
const maxTextRunes = 2000

// Text is a decoded value as a message shows it, close to how TOML writes it: "a string", true,
// ["a", 1], {key = 1} with sorted keys. nil, the value of a key that is not there, is "nothing".
func Text(v any) string {
	text := valueText(v)
	if r := []rune(text); len(r) > maxTextRunes {
		return string(r[:maxTextRunes]) + " ..."
	}
	return text
}

func valueText(v any) string {
	switch t := v.(type) {
	case nil:
		return "nothing"
	case string:
		return strconv.Quote(t)
	case float64:
		return floatText(t)
	case time.Time:
		return timeText(t)
	case []any:
		parts := make([]string, len(t))
		for i, x := range t {
			parts[i] = valueText(x)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case map[string]any:
		parts := make([]string, 0, len(t))
		for _, k := range slices.Sorted(maps.Keys(t)) {
			parts = append(parts, keyText(k)+" = "+valueText(t[k]))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return fmt.Sprint(v)
}

// keyText is a key as TOML writes it: bare where it can be, else quoted.
func keyText(k string) string {
	bare := k != "" && !strings.ContainsFunc(k, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' && r != '-'
	})
	if bare {
		return k
	}
	return strconv.Quote(k)
}

// floatText is f as TOML writes it: never without a point or an exponent, which would be an integer.
func floatText(f float64) string {
	switch {
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	case math.IsNaN(f):
		return "nan"
	}
	text := strconv.FormatFloat(f, 'g', -1, 64)
	if !strings.ContainsAny(text, ".e") {
		text += ".0"
	}
	return text
}

// timeText is a date, a time or both; the decoder names the local kinds in the location.
func timeText(t time.Time) string {
	switch t.Location().String() {
	case "date-local":
		return t.Format(time.DateOnly)
	case "time-local":
		return t.Format("15:04:05.999999999")
	case "datetime-local":
		return t.Format("2006-01-02T15:04:05.999999999")
	}
	return t.Format(time.RFC3339Nano)
}
