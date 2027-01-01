package chat

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/tokenfunplus/cove/services/local-service/internal/documents"
	"github.com/tokenfunplus/cove/services/local-service/internal/localmodels"
	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
	"github.com/tokenfunplus/cove/services/local-service/internal/retrieval"
)

func TestDesktopSearchReadsOnlyCallerBytes(t *testing.T) {
	ctx := t.Context()
	store, err := persistence.OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	service := NewService(store, nil, nil)
	service.retrieval = retrieval.New(store, localFixtureEngine{})
	saved := documents.Input{Name: "library.txt", Data: []byte("Existing private library text")}
	if err := service.ImportLocalDocument(ctx, saved); err != nil {
		t.Fatal(err)
	}
	before, err := store.ListLocalDocuments(ctx)
	if err != nil || len(before) != 1 {
		t.Fatal("could not create test document", err)
	}
	// Even a byte-for-byte duplicate must leave the library's name, index and timestamp untouched.
	for _, input := range []documents.Input{{Name: "other.md", Data: saved.Data}, {Name: "temporary.txt", Data: []byte("Only this file")}} {
		result, err := service.SearchDesktopDocument(ctx, localmodels.EmbeddingID, input, "query")
		if err != nil || len(result.Hits) != 1 || result.Hits[0].Text != string(input.Data) || result.Hits[0].Source.Name != input.Name {
			t.Fatal("search escaped caller input", err)
		}
	}
	after, err := store.ListLocalDocuments(ctx)
	if err != nil || len(after) != 1 || before[0] != after[0] {
		t.Fatal("temporary search modified the library", err)
	}
	if len(service.webSources) != 0 {
		t.Fatal("temporary search created draft tokens")
	}
	chats, err := service.ListConversations(ctx, false)
	if err != nil || len(chats) != 0 {
		t.Fatal("temporary search created chat history", err)
	}
}

func TestDesktopSearchRejectsInvalidRequestsAndHonorsCancellation(t *testing.T) {
	service := NewService(nil, nil, nil)
	service.retrieval = retrieval.New(nil, localFixtureEngine{})
	input := documents.Input{Name: "notes.txt", Data: []byte("Hello")}
	for _, tc := range []struct{ model, query string }{
		{"", "query"}, {localmodels.ChatID, "query"}, {localmodels.EmbeddingID, " "}, {localmodels.EmbeddingID, strings.Repeat("x", 401)},
	} {
		if _, err := service.SearchDesktopDocument(t.Context(), tc.model, input, tc.query); err == nil {
			t.Fatal("accepted invalid desktop search")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := service.SearchDesktopDocument(ctx, localmodels.EmbeddingID, input, "query"); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation", err)
	}
	service.SetDocumentParser(func(ctx context.Context, in documents.Input) (documents.Prepared, error) {
		return documents.Prepared{}, documents.ErrInvalidDocument
	})
	if _, err := service.SearchDesktopDocument(t.Context(), localmodels.EmbeddingID, input, "query"); !errors.Is(err, documents.ErrInvalidDocument) {
		t.Fatal("did not use the service's document parser", err)
	}
}
