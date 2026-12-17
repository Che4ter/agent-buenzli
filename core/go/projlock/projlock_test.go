package projlock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Che4ter/agent-buenzli/core/go/errkind"
	"github.com/Che4ter/agent-buenzli/core/go/fileio"
)

// TestALockPathThatIsAFolderIsAnError runs on every OS: a folder where the lock file goes is the
// error Linux gives (open: is a directory, kind not_regular), never a busy lock, and never removed
// as a stale one (Windows creates the lock file exclusively and would read the folder as held).
func TestALockPathThatIsAFolderIsAnError(t *testing.T) {
	lock := filepath.Join(t.TempDir(), ".credo-hook.lock")
	if err := os.Mkdir(lock, 0o755); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-24 * time.Hour) // older than any budget: a lock file would be taken over
	if err := os.Chtimes(lock, old, old); err != nil {
		t.Fatal(err)
	}
	release, got, err := Acquire(t.Context(), lock)
	if release != nil {
		release()
	}
	if got || err == nil || errkind.Of(err) != errkind.NotRegular {
		t.Errorf("Acquire(%q) on a folder = got %v, err %v (kind %q), want an error of kind %q", lock, got, err, errkind.Of(err), errkind.NotRegular)
	}
	if err != nil && !errors.Is(err, syscall.EISDIR) {
		t.Errorf("Acquire(%q) error = %v, want one that Is syscall.EISDIR", lock, err)
	}
	if !fileio.IsDir(lock) {
		t.Errorf("Acquire(%q) removed the folder", lock)
	}
}

func TestAcquireBusyThenFree(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "l.lock")
	release, got, err := Acquire(t.Context(), lock)
	if err != nil || !got {
		t.Fatalf("Acquire(free) = %v, %v; want the lock", got, err)
	}
	t0 := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if _, got, err := Acquire(ctx, lock); got || err != nil {
		t.Errorf("Acquire(busy) = %v, %v; want busy, no error", got, err)
	}
	if d := time.Since(t0); d < 250*time.Millisecond {
		t.Errorf("Acquire(busy, 300ms) returned after %v; want the wait", d)
	}
	release()
	release2, got, err := Acquire(t.Context(), lock)
	if err != nil || !got {
		t.Fatalf("Acquire(after release) = %v, %v; want the lock", got, err)
	}
	release2()
}

func TestAcquireStopsAtCancel(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "l.lock")
	release, _, err := Acquire(t.Context(), lock)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(100*time.Millisecond, cancel)
	t0 := time.Now()
	if _, got, err := Acquire(ctx, lock); got || err != nil {
		t.Errorf("Acquire(cancelled) = %v, %v; want busy, no error", got, err)
	}
	if d := time.Since(t0); d > 5*time.Second {
		t.Errorf("Acquire(cancelled) took %v; want it to stop at the cancel", d)
	}
}

func TestEnqueueDrainDedup(t *testing.T) {
	q := filepath.Join(t.TempDir(), "q.pending")
	for _, f := range []string{"/p/a.ex", "/p/b.ex", "/p/a.ex"} {
		if err := Enqueue(t.Context(), q, f); err != nil {
			t.Fatalf("Enqueue(%q) = %v", f, err)
		}
	}
	got, err := Drain(t.Context(), q)
	if err != nil {
		t.Fatalf("Drain(%q) = %v", q, err)
	}
	if diff := cmp.Diff([]string{"/p/a.ex", "/p/b.ex"}, got); diff != "" {
		t.Errorf("Drain(%q) mismatch (-want +got):\n%s", q, diff)
	}
	if got, err := Drain(t.Context(), q); err != nil || len(got) != 0 {
		t.Errorf("second Drain = %v, %v; want none", got, err)
	}
}

func TestDrainMissingQueue(t *testing.T) {
	if got, err := Drain(t.Context(), filepath.Join(t.TempDir(), "none")); err != nil || len(got) != 0 {
		t.Errorf("Drain(missing) = %v, %v; want none, no error", got, err)
	}
}

func TestEnqueueRejectsALineBreak(t *testing.T) {
	q := filepath.Join(t.TempDir(), "q")
	for _, f := range []string{"", "/p/a\n/p/b", "/p/a\r"} {
		t.Run(fmt.Sprintf("%q", f), func(t *testing.T) {
			if err := Enqueue(t.Context(), q, f); err == nil {
				t.Errorf("Enqueue(%q) = nil, want an error", f)
			}
		})
	}
}

func TestConcurrentEnqueue(t *testing.T) {
	q := filepath.Join(t.TempDir(), "q.pending")
	const n = 50
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- Enqueue(t.Context(), q, fmt.Sprintf("/p/f%02d.ex", i))
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("Enqueue = %v", err)
		}
	}
	got, err := Drain(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	var want []string
	for i := range n {
		want = append(want, fmt.Sprintf("/p/f%02d.ex", i))
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Drain after %d concurrent Enqueue mismatch (-want +got):\n%s", n, diff)
	}
}

// holdGuard takes the guard of the queue at q for the rest of the test.
func holdGuard(t *testing.T, q string) {
	t.Helper()
	release, got, err := Acquire(t.Context(), q+".guard")
	if err != nil || !got {
		t.Fatalf("Acquire(%s.guard) = %v, %v; want the guard", q, got, err)
	}
	t.Cleanup(release)
}

// TestGuardWaitEndsAtCancel: a held guard and a cancelled ctx end Enqueue and Drain at once with
// ctx.Err, not after the guard's own 5 s bound.
func TestGuardWaitEndsAtCancel(t *testing.T) {
	calls := map[string]func(ctx context.Context, q string) error{
		"Enqueue": func(ctx context.Context, q string) error { return Enqueue(ctx, q, "/p/a.ex") },
		"Drain": func(ctx context.Context, q string) error {
			_, err := Drain(ctx, q)
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			q := filepath.Join(t.TempDir(), "q.pending")
			holdGuard(t, q)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			t0 := time.Now()
			err := call(ctx, q)
			if !errors.Is(err, context.Canceled) {
				t.Errorf("%s(cancelled ctx, held guard) = %v, want context.Canceled", name, err)
			}
			if d := time.Since(t0); d > time.Second {
				t.Errorf("%s(cancelled ctx, held guard) took %v; want it to return at once", name, d)
			}
		})
	}
}

// TestGuardBusy: a guard held past the guard wait with a live ctx is ErrGuardBusy, for both calls.
func TestGuardBusy(t *testing.T) {
	calls := map[string]func(ctx context.Context, q string) error{
		"Enqueue": func(ctx context.Context, q string) error {
			return Enqueue(ctx, q, "/p/a.ex", WithGuardWait(50*time.Millisecond))
		},
		"Drain": func(ctx context.Context, q string) error {
			_, err := Drain(ctx, q, WithGuardWait(50*time.Millisecond))
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			q := filepath.Join(t.TempDir(), "q.pending")
			holdGuard(t, q)
			t0 := time.Now()
			if err := call(t.Context(), q); !errors.Is(err, ErrGuardBusy) {
				t.Errorf("%s(held guard) = %v, want ErrGuardBusy", name, err)
			}
			if d := time.Since(t0); d > time.Second {
				t.Errorf("%s(held guard) took %v; want under 1 s", name, d)
			}
		})
	}
}

// TestGuardWaitNotPositiveIsOneAttempt: WithGuardWait(0) or below makes one attempt on the guard
// and does not wait: a free guard is taken, a held one is ErrGuardBusy at once.
func TestGuardWaitNotPositiveIsOneAttempt(t *testing.T) {
	for _, d := range []time.Duration{0, -time.Second} {
		t.Run(d.String(), func(t *testing.T) {
			q := filepath.Join(t.TempDir(), "q.pending")
			if err := Enqueue(t.Context(), q, "/p/a.ex", WithGuardWait(d)); err != nil {
				t.Errorf("Enqueue(free guard, WithGuardWait(%v)) = %v, want nil", d, err)
			}
			holdGuard(t, q)
			t0 := time.Now()
			if _, err := Drain(t.Context(), q, WithGuardWait(d)); !errors.Is(err, ErrGuardBusy) {
				t.Errorf("Drain(held guard, WithGuardWait(%v)) = %v, want ErrGuardBusy", d, err)
			}
			if el := time.Since(t0); el > 150*time.Millisecond {
				t.Errorf("Drain(held guard, WithGuardWait(%v)) took %v; want one attempt, no wait", d, el)
			}
		})
	}
}

// enqueueLive is a put-back that refuses a ctx already done, as a queue write would that has to
// wait for the guard, then appends file to the queue at q.
func enqueueLive(q, file string) func(qctx context.Context) error {
	return func(qctx context.Context) error {
		if err := qctx.Err(); err != nil {
			return err
		}
		return Enqueue(qctx, q, file)
	}
}

// TestPutBackLaterCallAfterSuccess: a put-back that succeeded does not use up the bound; a later
// one, past the first one's wait, gets a live ctx of its own.
func TestPutBackLaterCallAfterSuccess(t *testing.T) {
	const wait = 100 * time.Millisecond
	q := filepath.Join(t.TempDir(), "q.pending")
	var p PutBack
	if err := p.Run(t.Context(), wait, enqueueLive(q, "/p/a.ex")); err != nil {
		t.Fatalf("first Run(free guard) = %v, want nil", err)
	}
	time.Sleep(wait * 5 / 2)
	if err := p.Run(t.Context(), wait, enqueueLive(q, "/p/b.ex")); err != nil {
		t.Errorf("second Run(free guard, after %v) = %v, want nil", wait*5/2, err)
	}
	got, err := Drain(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"/p/a.ex", "/p/b.ex"}, got); diff != "" {
		t.Errorf("queue after two Run mismatch (-want +got):\n%s", diff)
	}
}

// TestPutBackSkipsAfterTimeout: a put-back that ran out of its wait behind a held guard makes
// every later Run of the same PutBack return ErrPutBackSkipped at once, without calling put.
func TestPutBackSkipsAfterTimeout(t *testing.T) {
	const wait = 100 * time.Millisecond
	q := filepath.Join(t.TempDir(), "q.pending")
	holdGuard(t, q)
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // the run's ctx is done: put-backs ignore its end
	var p PutBack
	t0 := time.Now()
	err := p.Run(ctx, wait, func(qctx context.Context) error { return Enqueue(qctx, q, "/p/a.ex") })
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("first Run(held guard) = %v, want context.DeadlineExceeded", err)
	}
	if el := time.Since(t0); el < wait*9/10 || el > time.Second {
		t.Errorf("first Run(held guard) took %v; want about %v", el, wait)
	}
	called := false
	t0 = time.Now()
	err = p.Run(ctx, wait, func(context.Context) error { called = true; return nil })
	if !errors.Is(err, ErrPutBackSkipped) || called {
		t.Errorf("second Run = %v, put called %v; want ErrPutBackSkipped, not called", err, called)
	}
	if el := time.Since(t0); el > 50*time.Millisecond {
		t.Errorf("second Run took %v; want it to return at once", el)
	}
	if k := errkind.Of(ErrPutBackSkipped); k != errkind.Timeout {
		t.Errorf("errkind.Of(ErrPutBackSkipped) = %q, want %q", k, errkind.Timeout)
	}
}

// TestPutBackNonTimeoutErrorKeepsTheBound: a put-back that fails for a reason other than the end of
// its own wait does not use up the bound; a later Run still calls put.
func TestPutBackNonTimeoutErrorKeepsTheBound(t *testing.T) {
	tests := []struct {
		name string
		err  func() error
	}{
		{"plain error", func() error { return errors.New("disk") }},
		{"deadline of a ctx put made itself", func() error {
			inner, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
			defer cancel()
			<-inner.Done()
			return inner.Err()
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var p PutBack
			want := tc.err()
			if err := p.Run(t.Context(), time.Minute, func(context.Context) error { return want }); !errors.Is(err, want) {
				t.Errorf("first Run = %v, want %v", err, want)
			}
			called := false
			err := p.Run(t.Context(), time.Minute, func(context.Context) error { called = true; return nil })
			if err != nil || !called {
				t.Errorf("second Run = %v, put called %v; want nil, called", err, called)
			}
		})
	}
}
