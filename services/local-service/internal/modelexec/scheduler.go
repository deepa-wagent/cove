// Package modelexec coordinates access to shared model execution resources.
package modelexec

import (
	"context"
	"errors"
)

// Scheduler protects one local inference runtime, including its resident
// worker. Cloud and browser providers never acquire this resource.
type Scheduler struct {
	local    chan struct{}
	lifetime context.Context
}

var ErrStopped = errors.New("Local inference has stopped.")

func NewScheduler(lifetime context.Context) *Scheduler {
	return &Scheduler{local: make(chan struct{}, 1), lifetime: lifetime}
}

// AcquireLocal waits only for the local runtime. A stream holds its lease
// until Close, including cancellation and worker cleanup.
func (s *Scheduler) AcquireLocal(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case s.local <- struct{}{}:
		return s.validate(ctx)
	case <-ctx.Done():
		return ctx.Err()
	case <-s.lifetime.Done():
		return ErrStopped
	}
}

// TryLocal lets speculative work and idle maintenance skip a busy runtime.
func (s *Scheduler) TryLocal(ctx context.Context) bool {
	select {
	case s.local <- struct{}{}:
		return s.validate(ctx) == nil
	default:
		return false
	}
}

// Cancellation can race a newly available lease.
func (s *Scheduler) validate(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		s.ReleaseLocal()
		return err
	}
	if s.lifetime.Err() != nil {
		s.ReleaseLocal()
		return ErrStopped
	}
	return nil
}

func (s *Scheduler) ReleaseLocal()   { <-s.local }
func (s *Scheduler) LocalBusy() bool { return len(s.local) != 0 }

// DrainLocal waits for the current owner after lifetime cancellation.
// Only shutdown may access the runtime after normal admission has stopped.
func (s *Scheduler) DrainLocal(ctx context.Context, cleanup func()) {
	select {
	case s.local <- struct{}{}:
		defer s.ReleaseLocal()
		cleanup()
	case <-ctx.Done():
	}
}
