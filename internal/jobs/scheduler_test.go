package jobs

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"
)

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestSchedulerRunsAndStops(t *testing.T) {
	s := New(quietLogger())
	var runs atomic.Int32
	done := make(chan struct{})
	if err := s.Add(Job{Name: "tick", Interval: 5 * time.Millisecond, RunOnStart: true, Run: func(context.Context) error {
		if runs.Add(1) == 3 {
			close(done)
		}
		return nil
	}}); err != nil {
		t.Fatal(err)
	}
	s.Start(context.Background())
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("job did not run 3 times")
	}
	s.Stop()
	after := runs.Load()
	time.Sleep(20 * time.Millisecond)
	if runs.Load() != after {
		t.Error("job kept running after Stop")
	}
}

func TestSchedulerSurvivesErrorsAndPanics(t *testing.T) {
	s := New(quietLogger())
	var runs atomic.Int32
	done := make(chan struct{})
	_ = s.Add(Job{Name: "flaky", Interval: 2 * time.Millisecond, RunOnStart: true, Run: func(context.Context) error {
		switch runs.Add(1) {
		case 1:
			return errors.New("boom")
		case 2:
			panic("kaboom")
		case 3:
			close(done)
		}
		return nil
	}})
	s.Start(context.Background())
	defer s.Stop()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("scheduler did not recover from error and panic")
	}
}

func TestSchedulerNoOverlap(t *testing.T) {
	s := New(quietLogger())
	var active, maxActive atomic.Int32
	_ = s.Add(Job{Name: "slow", Interval: time.Millisecond, RunOnStart: true, Run: func(ctx context.Context) error {
		n := active.Add(1)
		if n > maxActive.Load() {
			maxActive.Store(n)
		}
		time.Sleep(10 * time.Millisecond)
		active.Add(-1)
		return nil
	}})
	s.Start(context.Background())
	time.Sleep(50 * time.Millisecond)
	s.Stop()
	if maxActive.Load() != 1 {
		t.Errorf("max concurrent runs = %d, want 1", maxActive.Load())
	}
}

func TestAddValidation(t *testing.T) {
	s := New(quietLogger())
	if err := s.Add(Job{Name: "", Interval: time.Second, Run: func(context.Context) error { return nil }}); err == nil {
		t.Error("want error for empty name")
	}
	if err := s.Add(Job{Name: "x", Interval: 0, Run: func(context.Context) error { return nil }}); err == nil {
		t.Error("want error for zero interval")
	}
	s.Start(context.Background())
	defer s.Stop()
	if err := s.Add(Job{Name: "late", Interval: time.Second, Run: func(context.Context) error { return nil }}); err == nil {
		t.Error("want error when adding after Start")
	}
}
