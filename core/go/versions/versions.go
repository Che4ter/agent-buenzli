// Package versions parses release versions (SemVer 2.0.0) and says whether a project's pin is
// inside the range of minor versions this plugin supports. The range is also stated
// in the root CHANGELOG.md ("Supported range: ..."); a test keeps both in step.
package versions

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// V is a parsed version. Build metadata is accepted and dropped.
type V struct {
	Major, Minor, Patch int
	Pre                 string
}

// Oldest and Newest bound the supported minor versions (Patch 0). A pre-release counts as its
// minor. Newest follows VERSION: the release commit of a minor version raises both by hand
// (core/process/public-release.md, section 5).
var (
	Oldest = V{Major: 0, Minor: 5}
	Newest = V{Major: 0, Minor: 6}
)

// headers lists the generated-rule-header versions this plugin reads.
var headers = []int{1}

// ReadsHeader reports whether this plugin reads generated-rule headers of version n.
func ReadsHeader(n int) bool { return slices.Contains(headers, n) }

// Verdict says where a version lies against the supported range.
type Verdict int

const (
	InRange Verdict = iota
	ProjectOlder
	ProjectNewer
)

// RangeText is the range as the setup check and the CHANGELOG state it.
func RangeText() string {
	return fmt.Sprintf("%d.%d to %d.%d", Oldest.Major, Oldest.Minor, Newest.Major, Newest.Minor)
}

// Check compares major and minor only; patch and pre-release do not matter.
func Check(v V) Verdict {
	switch {
	case v.Major < Oldest.Major || (v.Major == Oldest.Major && v.Minor < Oldest.Minor):
		return ProjectOlder
	case v.Major > Newest.Major || (v.Major == Newest.Major && v.Minor > Newest.Minor):
		return ProjectNewer
	}
	return InRange
}

// Parse reads a SemVer 2.0.0 version (https://semver.org, sections 2, 9 and 10) with an optional
// leading "v". Numeric identifiers have no leading zeros; a pre-release is dot-separated
// non-empty identifiers of [0-9A-Za-z-], numeric ones without leading zeros; build metadata
// follows the same grammar without the zero rule and is ignored. A numeric component has at most
// 9 digits so it fits an int on every platform.
func Parse(s string) (V, error) {
	orig := s
	s = strings.TrimPrefix(s, "v")
	var v V
	build := ""
	hasBuild := false
	if i := strings.IndexByte(s, '+'); i >= 0 {
		s, build, hasBuild = s[:i], s[i+1:], true
	}
	pre, hasPre := "", false
	if i := strings.IndexByte(s, '-'); i >= 0 {
		s, pre, hasPre = s[:i], s[i+1:], true
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return V{}, fmt.Errorf("not a version: %q", orig)
	}
	nums := [3]int{}
	for i, p := range parts {
		n, ok := numeric(p)
		if !ok {
			return V{}, fmt.Errorf("not a version: %q", orig)
		}
		nums[i] = n
	}
	if hasPre && !identifiers(pre, true) || hasBuild && !identifiers(build, false) {
		return V{}, fmt.Errorf("not a version: %q", orig)
	}
	v = V{nums[0], nums[1], nums[2], pre}
	return v, nil
}

func numeric(p string) (int, bool) {
	if p == "" || (len(p) > 1 && p[0] == '0') || len(p) > 9 {
		return 0, false
	}
	n, err := strconv.Atoi(p)
	return n, err == nil
}

func identifiers(s string, noLeadingZero bool) bool {
	for _, id := range strings.Split(s, ".") {
		if id == "" {
			return false
		}
		digits := true
		for _, c := range id {
			switch {
			case c >= '0' && c <= '9':
			case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c == '-':
				digits = false
			default:
				return false
			}
		}
		if noLeadingZero && digits && len(id) > 1 && id[0] == '0' {
			return false
		}
	}
	return true
}
