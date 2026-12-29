package chat

import (
	"context"
	"errors"
	"time"

	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
)

var ErrHistoryUnavailable = errors.New("local history is unavailable")

// History is Chat's application boundary for conversation reads and changes.
type History interface {
	CreateConversation(ctx context.Context, title string) (persistence.Conversation, error)
	CreateBrowserConversation(ctx context.Context) (persistence.Conversation, error)
	ListConversations(ctx context.Context, archived bool) ([]persistence.Conversation, error)
	ListSidebarPage(ctx context.Context, archived bool, limit, offset int) ([]persistence.Conversation, error)
	SearchConversations(ctx context.Context, query string, archived bool) ([]persistence.ConversationSearchResult, error)
	ReadConversationSummary(ctx context.Context, conversationID string) (persistence.Conversation, error)
	ReadConversation(ctx context.Context, conversationID string) (persistence.ConversationView, error)
	ReadConversationPage(ctx context.Context, conversationID string, page persistence.ConversationPage) (persistence.ConversationView, error)
	RenameConversation(ctx context.Context, conversationID, title string) error
	SetConversationPinned(ctx context.Context, conversationID string, pinned bool) error
	SetConversationArchived(ctx context.Context, conversationID string, archived bool) error
	DeleteConversation(ctx context.Context, conversationID string) error
	ClearChatData(ctx context.Context) error
	RetainArchives(ctx context.Context, days int, keep, revision string) (persistence.ArchivePlan, error)
}

func (service *Service) CreateConversation(ctx context.Context, title string) (persistence.Conversation, error) {
	return service.store.CreateConversation(ctx, title)
}

func (service *Service) CreateBrowserConversation(ctx context.Context) (persistence.Conversation, error) {
	return service.store.CreateBrowserConversation(ctx, "Ask Cove in Chrome")
}

func (service *Service) ListConversations(ctx context.Context, archived bool) ([]persistence.Conversation, error) {
	if archived {
		return service.store.ListArchivedConversations(ctx)
	}
	return service.store.ListConversations(ctx)
}

func (service *Service) ListSidebarPage(ctx context.Context, archived bool, limit, offset int) ([]persistence.Conversation, error) {
	if service.store == nil {
		return nil, ErrHistoryUnavailable
	}
	return service.store.ListSidebarPage(ctx, archived, limit, offset)
}

func (service *Service) ReadConversationSummary(ctx context.Context, conversationID string) (persistence.Conversation, error) {
	return service.store.LoadConversationSummary(ctx, conversationID)
}

func (service *Service) ReadConversation(ctx context.Context, conversationID string) (persistence.ConversationView, error) {
	return service.store.LoadConversation(ctx, conversationID)
}

func (service *Service) ReadConversationPage(ctx context.Context, conversationID string, page persistence.ConversationPage) (persistence.ConversationView, error) {
	return service.store.LoadConversationPage(ctx, conversationID, page)
}

func (service *Service) SearchConversations(ctx context.Context, query string, archived bool) ([]persistence.ConversationSearchResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return service.store.SearchConversations(ctx, query, archived)
}

func (service *Service) SearchFilteredConversations(ctx context.Context, query string, archived bool, filter persistence.ConversationSearchFilter) ([]persistence.ConversationSearchResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	store, ok := service.store.(persistence.FilteredConversationSearcher)
	if !ok {
		return nil, errors.New("filtered local history is unavailable")
	}
	return store.SearchFilteredConversations(ctx, query, archived, filter)
}

func (service *Service) RenameConversation(ctx context.Context, conversationID, title string) error {
	return service.store.RenameConversation(ctx, conversationID, title)
}

func (service *Service) SetConversationPinned(ctx context.Context, conversationID string, pinned bool) error {
	return service.store.SetConversationPinned(ctx, conversationID, pinned)
}

func (service *Service) SetConversationArchived(ctx context.Context, conversationID string, archived bool) error {
	return service.store.SetConversationArchived(ctx, conversationID, archived)
}

func (service *Service) RetainArchives(ctx context.Context, days int, keep, revision string) (persistence.ArchivePlan, error) {
	if service.store == nil {
		return persistence.ArchivePlan{}, ErrHistoryUnavailable
	}
	service.startMu.Lock()
	defer service.startMu.Unlock()
	phone := ""
	if service.phone != nil {
		phone = service.phone.id
	}
	preview, err := service.store.RetainArchives(ctx, days, keep, phone, "")
	if err != nil || revision == "" {
		return preview, err
	}
	if preview.Revision != revision || service.HasActiveGenerationBatch() {
		return persistence.ArchivePlan{}, persistence.ErrStaleArchivePlan
	}
	for _, id := range preview.IDs {
		if err := service.stopConversationWork(ctx, id); err != nil {
			return persistence.ArchivePlan{}, err
		}
	}
	return service.store.RetainArchives(ctx, days, keep, phone, revision)
}
