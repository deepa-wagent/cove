package chat

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
)

// An unsaved result fences new work only on its own instance.
var ErrAppTaskSavePending = errors.New("retry saving the pending Mini App result before starting another task in this app")

type appTaskSettlement struct {
	instance, id, state, result, detail string
	verification                        *persistence.GenerationVerification
	receipt                             string
	fingerprint                         string
}

type durableRuntimeTaskStore interface {
	StageRuntimeSettlement(context.Context, persistence.RuntimeSettlement) error
	RetryRuntimeSettlement(context.Context, string, string) error
	DiscardRuntimeSettlement(context.Context, string, string) error
}

func runtimeTaskOwner(instance string) bool {
	return instance == "preview" || strings.HasPrefix(instance, "browser:")
}
func stageRuntimeSettlement(ctx context.Context, store AppTaskStore, saved appTaskSettlement) error {
	if !runtimeTaskOwner(saved.instance) {
		return nil
	}
	if durable, ok := store.(durableRuntimeTaskStore); ok {
		return durable.StageRuntimeSettlement(ctx, persistence.RuntimeSettlement{Instance: saved.instance, ID: saved.id, Fingerprint: saved.fingerprint, State: saved.state, Result: saved.result, Detail: saved.detail, Verification: saved.verification, Receipt: saved.receipt})
	}
	return nil
}

const appTaskSaveTimeout = 3 * time.Second

func finishAppTaskWithRetry(ctx context.Context, store AppTaskStore, saved appTaskSettlement) error {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if err = ctx.Err(); err != nil {
			return err
		}
		if saved.verification != nil {
			browser, ok := store.(browserAppStore)
			if !ok {
				return ErrAppBrowserModel
			}
			if accepted, checkErr := browser.AppBrowserSettlement(ctx, saved.instance, saved.id, saved.receipt); checkErr == nil && accepted {
				return nil
			}
			err = browser.FinishBrowserAppTask(ctx, saved.instance, saved.id, saved.state, saved.result, saved.detail, *saved.verification, saved.receipt)
			if err != nil {
				if accepted, checkErr := browser.AppBrowserSettlement(ctx, saved.instance, saved.id, saved.receipt); checkErr == nil && accepted {
					return nil
				}
			}
		} else {
			err = store.FinishAppTask(ctx, saved.instance, saved.id, saved.state, saved.result, saved.detail)
		}
		if err == nil {
			return nil
		}
		if attempt == 2 {
			break
		}
		timer := time.NewTimer(time.Duration(attempt+1) * 50 * time.Millisecond)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		}
	}
	return err
}

// The worker lock is held until the terminal state is saved or its exact frozen
// result has a live pending owner. Never replay inference to recover a DB write.
func (w *appTaskWorker) settleAppTaskLocked(store AppTaskStore, saved appTaskSettlement) error {
	w.registry.settlements.RLock()
	defer w.registry.settlements.RUnlock()
	ctx, cancel := context.WithTimeout(context.Background(), appTaskSaveTimeout)
	defer cancel()
	// A private write-ahead record survives SQLite lock failures and restart.
	// If both staging and the final write fail, the projection stays explicitly
	// memory-only and never acknowledges durability.
	_ = stageRuntimeSettlement(ctx, store, saved)
	if err := finishAppTaskWithRetry(ctx, store, saved); err != nil {
		w.pending = &saved
		return err
	}
	return nil
}

// Caller holds settlements exclusively so journal staging and the pending
// projection cannot change while counting the library's waiting results.
func (r *appTaskRegistry) pendingIDs() map[string]string {
	r.mu.Lock()
	defer r.mu.Unlock()
	pending := make(map[string]string)
	for instance, w := range r.workers {
		if w.pending != nil {
			pending[instance] = w.pending.id
		}
	}
	return pending
}

func (s *Service) BrowserTaskCounts(ctx context.Context) (map[string]persistence.BrowserTaskCounts, error) {
	store, ok := s.store.(interface {
		BrowserTaskCounts(context.Context, map[string]string) (map[string]persistence.BrowserTaskCounts, error)
	})
	if !ok {
		return nil, errors.New("model tasks unavailable")
	}
	s.appTask.settlements.Lock()
	defer s.appTask.settlements.Unlock()
	return store.BrowserTaskCounts(ctx, s.appTask.pendingIDs())
}

// ListRuntimeTasks takes one instance snapshot after any in-flight settlement.
// The temporary journal should not appear as a failed save during a commit.
func (s *Service) ListRuntimeTasks(ctx context.Context, instance string) ([]persistence.AppTask, error) {
	store, ok := s.store.(interface {
		ListRuntimeTasks(context.Context, string) ([]persistence.AppTask, error)
	})
	if !ok {
		return nil, errors.New("runtime task history unavailable")
	}
	w := s.appTask.lock(instance)
	defer w.unlock()
	rows, err := store.ListRuntimeTasks(ctx, instance)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		rows[i] = w.projectAppTaskLocked(rows[i])
	}
	return rows, nil
}

// ProjectAppTask is called only after the API checks the stored task's ordinary
// visibility. Pending output is labelled durable only when the runtime store
// confirms its private journal; memory-only fallback remains explicitly labelled.
func (s *Service) ProjectAppTask(instance string, task persistence.AppTask) persistence.AppTask {
	w := s.appTask.lock(instance)
	defer w.unlock()
	return w.projectAppTaskLocked(task)
}

// ReadAppTask reads an authorized task after any in-flight settlement, so a
// temporary write-ahead record does not appear to be a failed save.
func (s *Service) ReadAppTask(ctx context.Context, instance, id string) (persistence.AppTask, bool, error) {
	store, ok := s.store.(AppTaskStore)
	if !ok {
		return persistence.AppTask{}, false, errors.New("model tasks unavailable")
	}
	w := s.appTask.lock(instance)
	defer w.unlock()
	return w.findProjectedAppTask(ctx, store, id)
}

// Replay and observation read the durable state and pending projection under
// the same lock used by the worker to stage and commit a settlement.
func (w *appTaskWorker) findProjectedAppTask(ctx context.Context, store AppTaskStore, id string) (persistence.AppTask, bool, error) {
	task, found, err := store.FindAppTask(ctx, w.instance, id)
	return w.projectAppTaskLocked(task), found, err
}

func (w *appTaskWorker) projectAppTaskLocked(task persistence.AppTask) persistence.AppTask {
	pending := w.pending
	if pending == nil || pending.id != task.ID {
		return task
	}
	durable := task.PendingSave
	task.State = "save_failed"
	task.Result = pending.result
	task.Verification = pending.verification
	task.PendingSave = true
	task.Error = "Cove could not save this task. Its final state and any result are only in memory. Retry saving before restarting Cove; the model will not run again."
	if durable {
		task.Error = "Cove retained this result locally, but its final database write is pending. Retry saving; the model will not run again."
	}
	return task
}

// RetryAppTaskSave is an owner-requested retry of a previous settlement. It
// neither reads new app data nor invokes a provider and is idempotent once saved.
func (s *Service) RetryAppTaskSave(ctx context.Context, instance, id string) error {
	store, ok := s.store.(AppTaskStore)
	if !ok {
		return ErrAppTaskConflict
	}
	w := s.appTask.lock(instance)
	defer w.unlock()
	s.appTask.settlements.RLock()
	defer s.appTask.settlements.RUnlock()
	pending := w.pending
	if pending == nil || pending.id != id {
		if durable, ok := store.(durableRuntimeTaskStore); ok && runtimeTaskOwner(instance) {
			return durable.RetryRuntimeSettlement(ctx, instance, id)
		}
		task, found, err := store.FindAppTask(ctx, instance, id)
		if err != nil {
			return err
		}
		if !found || task.State == "running" {
			return ErrAppTaskConflict
		}
		return nil
	}
	if _, found, err := store.FindAppTask(ctx, instance, id); err != nil {
		return err
	} else if !found {
		w.pending = nil
		return ErrAppTaskConflict
	}
	bounded, cancel := context.WithTimeout(ctx, appTaskSaveTimeout)
	defer cancel()
	if err := finishAppTaskWithRetry(bounded, store, *pending); err != nil {
		return ErrAppTaskSavePending
	}
	w.pending = nil
	return nil
}

// DiscardAppTaskResult drops only an explicitly selected unsaved output. The
// cancellation must be durable before admission is released; a saved result is
// never replaced, even if an earlier save lost its acknowledgment.
func (s *Service) DiscardAppTaskResult(ctx context.Context, instance, id string) error {
	store, ok := s.store.(AppTaskStore)
	if !ok {
		return ErrAppTaskConflict
	}
	w := s.appTask.lock(instance)
	defer w.unlock()
	s.appTask.settlements.RLock()
	defer s.appTask.settlements.RUnlock()
	pending := w.pending
	task, found, err := store.FindAppTask(ctx, instance, id)
	if err != nil {
		return err
	}
	if !found {
		return ErrAppTaskConflict
	}
	if pending == nil || pending.id != id {
		if durable, ok := store.(durableRuntimeTaskStore); ok && runtimeTaskOwner(instance) && task.PendingSave {
			return durable.DiscardRuntimeSettlement(ctx, instance, id)
		}
		if task.State == "cancelled" {
			return nil
		}
		return ErrAppTaskConflict
	}
	if task.State != "running" && !task.PendingSave {
		// A terminal write may have committed before the connection failed.
		w.pending = nil
		return nil
	}
	bounded, cancel := context.WithTimeout(ctx, appTaskSaveTimeout)
	defer cancel()
	discarded := appTaskSettlement{instance: instance, id: id, fingerprint: task.Fingerprint, state: "cancelled", detail: "The owner discarded this unsaved result."}
	if runtimeTaskOwner(instance) {
		// Once explicitly discarded, retries must settle cancellation just as a
		// restart replays it. Never resurrect the previously completed output.
		w.pending = &discarded
	}
	if err := stageRuntimeSettlement(bounded, store, discarded); err != nil {
		return ErrAppTaskSavePending
	}
	if err := finishAppTaskWithRetry(bounded, store, discarded); err != nil {
		return ErrAppTaskSavePending
	}
	w.pending = nil
	return nil
}

// Grant changes retain an already completed unsaved result. Explicit deletion
// releases its memory, and stopping or shutdown makes one bounded save attempt.
func (s *Service) flushPendingAppTaskOnStop(instance, id string) {
	store, ok := s.store.(AppTaskStore)
	if !ok {
		return
	}
	w := s.appTask.lock(instance)
	defer w.unlock()
	pending := w.pending
	if pending == nil || id != "" && pending.id != id {
		return
	}
	s.appTask.settlements.RLock()
	defer s.appTask.settlements.RUnlock()
	ctx, cancel := context.WithTimeout(context.Background(), appTaskSaveTimeout)
	defer cancel()
	if _, found, err := store.FindAppTask(ctx, pending.instance, pending.id); err != nil {
		return
	} else if !found {
		w.pending = nil
		return
	}
	if finishAppTaskWithRetry(ctx, store, *pending) == nil {
		w.pending = nil
	}
}
