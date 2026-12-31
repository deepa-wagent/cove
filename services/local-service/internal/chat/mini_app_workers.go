package chat

import (
	"context"
	"sync"
)

// An instance owns one running operation or one unsaved result. The registry
// lock protects membership and active task metadata, never provider or store I/O.
type appTaskRegistry struct {
	mu      sync.Mutex
	workers map[string]*appTaskWorker

	// Library counts need a consistent view of the journal and pending results.
	// Settlements use the read side so different instances can save concurrently.
	settlements sync.RWMutex
}

type appTaskWorker struct {
	registry *appTaskRegistry
	instance string
	refs     int // callers holding or waiting for mu, guarded by registry.mu

	mu      sync.Mutex
	browser *browserAppTask
	pending *appTaskSettlement

	// Mutated under both mu and registry.mu. Either lock suffices for reads.
	id, localModel string
	cancel         context.CancelFunc
	done           chan struct{}
}

func (r *appTaskRegistry) lock(instance string) *appTaskWorker {
	return r.lockWithChanges(instance, nil)
}

// Pin the worker before waiting for it. The caller releases changes after
// unlocking the worker, in the same order as grant and deletion handlers.
func (r *appTaskRegistry) lockWithChanges(instance string, changes sync.Locker) *appTaskWorker {
	r.mu.Lock()
	w := r.workers[instance]
	if w == nil {
		if r.workers == nil {
			r.workers = make(map[string]*appTaskWorker)
		}
		w = &appTaskWorker{registry: r, instance: instance}
		r.workers[instance] = w
	}
	w.refs++
	r.mu.Unlock()
	if changes == nil {
		w.mu.Lock()
		return w
	}
	for {
		changes.Lock()
		if w.mu.TryLock() {
			return w
		}
		// Never hold the shared grant lock while an instance retries a save.
		// Wait without it and retry in grant-before-worker order.
		changes.Unlock()
		w.mu.Lock()
		w.mu.Unlock()
	}
}

func (w *appTaskWorker) unlock() {
	r := w.registry
	r.mu.Lock()
	w.refs--
	if w.refs == 0 && w.cancel == nil && w.pending == nil {
		delete(r.workers, w.instance)
	}
	r.mu.Unlock()
	w.mu.Unlock()
}

func (w *appTaskWorker) start(id, localModel string, cancel context.CancelFunc) {
	w.registry.mu.Lock()
	defer w.registry.mu.Unlock()
	w.id, w.localModel, w.cancel, w.done = id, localModel, cancel, make(chan struct{})
}

func (w *appTaskWorker) release() {
	w.cancel()
	w.browser = nil
	w.registry.mu.Lock()
	defer w.registry.mu.Unlock()
	close(w.done)
	w.id, w.localModel, w.cancel, w.done = "", "", nil, nil
}

func (s *Service) appTaskBusy() bool {
	r := &s.appTask
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, w := range r.workers {
		if w.cancel != nil {
			return true
		}
	}
	return false
}

func (s *Service) appUsesLocalModel(id string) bool {
	r := &s.appTask
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, w := range r.workers {
		if w.localModel != "" && (id == "" || w.localModel == id) {
			return true
		}
	}
	return false
}

// StopAppTask targets a single app or task. Preserve the legacy shutdown call
// for clients that pass two empty filters.
func (s *Service) StopAppTask(instance, id string) {
	if instance == "" && id == "" {
		s.ShutdownTransient()
		return
	}
	s.startMu.Lock()
	wait := s.cancelAppTasksLocked(instance, id)
	s.startMu.Unlock()
	wait()
}

// Called with startMu held. Wait for settlement only after releasing startMu.
func (s *Service) cancelAppTasksLocked(instance, id string) func() {
	r := &s.appTask
	r.mu.Lock()
	var owners []string
	var running []<-chan struct{}
	for owner, w := range r.workers {
		if instance != "" && instance != owner {
			continue
		}
		owners = append(owners, owner)
		if w.cancel != nil && (id == "" || id == w.id) {
			w.cancel()
			running = append(running, w.done)
		}
	}
	r.mu.Unlock()
	return func() {
		for _, done := range running {
			<-done
		}
		for _, owner := range owners {
			s.flushPendingAppTaskOnStop(owner, id)
		}
	}
}
