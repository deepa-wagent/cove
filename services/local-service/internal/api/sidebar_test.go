package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tokenfunplus/cove/services/local-service/internal/chat"
	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
)

func TestSidebarPageUsesChatHistory(t *testing.T) {
	store, err := persistence.OpenSQLite(filepath.Join(t.TempDir(), "sidebar.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := t.Context()
	history := chat.NewService(store, nil, nil)
	// Only Chat has access to the history store.
	server := NewServer(Config{Chat: history})
	for _, title := range []string{"First", "Pinned", "Archived"} {
		row, err := history.CreateConversation(ctx, title)
		if err != nil {
			t.Fatal(err)
		}
		switch title {
		case "Pinned":
			err = history.SetConversationPinned(ctx, row.ID, true)
		case "Archived":
			err = history.SetConversationArchived(ctx, row.ID, true)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	for query, title := range map[string]string{
		"sidebar_limit=1&offset=0":                 "Pinned",
		"sidebar_limit=1&offset=1":                 "First",
		"sidebar_limit=101&offset=0&archived=true": "Archived",
	} {
		w := httptest.NewRecorder()
		server.listConversations(w, httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/conversations?"+query, nil))
		var page []persistence.Conversation
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &page) != nil || len(page) != 1 || page[0].Title != title {
			t.Fatalf("%s returned status %d and %d entries, want only %q", query, w.Code, len(page), title)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	w := httptest.NewRecorder()
	server.listConversations(w, httptest.NewRequestWithContext(cancelled, http.MethodGet, "/api/conversations?sidebar_limit=1&offset=0", nil))
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("cancelled read returned %d", w.Code)
	}
}

func TestSidebarPageValidationBeforeHistoryAccess(t *testing.T) {
	server := NewServer(Config{Chat: chat.NewService(nil, nil, nil)})
	for query, status := range map[string]int{
		"sidebar_limit=1&offset=0":             http.StatusServiceUnavailable,
		"sidebar_limit=1":                      http.StatusBadRequest,
		"sidebar_limit=0&offset=0":             http.StatusBadRequest,
		"sidebar_limit=102&offset=0":           http.StatusBadRequest,
		"sidebar_limit=1&offset=-1":            http.StatusBadRequest,
		"sidebar_limit=1&offset=0&project_id=": http.StatusBadRequest,
	} {
		w := httptest.NewRecorder()
		server.listConversations(w, httptest.NewRequest(http.MethodGet, "/api/conversations?"+query, nil))
		if w.Code != status {
			t.Errorf("%s returned %d, want %d", query, w.Code, status)
		}
	}
}

func TestArchivePreviewUsesChatHistory(t *testing.T) {
	store, err := persistence.OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	server := NewServer(Config{Chat: chat.NewService(store, nil, nil)})
	w := httptest.NewRecorder()
	server.retainArchives(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"days":90}`)))
	var plan persistence.ArchivePlan
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &plan) != nil || plan.Revision == "" {
		t.Fatalf("archive preview through Chat failed with status %d", w.Code)
	}
}
