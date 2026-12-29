package chat

import (
	"context"
	"testing"

	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
)

type historyProbe struct {
	service *Service
	t       *testing.T
}

func (h historyProbe) ListRuntimeTasks(_ context.Context, instance string) ([]persistence.AppTask, error) {
	if h.service.appTask.TryLock() {
		h.service.appTask.Unlock()
		h.t.Fatal("history read can observe a staged journal before commit")
	}
	return []persistence.AppTask{{ID: "a", State: "running"}, {ID: "b", State: "completed"}}, nil
}

func TestAppTaskHistorySerializesWithSettlement(t *testing.T) {
	s := &Service{}
	s.appTask.pending = &appTaskSettlement{instance: "browser:one", id: "a", result: "answer"}
	for _, instance := range []string{"browser:one", "browser:two"} {
		rows, err := s.ListProjectedAppTasks(t.Context(), historyProbe{s, t}, instance)
		if err != nil || len(rows) != 2 || rows[1].State != "completed" {
			t.Fatalf("history = %v, %v", rows, err)
		}
		if instance == "browser:one" {
			if !rows[0].PendingSave || rows[0].State != "save_failed" || rows[0].Result != "answer" {
				t.Fatal("lost pending result")
			}
		} else if rows[0].PendingSave || rows[0].Result != "" || rows[0].State != "running" {
			t.Fatal("cross-instance projection")
		}
	}
}
