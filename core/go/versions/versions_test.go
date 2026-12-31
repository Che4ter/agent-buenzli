package versions

import (
	"cmp"
	"fmt"
	"os"
	"strings"
	"testing"
)

// TestParse: the table holds the SemVer 2.0.0 examples (https://semver.org, rule INPUT-02) next to the
// forms the setup check meets (a leading v, build metadata) and the pins it must refuse.
func TestParse(t *testing.T) {
	ok := []struct {
		in   string
		want V
	}{
		{"0.5.0", V{0, 5, 0, ""}},
		{"v0.5.0", V{0, 5, 0, ""}},
		{"0.5.0-rc.2", V{0, 5, 0, "rc.2"}},
		{"1.0.0+build.1", V{1, 0, 0, ""}},
		{"1.0.0-alpha+001", V{1, 0, 0, "alpha"}},
		{"1.0.0-0.3.7", V{1, 0, 0, "0.3.7"}},
		{"1.0.0-x.7.z.92", V{1, 0, 0, "x.7.z.92"}},
	}
	for _, c := range ok {
		t.Run(c.in, func(t *testing.T) {
			got, err := Parse(c.in)
			if err != nil || got != c.want {
				t.Errorf("Parse(%q) = %+v, %v; want %+v", c.in, got, err, c.want)
			}
		})
	}
	for _, in := range []string{"0.5", "05.0.0", "0.5.0-", "1.0.0-01", "v", "",
		"0123456789abcdef0123456789abcdef01234567", "1.0.0-a..b", "1.0.0+", "1.2.x.4", "1.2"} {
		t.Run(fmt.Sprintf("%q", in), func(t *testing.T) {
			if v, err := Parse(in); err == nil {
				t.Errorf("Parse(%q) = %+v, want an error", in, v)
			}
		})
	}
}

func TestCheck(t *testing.T) {
	cases := map[string]Verdict{
		"0.12.9": ProjectOlder, "0.13.0": InRange, "0.14.0-rc.1": InRange, "0.14.9": InRange,
		"0.15.0": ProjectNewer, "1.0.0": ProjectNewer,
	}
	for in, want := range cases {
		t.Run(in, func(t *testing.T) {
			v, err := Parse(in)
			if err != nil {
				t.Fatal(err)
			}
			if got := Check(v); got != want {
				t.Errorf("Check(%s) = %v, want %v", in, got, want)
			}
		})
	}
}

func TestChangelogStatesRange(t *testing.T) {
	b, err := os.ReadFile("../../../CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	if want := "Supported range: " + RangeText(); !strings.Contains(string(b), want) {
		t.Errorf("CHANGELOG.md lacks %q", want)
	}
}

// TestRangeFollowsVersionFile: the supported range ends at the release's own minor, so a release
// cannot call its own projects newer; the text is derived from VERSION, not written out.
func TestRangeFollowsVersionFile(t *testing.T) {
	b, err := os.ReadFile("../../../VERSION")
	if err != nil {
		t.Fatal(err)
	}
	v, err := Parse(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	if Newest.Major != v.Major || Newest.Minor != v.Minor {
		t.Errorf("Newest %d.%d is not VERSION %d.%d", Newest.Major, Newest.Minor, v.Major, v.Minor)
	}
	if Oldest.Major != Newest.Major || Oldest.Minor != Newest.Minor-1 {
		t.Errorf("Oldest %d.%d is not Newest %d.%d - 1 minor", Oldest.Major, Oldest.Minor, Newest.Major, Newest.Minor)
	}
	want := fmt.Sprintf("%d.%d to %d.%d", v.Major, v.Minor-1, v.Major, v.Minor)
	if RangeText() != want {
		t.Errorf("RangeText = %q, want %q", RangeText(), want)
	}
}

func TestParseRefusesTenDigitComponent(t *testing.T) {
	if _, err := Parse("1.2.1234567890"); err == nil {
		t.Error("a ten-digit component was accepted")
	}
	if v, err := Parse("1.2.123456789"); err != nil || v.Patch != 123456789 {
		t.Errorf("nine digits: %+v %v", v, err)
	}
}

func TestHeadersIsV1(t *testing.T) {
	if len(headers) != 1 || headers[0] != 1 {
		t.Errorf("got headers %v, want [1]", headers)
	}
	for _, c := range []struct {
		n    int
		want bool
	}{{0, false}, {1, true}, {2, false}} {
		t.Run(fmt.Sprint(c.n), func(t *testing.T) {
			if got := ReadsHeader(c.n); got != c.want {
				t.Errorf("got ReadsHeader(%d) %v, want %v", c.n, got, c.want)
			}
		})
	}
}

// TestCompare: the precedence chain of SemVer 2.0.0 section 11 (https://semver.org), then the
// numeric parts, which compare as numbers and not as text.
func TestCompare(t *testing.T) {
	chain := []string{"1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta", "1.0.0-beta.2",
		"1.0.0-beta.11", "1.0.0-rc.1", "1.0.0-rc.9999999999", "1.0.0-rc.10000000000", "1.0.0",
		"1.0.2", "1.0.10", "1.2.0", "1.10.0", "2.0.0", "10.0.0"}
	for i, a := range chain {
		for j, b := range chain {
			t.Run(a+" "+b, func(t *testing.T) {
				va, errA := Parse(a)
				vb, errB := Parse(b)
				if errA != nil || errB != nil {
					t.Fatal(errA, errB)
				}
				if got, want := va.Compare(vb), cmp.Compare(i, j); got != want {
					t.Errorf("Compare(%s, %s) = %d, want %d", a, b, got, want)
				}
			})
		}
	}
}

// TestCompareNumberBelowHyphen: a number is below a non-numeric identifier also where ASCII
// sorts the other way round (a leading hyphen), SemVer 2.0.0 section 11.
func TestCompareNumberBelowHyphen(t *testing.T) {
	number, hyphen := V{Major: 1, Pre: "1"}, V{Major: 1, Pre: "-x"}
	if got := number.Compare(hyphen); got != -1 {
		t.Errorf("Compare(1.0.0-1, 1.0.0--x) = %d, want -1", got)
	}
	if got := hyphen.Compare(number); got != 1 {
		t.Errorf("Compare(1.0.0--x, 1.0.0-1) = %d, want 1", got)
	}
}

func TestAtLeastMinor(t *testing.T) {
	cases := []struct {
		pin  string
		want bool
	}{
		{"v0.9.0", true}, {"0.9.0", true}, {"v0.9.0-rc.1", true}, {"v0.9.3", true}, {"v0.10.0", true},
		{"v1.0.0", true}, {"v0.7.9", false}, {"v0.0.0-dev", false}, {"", false}, {"main", false},
		{"0123456789abcdef0123456789abcdef01234567", false},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%q", c.pin), func(t *testing.T) {
			if got := AtLeastMinor(c.pin, 0, 8); got != c.want {
				t.Errorf("AtLeastMinor(%q, 0, 8) = %v, want %v", c.pin, got, c.want)
			}
		})
	}
	t.Run("a lower major", func(t *testing.T) {
		if AtLeastMinor("0.10.0", 1, 0) {
			t.Error(`AtLeastMinor("0.10.0", 1, 0) = true, want false`)
		}
	})
}

func TestRelease(t *testing.T) {
	for _, tc := range []struct {
		in, tag string
		v       V
		ok      bool
	}{
		{"0.9.0", "v0.9.0", V{Minor: 9}, true},
		{"v1.2.3+build", "v1.2.3", V{Major: 1, Minor: 2, Patch: 3}, true},
		{"0.9.0-rc.1", "", V{}, false},
		{"dev", "", V{}, false},
	} {
		t.Run(tc.in, func(t *testing.T) {
			v, tag, ok := Release(tc.in)
			if v != tc.v || tag != tc.tag || ok != tc.ok {
				t.Errorf("Release(%q) = %+v, %q, %v, want %+v, %q, %v", tc.in, v, tag, ok, tc.v, tc.tag, tc.ok)
			}
		})
	}
}

func TestIsMinorTag(t *testing.T) {
	for s, want := range map[string]bool{
		"v0.9": true, "v12.0": true, (V{Major: 1, Minor: 2, Patch: 3, Pre: "rc.1"}).MinorTag(): true,
		"": false, "0.9": false, "v0": false, "v0.9.0": false, "v0.08": false, "v0.9-rc": false, "v0.9+b": false, " v0.9": false,
	} {
		t.Run(s, func(t *testing.T) {
			if got := IsMinorTag(s); got != want {
				t.Errorf("IsMinorTag(%q) = %v, want %v", s, got, want)
			}
		})
	}
}
