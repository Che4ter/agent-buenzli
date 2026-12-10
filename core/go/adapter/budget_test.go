package adapter

import (
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/model"
)

var claude = model.Budget{Unit: "utf16", Max: 10000}

func utf16Len(s string) int { return len(utf16.Encode([]rune(s))) }

func TestShortenUnderBudgetUnchanged(t *testing.T) {
	got := Shorten([]string{"a", "b"}, "\n\n", claude)
	if got != "a\n\nb" {
		t.Errorf("got %q", got)
	}
	if got := Shorten([]string{strings.Repeat("x", 50000)}, "\n\n", model.Budget{Unit: "bytes"}); len(got) != 50000 {
		t.Errorf("Max 0 must not cut, got %d", len(got))
	}
}

func TestShortenCutsAtLineBreak(t *testing.T) {
	line := strings.Repeat("l", 99) + "\n" // 100 units
	piece := strings.Repeat(line, 150)
	got := Shorten([]string{piece}, "\n\n", claude)
	if utf16Len(got) > 10000 {
		t.Errorf("over budget: %d", utf16Len(got))
	}
	note := claude.Note(0)
	if !strings.HasSuffix(got, "\n"+note) {
		t.Errorf("no note at the end: %q", got[len(got)-120:])
	}
	body := strings.TrimSuffix(got, "\n"+note)
	if !strings.HasSuffix(body, "l") || strings.Count(body, "\n") != strings.Count(body, "l")/99-1 {
		t.Errorf("cut not at a line break: ends %q", body[len(body)-5:])
	}
	if !strings.Contains(note, "Claude Code limit of 10000 characters") || strings.Contains(note, "dropped") {
		t.Errorf("note %q", note)
	}
}

func TestShortenNeverSplitsSurrogatePair(t *testing.T) {
	for _, lead := range []string{"", "a", "ab", "abc"} { // shift the cut over both parities
		got := Shorten([]string{lead + strings.Repeat("😀", 6000)}, "\n\n", claude)
		if !utf8.ValidString(got) || utf16Len(got) > 10000 {
			t.Errorf("lead %q: valid %v, utf16 length %d", lead, utf8.ValidString(got), utf16Len(got))
		}
		if strings.Contains(got, "�") {
			t.Errorf("lead %q: replacement character in the output", lead)
		}
	}
}

func TestShortenNeverSplitsUTF8Sequence(t *testing.T) {
	b := model.Budget{Unit: "bytes", Max: 1000}
	for _, lead := range []string{"", "a", "ab", "abc"} {
		got := Shorten([]string{lead + strings.Repeat("ä€😀", 500)}, "\n\n", b)
		if !utf8.ValidString(got) || len(got) > 1000 {
			t.Errorf("lead %q: valid %v, %d bytes", lead, utf8.ValidString(got), len(got))
		}
	}
}

func TestShortenDropsLaterPieces(t *testing.T) {
	pieces := []string{strings.Repeat("a", 4000), strings.Repeat("b", 4000), strings.Repeat("c", 4000), "d", "e"}
	got := Shorten(pieces, "\n\n", claude)
	if utf16Len(got) > 10000 {
		t.Errorf("over budget: %d", utf16Len(got))
	}
	if !strings.HasPrefix(got, pieces[0]+"\n\n"+pieces[1]+"\n\n") {
		t.Errorf("whole pieces not kept")
	}
	if !strings.HasSuffix(got, "; 2 later hook outputs dropped]") || strings.Contains(got, "d") && strings.Contains(got, "\n\nd") {
		t.Errorf("tail %q", got[len(got)-100:])
	}
	// a piece that does not fit at all is dropped with the later ones, counted in N
	got = Shorten([]string{strings.Repeat("a", 9990), "second", "third"}, "\n\n", claude)
	if !strings.Contains(got, "; 2 later hook outputs dropped]") || utf16Len(got) > 10000 {
		t.Errorf("got tail %q (len %d)", got[len(got)-90:], utf16Len(got))
	}
}

func TestShortenNoteReserveHoldsForTheWorstCase(t *testing.T) {
	pieces := make([]string, 120)
	for i := range pieces {
		pieces[i] = strings.Repeat("x", 100)
	}
	for _, b := range []model.Budget{claude, {Unit: "bytes", Max: 10000}, {Unit: "bytes", Max: 400}} {
		got := Shorten(pieces, "\n\n", b)
		if b.Len(got) > b.Max {
			t.Errorf("%v: %d over", b, b.Len(got))
		}
	}
}

func TestBudgetForCodexDefaults(t *testing.T) {
	cases := []struct {
		harness string
		limits  map[string]int
		want    model.Budget
	}{
		{"claude", nil, model.Budget{Unit: "utf16", Max: 10000}},
		{"claude", map[string]int{"post_edit": 5}, model.Budget{Unit: "utf16", Max: 10000}},
		{"codex", nil, model.Budget{Unit: "bytes", Max: 10000}},
		{"codex", map[string]int{"session_start": 100}, model.Budget{Unit: "bytes", Max: 10000}},
		{"codex", map[string]int{"post_edit": 0}, model.Budget{Unit: "bytes", Max: 0}},
		{"codex", map[string]int{"post_edit": 1000}, model.Budget{Unit: "bytes", Max: 4000}},
	}
	for _, c := range cases {
		if got := BudgetFor(c.harness, "post_edit", c.limits); got != c.want {
			t.Errorf("%s %v: got %v want %v", c.harness, c.limits, got, c.want)
		}
	}
}

func TestBudgetLenUnits(t *testing.T) {
	b16, bb := model.Budget{Unit: "utf16"}, model.Budget{Unit: "bytes"}
	if b16.Len("a😀é") != 4 || bb.Len("a😀é") != 7 {
		t.Errorf("utf16 %d bytes %d", b16.Len("a😀é"), bb.Len("a😀é"))
	}
}

func TestShortenNoteLongerThanMaxReturnsNothing(t *testing.T) {
	b := model.Budget{Unit: "bytes", Max: 10}
	if got := Shorten([]string{strings.Repeat("a", 50)}, "\n\n", b); got != "" {
		t.Errorf("got %q, want nothing", got)
	}
}

func TestShortenCountsAPieceCutToNothing(t *testing.T) {
	pieces := []string{strings.Repeat("a", 9901), strings.Repeat("b", 200), "c"}
	got := Shorten(pieces, "\n\n", claude)
	if !strings.HasSuffix(got, "; 2 later hook outputs dropped]") || utf16Len(got) > 10000 {
		t.Errorf("tail %q (len %d)", got[len(got)-60:], utf16Len(got))
	}
}

// TestCutAtLineValidReplacementCharacter: a genuine U+FFFD (three valid bytes) is one character,
// never split (GO-2: it was counted as an invalid byte, so the cut ended inside it and the byte
// budget was overrun by two bytes); an invalid byte still counts as one.
func TestCutAtLineValidReplacementCharacter(t *testing.T) {
	bytesUnit := model.Budget{Unit: "bytes", Max: 100}
	s := "aaaaa�bb"
	for room, want := range map[int]string{6: "aaaaa", 7: "aaaaa", 8: "aaaaa�", 9: "aaaaa�b"} {
		got := cutAtLine(s+"cccccccc", room, bytesUnit)
		if got != want || !utf8.ValidString(got) || len(got) > room {
			t.Errorf("bytes room %d: %q, want %q", room, got, want)
		}
	}
	for room, want := range map[int]string{5: "aaaaa", 6: "aaaaa�", 7: "aaaaa�b"} {
		if got := cutAtLine(s+"cccccccc", room, claude); got != want {
			t.Errorf("utf16 room %d: %q, want %q", room, got, want)
		}
	}
	if got := cutAtLine("aa\xffbbbb", 3, bytesUnit); got != "aa\xff" {
		t.Errorf("an invalid byte: %q", got)
	}
}
