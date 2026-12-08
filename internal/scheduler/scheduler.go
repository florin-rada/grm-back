// Package scheduler runs named periodic tasks, at most one instance of each at
// a time. A task is either interval-driven or chained to run right after
// another task completes.
package scheduler

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"
)

const defaultShutdownTimeout = 30 * time.Second

// Task is a unit of periodic work.
type Task struct {
	Name     string
	Interval time.Duration // ignored when After != ""
	After    string        // run right after the named task completes (successfully or not)
	Run      func(ctx context.Context) error
}

type entry struct {
	task    Task
	running atomic.Bool
}

// Scheduler runs registered tasks. Add all tasks before calling Start.
type Scheduler struct {
	logger          *slog.Logger
	shutdownTimeout time.Duration

	mu       sync.Mutex
	tasks    map[string]*entry
	order    []*entry
	started  bool
	stopping bool

	wg sync.WaitGroup
}

// New returns an empty scheduler. A nil logger falls back to slog.Default().
func New(logger *slog.Logger) *Scheduler {
	if logger == nil {
		logger = slog.Default()
	}
	return &Scheduler{
		logger:          logger,
		shutdownTimeout: defaultShutdownTimeout,
		tasks:           make(map[string]*entry),
	}
}

// Add registers a task. It fails on an empty or duplicate name, a nil Run, or
// an interval task without a positive Interval. An After naming an unknown
// task is detected at Start.
func (s *Scheduler) Add(t Task) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return errors.New("scheduler: Add after Start")
	}
	if t.Name == "" {
		return errors.New("scheduler: task name is empty")
	}
	if t.Run == nil {
		return fmt.Errorf("scheduler: task %q has no Run", t.Name)
	}
	if t.After == "" && t.Interval <= 0 {
		return fmt.Errorf("scheduler: task %q needs a positive Interval or an After", t.Name)
	}
	if _, dup := s.tasks[t.Name]; dup {
		return fmt.Errorf("scheduler: duplicate task %q", t.Name)
	}
	e := &entry{task: t}
	s.tasks[t.Name] = e
	s.order = append(s.order, e)
	return nil
}

// Names returns the registered task names in registration order.
func (s *Scheduler) Names() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := make([]string, 0, len(s.order))
	for _, e := range s.order {
		names = append(names, e.task.Name)
	}
	return names
}

// Start runs every interval task once immediately and then on its ticker, and
// triggers After tasks when their predecessor completes. It blocks until ctx is
// done, then stops the tickers and waits up to the shutdown timeout (30s) for
// running tasks. Task contexts derive from ctx, so tasks see the cancellation.
// Start returns nil on a normal shutdown (including when the wait times out,
// which is logged), and an error only if the configuration is invalid.
func (s *Scheduler) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return errors.New("scheduler: already started")
	}
	after := make(map[string][]*entry)
	for _, e := range s.order {
		if e.task.After == "" {
			continue
		}
		if _, ok := s.tasks[e.task.After]; !ok {
			s.mu.Unlock()
			return fmt.Errorf("scheduler: task %q runs after unknown task %q", e.task.Name, e.task.After)
		}
		after[e.task.After] = append(after[e.task.After], e)
	}
	s.started = true
	s.mu.Unlock()

	var loops sync.WaitGroup
	for _, e := range s.order {
		if e.task.After != "" {
			continue
		}
		loops.Add(1)
		go func() {
			defer loops.Done()
			ticker := time.NewTicker(e.task.Interval)
			defer ticker.Stop()
			s.trigger(ctx, e, after)
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					s.trigger(ctx, e, after)
				}
			}
		}()
	}

	<-ctx.Done()
	loops.Wait()

	s.mu.Lock()
	s.stopping = true // no new runs may be registered with wg from here on
	s.mu.Unlock()

	waited := make(chan struct{})
	go func() { s.wg.Wait(); close(waited) }()
	timer := time.NewTimer(s.shutdownTimeout)
	defer timer.Stop()
	select {
	case <-waited:
	case <-timer.C:
		s.logger.Warn("scheduler shutdown timed out waiting for running tasks", "timeout", s.shutdownTimeout)
	}
	return nil
}

// trigger starts e in its own goroutine unless it is already running or the
// scheduler is stopping.
func (s *Scheduler) trigger(ctx context.Context, e *entry, after map[string][]*entry) {
	s.mu.Lock()
	if s.stopping || ctx.Err() != nil {
		s.mu.Unlock()
		return
	}
	if !e.running.CompareAndSwap(false, true) {
		s.mu.Unlock()
		s.logger.Info("task still running, tick skipped", "task", e.task.Name)
		return
	}
	s.wg.Add(1)
	s.mu.Unlock()

	go func() {
		defer s.wg.Done()
		func() {
			// Deferred so a Run that exits its goroutine (runtime.Goexit)
			// can't leave the task marked running forever.
			defer e.running.Store(false)
			s.runOnce(ctx, e)
		}()
		for _, next := range after[e.task.Name] {
			s.trigger(ctx, next, after)
		}
	}()
}

func (s *Scheduler) runOnce(ctx context.Context, e *entry) {
	defer func() {
		if r := recover(); r != nil {
			s.logger.Error("task panicked", "task", e.task.Name, "panic", fmt.Sprint(r), "stack", string(debug.Stack()))
		}
	}()
	if err := e.task.Run(ctx); err != nil {
		if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
			s.logger.Info("task stopped by shutdown", "task", e.task.Name)
			return
		}
		s.logger.Error("task failed", "task", e.task.Name, "error", err)
	}
}
