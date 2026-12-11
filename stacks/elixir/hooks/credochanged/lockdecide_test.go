package credochanged

import (
	"errors"
	"io/fs"
	"testing"
	"time"
)

// fakeLock scripts the three file operations of the Windows lock; no clock, no sleeps.
type fakeLock struct {
	creates []error // one result per create call
	age     time.Duration
	ageErr  error
	remove  error
	calls   int
	removes int
}

func (f *fakeLock) ops() lockOps {
	return lockOps{
		create: func() (func(), error) {
			err := f.creates[min(f.calls, len(f.creates)-1)]
			f.calls++
			if err != nil {
				return nil, err
			}
			return func() {}, nil
		},
		age:    func() (time.Duration, error) { return f.age, f.ageErr },
		remove: func() error { f.removes++; return f.remove },
	}
}

func TestTakeLock(t *testing.T) {
	budget := 75 * time.Second
	other := errors.New("access denied")
	cases := []struct {
		name         string
		f            fakeLock
		wantGot      bool
		wantErr      bool
		wantRemovals int
	}{
		{"free", fakeLock{creates: []error{nil}}, true, false, 0},
		{"other create error", fakeLock{creates: []error{other}}, false, true, 0},
		{"held and fresh", fakeLock{creates: []error{fs.ErrExist}, age: time.Second}, false, false, 0},
		{"held, stat fails", fakeLock{creates: []error{fs.ErrExist}, ageErr: fs.ErrNotExist}, false, false, 0},
		{"stale, takeover wins", fakeLock{creates: []error{fs.ErrExist, nil}, age: 2 * budget}, true, false, 1},
		{"stale, remove lost the race", fakeLock{creates: []error{fs.ErrExist}, age: 2 * budget, remove: fs.ErrNotExist}, false, false, 1},
		{"stale, second create lost the race (exist)", fakeLock{creates: []error{fs.ErrExist, fs.ErrExist}, age: 2 * budget}, false, false, 1},
		{"stale, second create lost the race (not exist)", fakeLock{creates: []error{fs.ErrExist, fs.ErrNotExist}, age: 2 * budget}, false, false, 1},
		{"stale, remove denied (sharing violation)", fakeLock{creates: []error{fs.ErrExist}, age: 2 * budget, remove: fs.ErrPermission}, false, false, 1},
		{"stale, remove other error", fakeLock{creates: []error{fs.ErrExist}, age: 2 * budget, remove: other}, false, false, 1},
		{"stale, second create other error", fakeLock{creates: []error{fs.ErrExist, other}, age: 2 * budget}, false, true, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			release, got, err := takeLock(c.f.ops(), budget)
			if got != c.wantGot || (err != nil) != c.wantErr || (got && release == nil) || c.f.removes != c.wantRemovals {
				t.Errorf("%s: got=%v err=%v removes=%d, want got=%v err=%v removes=%d", c.name, got, err, c.f.removes, c.wantGot, c.wantErr, c.wantRemovals)
			}
		})
	}
}
