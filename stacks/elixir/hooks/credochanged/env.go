package credochanged

import (
	"errors"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

// pyInt parses a decimal integer: surrounding whitespace, a sign, digits with single
// underscores between them.
func pyInt(s string) (int64, bool) {
	s = strings.TrimFunc(s, func(r rune) bool {
		return r == ' ' || (r >= '\t' && r <= '\r') || (r >= 0x1c && r <= 0x1f) || r == 0x85 || r == 0xa0
	})
	neg := false
	if s != "" && (s[0] == '+' || s[0] == '-') {
		neg = s[0] == '-'
		s = s[1:]
	}
	if s == "" || s[0] == '_' || s[len(s)-1] == '_' || strings.Contains(s, "__") {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.ReplaceAll(s, "_", ""), 10, 64)
	if err != nil || strings.HasPrefix(strings.ReplaceAll(s, "_", ""), "+") || strings.HasPrefix(strings.ReplaceAll(s, "_", ""), "-") {
		return 0, false
	}
	if neg {
		n = -n
	}
	return n, true
}

// envBudget is BUENZLI_CREDO_BUDGET in seconds. A value that is no integer is errBudgetNotInteger;
// Handle returns it, the dispatch logs it and the hook adds nothing.
func envBudget() (time.Duration, error) {
	raw, set := os.LookupEnv("BUENZLI_CREDO_BUDGET")
	if !set {
		raw = strconv.Itoa(defaultBudget)
	}
	n, ok := pyInt(raw)
	if !ok {
		return 0, errBudgetNotInteger
	}
	if n > int64(math.MaxInt64/int64(time.Second)) {
		n = int64(math.MaxInt64 / int64(time.Second))
	}
	if n < -int64(math.MaxInt64/int64(time.Second)) {
		n = -int64(math.MaxInt64 / int64(time.Second))
	}
	return time.Duration(n) * time.Second, nil
}

// errBudgetNotInteger is a BUENZLI_CREDO_BUDGET that is no integer.
var errBudgetNotInteger = errors.New("BUENZLI_CREDO_BUDGET is not an integer")
