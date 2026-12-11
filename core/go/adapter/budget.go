package adapter

import (
	"strings"
	"unicode/utf8"

	"github.com/Che4ter/agent-buenzli/core/go/model"
)

// Output budget. Units, stated once here:
//   - Claude Code: 10,000 characters of additionalContext, counted as UTF-16 code units
//     (a character outside the BMP is 2).
//   - Codex: 4 x the registration's additionalContextLimit, in UTF-8 bytes (Codex counts
//     approximate tokens as bytes / 4); a limit of 0 = no cap; no limit registered = 2,500 tokens.
const (
	claudeMax       = 10000 // UTF-16 code units
	codexBytesPerTk = 4     // UTF-8 bytes per Codex token
	codexDefaultTk  = 2500  // Codex tokens when a registration names no limit
	pieceSeparator  = "\n\n"
)

// BudgetFor is the output budget of a neutral event on a harness; limits maps a neutral event to
// the Codex additionalContextLimit in tokens (dispatch.json "context_limits"), nil for none.
func BudgetFor(harness model.Harness, kind model.EventKind, limits map[model.EventKind]int) model.Budget {
	if harness != model.Codex {
		return model.Budget{Unit: model.UTF16, Max: claudeMax}
	}
	tokens, ok := limits[kind]
	if !ok {
		tokens = codexDefaultTk
	}
	if tokens < 0 {
		tokens = 0
	}
	return model.Budget{Unit: model.Bytes, Max: codexBytesPerTk * tokens}
}

// Shorten joins pieces with sep. When the result is longer than b.Max (in b.Unit) it keeps whole
// pieces in order while they fit, cuts the first piece that does not fit at the last line break
// that fits (at the last character that fits when the piece has no line break in range), drops the
// pieces after it and ends with b.Note(N), N = the dropped pieces. The note and the line break
// before it are reserved inside Max. A cut never splits a UTF-8 sequence or a UTF-16 surrogate
// pair. b.Max 0 = no cap.
func Shorten(pieces []string, sep string, b model.Budget) string {
	joined := strings.Join(pieces, sep)
	if b.Max <= 0 || b.Len(joined) <= b.Max {
		return joined
	}
	var kept []string
	used := 0
	for i, p := range pieces {
		dropped := len(pieces) - i - 1
		reserve := b.Len("\n" + b.Note(dropped))
		cost := b.Len(p)
		if len(kept) > 0 {
			cost += b.Len(sep)
		}
		if used+cost+reserve <= b.Max {
			kept = append(kept, p)
			used += cost
			continue
		}
		if r2 := b.Len("\n" + b.Note(dropped+1)); r2 > reserve {
			reserve = r2 // the cut may drop this piece too, and its note may be a digit longer
		}
		room := b.Max - used - reserve
		if len(kept) > 0 {
			room -= b.Len(sep)
		}
		if cut := cutAtLine(p, room, b); cut != "" {
			kept = append(kept, cut)
		} else {
			dropped++ // the piece itself is dropped: it counts with the later ones
		}
		return finish(kept, sep, b, dropped)
	}
	return joined // unreachable: the total is over Max, so some piece does not fit
}

func finish(kept []string, sep string, b model.Budget, dropped int) string {
	note := b.Note(dropped)
	if len(kept) == 0 {
		if b.Len(note) > b.Max {
			return "" // the note alone is longer than the budget: nothing fits
		}
		return note
	}
	return strings.Join(kept, sep) + "\n" + note
}

// cutAtLine is the longest prefix of s of at most room units of b ending before a line break, or
// the longest whole-character prefix when no line break is in range; "" when room is not positive.
func cutAtLine(s string, room int, b model.Budget) string {
	if room <= 0 {
		return ""
	}
	used, end, lastBreak := 0, 0, -1
	for i, r := range s {
		// size tells a genuine U+FFFD (3 bytes) from an invalid byte (1 byte), which the range
		// loop both yields as utf8.RuneError
		_, size := utf8.DecodeRuneInString(s[i:])
		w := size
		if b.Unit == model.UTF16 {
			w = 1
			if r >= 0x10000 {
				w = 2
			}
		}
		if used+w > room {
			break
		}
		if r == '\n' {
			lastBreak = i
		}
		used += w
		end = i + size
	}
	if end == len(s) {
		return s // not reached when the caller found the piece too long; kept for safety
	}
	if lastBreak > 0 {
		return strings.TrimRight(s[:lastBreak], "\r")
	}
	return s[:end]
}
