package modelexec

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
)

func TestOnlyOneLocalOwnerAndCancellationDoesNotConsumeALease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		s := NewScheduler(ctx)
		if err := s.AcquireLocal(ctx); err != nil || !s.LocalBusy() || s.TryLocal(ctx) {
			t.Fatal("expected exclusive runtime ownership", err)
		}
		waiter, cancel := context.WithCancel(ctx)
		defer cancel()
		first, second := make(chan error, 1), make(chan error, 1)
		go func() { first <- s.AcquireLocal(waiter) }()
		go func() { second <- s.AcquireLocal(ctx) }()
		synctest.Wait()
		if len(first) != 0 || len(second) != 0 {
			t.Fatal("another local task entered while the runtime was busy")
		}
		cancel()
		if err := <-first; !errors.Is(err, context.Canceled) {
			t.Fatal("queued cancellation", err)
		}
		s.ReleaseLocal()
		if err := <-second; err != nil {
			t.Fatal("next task failed", err)
		}
		s.ReleaseLocal()
		if s.TryLocal(waiter) || s.LocalBusy() {
			t.Fatal("cancelled preparation retained a lease")
		}
	})
}

func TestShutdownWakesWaitersAndDrainsTheOwner(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		lifetime, stop := context.WithCancel(ctx)
		defer stop()
		s := NewScheduler(lifetime)
		if !s.TryLocal(ctx) {
			t.Fatal("could not acquire the idle runtime")
		}
		result := make(chan error, 1)
		go func() { result <- s.AcquireLocal(ctx) }()
		synctest.Wait()
		stop()
		if err := <-result; !errors.Is(err, ErrStopped) {
			t.Fatal("waiting task did not stop", err)
		}
		drained := false
		go s.DrainLocal(ctx, func() { drained = true })
		synctest.Wait()
		if drained {
			t.Fatal("cleaned up a runtime still in use")
		}
		s.ReleaseLocal()
		synctest.Wait()
		if !drained || s.TryLocal(ctx) || !errors.Is(s.AcquireLocal(ctx), ErrStopped) || s.LocalBusy() {
			t.Fatal("shutdown did not leave the runtime closed and idle")
		}
	})
}
