package notchecked

import (
	"testing"

	"github.com/Che4ter/agent-buenzli/core/go/model"
)

func TestAppend(t *testing.T) {
	what := []string{"folder-ü1", "folder-ü2", "folder-ü3"}
	const full = "é\nNot checked (time): folder-ü1, folder-ü2, folder-ü3"
	const one, none = "é\nNot checked (time): folder-ü1 (2 more)", "é\nNot checked (time): (3 more)"
	for _, unit := range []model.Unit{model.Bytes, model.UTF16} {
		b := model.Budget{Unit: unit, Max: 10000}
		for _, tc := range []struct {
			name, want string
			room       int
			ok         bool
		}{
			{"all fit", full, b.Len(full), true},
			{"one short of all", "é\nNot checked (time): folder-ü1, folder-ü2 (1 more)", b.Len(full) - 1, true},
			{"one fits", one, b.Len(one), true},
			{"only the count fits", none, b.Len(one) - 1, true},
			{"not even the count", "é", b.Len(none) - 1, false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got, ok := Append(model.HookEnv{Budget: b, Room: tc.room}, "é", "time", what)
				if got != tc.want || ok != tc.ok {
					t.Errorf("Append(unit %v, room %d) = %q, %v, want %q, %v", unit, tc.room, got, ok, tc.want, tc.ok)
				}
			})
		}
	}
	got, ok := Append(model.HookEnv{}, "", "time", what)
	if want := Line("time", what...); got != want || !ok {
		t.Errorf("Append with no cap and no text = %q, %v, want %q, true", got, ok, want)
	}
}
