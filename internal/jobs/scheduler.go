// Package jobs runs recurring background work in-process.
//
// It replaces the Redis + worker setup other IPTV managers need: each job runs
// on its own goroutine at a fixed interval, never overlaps itself, and stops
// cleanly when the scheduler's context is cancelled.
package jobs

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

// Func is the work a job performs. It should return promptly when ctx is done.
type Func func(ctx context.Context) error

// Job describes a recurring task.
type Job struct {
	Name     string
	Interval time.Duration
	// RunOnStart runs the job immediately instead of waiting one interval.
	RunOnStart bool
	Run        Func
}

// Scheduler runs registered jobs until stopped.
type Scheduler struct {
	log     *slog.Logger
	mu      sync.Mutex
	jobs    []Job
	started bool
	wg      sync.WaitGroup
	cancel  context.CancelFunc
}

// New returns an empty scheduler.
func New(log *slog.Logger) *Scheduler {
	return &Scheduler{log: log}
}

// Add registers a job. It must be called before Start.
func (s *Scheduler) Add(j Job) error {
	if j.Name == "" || j.Interval <= 0 || j.Run == nil {
		return errors.New("jobs: job needs a name, a positive interval and a func")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return errors.New("jobs: cannot add after Start")
	}
	s.jobs = append(s.jobs, j)
	return nil
}

// Start launches every job. It returns immediately.
func (s *Scheduler) Start(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return
	}
	s.started = true
	ctx, s.cancel = context.WithCancel(ctx)
	for _, j := range s.jobs {
		s.wg.Add(1)
		go s.loop(ctx, j)
	}
}

// Stop cancels all jobs and waits for running ones to return.
func (s *Scheduler) Stop() {
	s.mu.Lock()
	cancel := s.cancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.wg.Wait()
}

func (s *Scheduler) loop(ctx context.Context, j Job) {
	defer s.wg.Done()
	if j.RunOnStart {
		s.runOnce(ctx, j)
	}
	t := time.NewTicker(j.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			// Ticker drops ticks while a run is in progress, so a slow job
			// never overlaps itself.
			s.runOnce(ctx, j)
		}
	}
}

func (s *Scheduler) runOnce(ctx context.Context, j Job) {
	start := time.Now()
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("job panicked", "job", j.Name, "panic", r)
		}
	}()
	if err := j.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		s.log.Warn("job failed", "job", j.Name, "err", err, "duration", time.Since(start))
		return
	}
	s.log.Debug("job done", "job", j.Name, "duration", time.Since(start))
}
