package scheduler

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// startAsync runs s.Start in a goroutine and returns a channel with its result.
func startAsync(ctx context.Context, s *Scheduler) <-chan error {
	done := make(chan error, 1)
	go func() { done <- s.Start(ctx) }()
	return done
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(1500 * time.Millisecond)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func waitDone(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(2 * time.Second):
		t.Fatal("Start did not return")
		return nil
	}
}

func TestScheduler_RunsImmediatelyAndPeriodically(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var runs atomic.Int32
	s := New(quiet())
	if err := s.Add(Task{Name: "a", Interval: 10 * time.Millisecond, Run: func(context.Context) error {
		runs.Add(1)
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	done := startAsync(ctx, s)
	waitFor(t, "at least 3 runs", func() bool { return runs.Load() >= 3 })
	cancel()
	if err := waitDone(t, done); err != nil {
		t.Fatalf("Start: %v", err)
	}
}

func TestScheduler_RunsImmediately(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var runs atomic.Int32
	s := New(quiet())
	_ = s.Add(Task{Name: "a", Interval: time.Hour, Run: func(context.Context) error {
		runs.Add(1)
		return nil
	}})
	done := startAsync(ctx, s)
	waitFor(t, "first run", func() bool { return runs.Load() >= 1 })
	cancel()
	waitDone(t, done)
}

func TestScheduler_NoOverlap(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var cur, max, runs atomic.Int32
	var logs bytes.Buffer
	s := New(slog.New(slog.NewTextHandler(&syncWriter{w: &logs}, nil)))
	_ = s.Add(Task{Name: "slow", Interval: 10 * time.Millisecond, Run: func(context.Context) error {
		n := cur.Add(1)
		for {
			m := max.Load()
			if n <= m || max.CompareAndSwap(m, n) {
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
		cur.Add(-1)
		runs.Add(1)
		return nil
	}})
	done := startAsync(ctx, s)
	waitFor(t, "two completed runs", func() bool { return runs.Load() >= 2 })
	cancel()
	waitDone(t, done)
	if got := max.Load(); got != 1 {
		t.Fatalf("max concurrency = %d, want 1", got)
	}
	if !strings.Contains(logs.String(), "task still running, tick skipped") {
		t.Fatalf("expected skip log, got %q", logs.String())
	}
}

func TestScheduler_AfterChains(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var aRuns, bRuns, bCur, bMax atomic.Int32
	s := New(quiet())
	_ = s.Add(Task{Name: "a", Interval: 10 * time.Millisecond, Run: func(context.Context) error {
		aRuns.Add(1)
		return errors.New("a fails but b still follows")
	}})
	_ = s.Add(Task{Name: "b", After: "a", Run: func(context.Context) error {
		n := bCur.Add(1)
		if n > bMax.Load() {
			bMax.Store(n)
		}
		time.Sleep(25 * time.Millisecond) // longer than a's interval: some triggers get skipped
		bCur.Add(-1)
		bRuns.Add(1)
		return nil
	}})
	done := startAsync(ctx, s)
	waitFor(t, "b to run twice", func() bool { return bRuns.Load() >= 2 })
	cancel()
	waitDone(t, done)
	if bRuns.Load() > aRuns.Load() {
		t.Fatalf("b ran %d times, more than a (%d)", bRuns.Load(), aRuns.Load())
	}
	if bMax.Load() != 1 {
		t.Fatalf("b max concurrency = %d, want 1", bMax.Load())
	}
}

func TestScheduler_PanicRecovered(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var runs atomic.Int32
	var logs bytes.Buffer
	s := New(slog.New(slog.NewTextHandler(&syncWriter{w: &logs}, nil)))
	_ = s.Add(Task{Name: "boom", Interval: 10 * time.Millisecond, Run: func(context.Context) error {
		runs.Add(1)
		panic("kaboom")
	}})
	done := startAsync(ctx, s)
	waitFor(t, "runs after panic", func() bool { return runs.Load() >= 2 })
	cancel()
	if err := waitDone(t, done); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if !strings.Contains(logs.String(), "kaboom") {
		t.Fatalf("panic not logged: %q", logs.String())
	}
}

func TestScheduler_StopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var sawCancel, finished atomic.Bool
	started := make(chan struct{})
	var once sync.Once
	s := New(quiet())
	_ = s.Add(Task{Name: "a", Interval: time.Hour, Run: func(ctx context.Context) error {
		once.Do(func() { close(started) })
		<-ctx.Done() // the task must see the cancellation
		sawCancel.Store(true)
		time.Sleep(20 * time.Millisecond)
		finished.Store(true)
		return ctx.Err()
	}})
	done := startAsync(ctx, s)
	<-started
	cancel()
	if err := waitDone(t, done); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if !sawCancel.Load() || !finished.Load() {
		t.Fatal("Start returned before the running task finished")
	}
}

func TestScheduler_ShutdownTimeout(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	release := make(chan struct{})
	defer close(release)
	started := make(chan struct{})
	s := New(quiet())
	s.shutdownTimeout = 30 * time.Millisecond
	_ = s.Add(Task{Name: "stuck", Interval: time.Hour, Run: func(context.Context) error {
		close(started)
		<-release
		return nil
	}})
	done := startAsync(ctx, s)
	<-started
	cancel()
	if err := waitDone(t, done); err != nil {
		t.Fatalf("Start: %v", err)
	}
}

func TestScheduler_AddAndStartValidation(t *testing.T) {
	run := func(context.Context) error { return nil }
	s := New(quiet())
	if err := s.Add(Task{Name: "a", Interval: time.Second, Run: run}); err != nil {
		t.Fatal(err)
	}
	if err := s.Add(Task{Name: "a", Interval: time.Second, Run: run}); err == nil {
		t.Fatal("duplicate name accepted")
	}
	if err := s.Add(Task{Name: "", Interval: time.Second, Run: run}); err == nil {
		t.Fatal("empty name accepted")
	}
	if err := s.Add(Task{Name: "x", Interval: time.Second}); err == nil {
		t.Fatal("nil Run accepted")
	}
	if err := s.Add(Task{Name: "y", Run: run}); err == nil {
		t.Fatal("zero interval accepted")
	}
	if err := s.Add(Task{Name: "b", After: "missing", Run: run}); err != nil {
		t.Fatalf("unknown After must only fail at Start: %v", err)
	}
	if err := s.Start(t.Context()); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("Start err = %v, want unknown-task error", err)
	}
}

// syncWriter serialises writes so the log buffer can be shared between goroutines.
type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

func TestScheduler_Names_InRegistrationOrder(t *testing.T) {
	s := New(quiet())
	run := func(context.Context) error { return nil }
	if got := s.Names(); len(got) != 0 {
		t.Fatalf("Names on empty scheduler = %v, want none", got)
	}
	for _, name := range []string{"sync", "insights", "alerts"} {
		if err := s.Add(Task{Name: name, Interval: time.Hour, Run: run}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Add(Task{Name: "sync", Interval: time.Hour, Run: run}); err == nil {
		t.Fatal("duplicate Add should fail")
	}
	want := []string{"sync", "insights", "alerts"}
	if got := s.Names(); !slices.Equal(got, want) {
		t.Fatalf("Names = %v, want %v", got, want)
	}
}
