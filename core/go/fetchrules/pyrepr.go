package fetchrules

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/BurntSushi/toml"
)

// maxReprRunes bounds a value in a refusal message (policy): a longer one ends in " ...".
const maxReprRunes = 2000

// pyRepr is the text of a decoded TOML value in refusal messages, in Python repr form (kept
// byte-identical with 0.4.0 output up to maxReprRunes; tests pin it); a table's keys come out sorted.
func pyRepr(v any) string { return reprValue(v, nil) }

// reprValue is pyRepr with the keys of a table in document order: a key is placed by the first
// position of its name in the decoder's key list (a table's own order is not kept past the decoder).
func reprValue(v any, keys []toml.Key) string {
	pos := make(map[string]int, len(keys))
	for i, k := range keys {
		if len(k) > 0 {
			if _, seen := pos[k[len(k)-1]]; !seen {
				pos[k[len(k)-1]] = i
			}
		}
	}
	text := reprAt(v, pos)
	if r := []rune(text); len(r) > maxReprRunes {
		return string(r[:maxReprRunes]) + " ..."
	}
	return text
}

// reprAt is the whole text of reprValue; pos places the keys of a table.
func reprAt(v any, pos map[string]int) string {
	switch t := v.(type) {
	case nil:
		return "None"
	case bool:
		if t {
			return "True"
		}
		return "False"
	case int64:
		return strconv.FormatInt(t, 10)
	case float64:
		return pyFloat(t)
	case string:
		return pyReprStr(t)
	case time.Time:
		return pyDatetime(t)
	case []any:
		parts := make([]string, len(t))
		for i, x := range t {
			parts[i] = reprAt(x, pos)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case map[string]any:
		names := sortedKeys(t)
		slices.SortStableFunc(names, func(a, b string) int {
			pa, okA := pos[a]
			pb, okB := pos[b]
			switch {
			case okA && okB:
				return cmp.Compare(pa, pb)
			case okA:
				return -1
			case okB:
				return 1
			}
			return 0
		})
		parts := make([]string, 0, len(names))
		for _, k := range names {
			parts = append(parts, pyReprStr(k)+": "+reprAt(t[k], pos))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return fmt.Sprint(v)
}

// pyDatetime is the repr form of a TOML date, time or date-time (kept byte-identical with 0.4.0
// output; tests pin it). The decoder reads all four into time.Time and names the local kinds in the location.
func pyDatetime(t time.Time) string {
	us := t.Nanosecond() / 1000
	clock := func() string {
		args := []string{strconv.Itoa(t.Hour()), strconv.Itoa(t.Minute())}
		switch {
		case us != 0:
			args = append(args, strconv.Itoa(t.Second()), strconv.Itoa(us))
		case t.Second() != 0:
			args = append(args, strconv.Itoa(t.Second()))
		}
		return strings.Join(args, ", ")
	}
	date := fmt.Sprintf("%d, %d, %d", t.Year(), int(t.Month()), t.Day())
	switch t.Location().String() {
	case "date-local":
		return "datetime.date(" + date + ")"
	case "time-local":
		return "datetime.time(" + clock() + ")"
	case "datetime-local":
		return "datetime.datetime(" + date + ", " + clock() + ")"
	}
	_, off := t.Zone()
	tz := "datetime.timezone.utc"
	if off != 0 {
		delta := fmt.Sprintf("seconds=%d", off)
		if off < 0 {
			delta = fmt.Sprintf("days=-1, seconds=%d", 86400+off)
		}
		tz = "datetime.timezone(datetime.timedelta(" + delta + "))"
	}
	return "datetime.datetime(" + date + ", " + clock() + ", tzinfo=" + tz + ")"
}

func pyFloat(f float64) string {
	switch {
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	case math.IsNaN(f):
		return "nan"
	}
	s := strconv.FormatFloat(f, 'e', -1, 64) // shortest digits, then the repr layout rule
	mant, expS, _ := strings.Cut(s, "e")
	exp, _ := strconv.Atoi(expS)
	if exp < -4 || exp >= 16 {
		sign := "+"
		if exp < 0 {
			sign, exp = "-", -exp
		}
		return fmt.Sprintf("%se%s%02d", mant, sign, exp)
	}
	s = strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.ContainsAny(s, ".") {
		s += ".0"
	}
	return s
}

// pyReprStr is the repr form of a string: single quotes unless the text holds a ' and no ", backslash, \n \r \t,
// other non-printable characters as \xNN, \uNNNN or \UNNNNNNNN.
func pyReprStr(s string) string {
	quote := byte('\'')
	if strings.Contains(s, "'") && !strings.Contains(s, `"`) {
		quote = '"'
	}
	var b strings.Builder
	b.WriteByte(quote)
	for _, r := range s {
		switch {
		case r == rune(quote) || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == ' ' || (r > ' ' && unicode.IsPrint(r)):
			b.WriteRune(r)
		case r < 0x100:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r < 0x10000:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			fmt.Fprintf(&b, `\U%08x`, r)
		}
	}
	b.WriteByte(quote)
	return b.String()
}
