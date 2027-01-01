package retrieval

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/tokenfunplus/cove/services/local-service/internal/documents"
	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
	"github.com/tokenfunplus/cove/services/local-service/internal/searchworker"
)

func TestHybridStagesRespectCutoffScopeAndCancellation(t *testing.T) {
	ctx := t.Context()
	store, err := persistence.OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	engine := &rankFixture{}
	calls := 0
	ranker := func(_ context.Context, q string, texts []string) ([]searchworker.Match, error) {
		calls++
		if q != "orchard" || !slices.Equal(texts, []string{"orchard", "apple"}) {
			t.Fatal("unexpected query, scope or semantic order")
		}
		return []searchworker.Match{{Index: 1, Keyword: true}, {Index: 0}}, nil
	}
	service := NewWithRanker(store, engine, ranker)
	var ids []string
	for _, text := range []string{"apple", "orchard", "other"} {
		doc, err := documents.Parse(ctx, documents.Input{Name: "sample.txt", Data: []byte(text)})
		if err != nil {
			t.Fatal(err)
		}
		if err = service.Import(ctx, doc); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, doc.ID)
	}
	ids = ids[:2]
	plain, err := service.Search(ctx, ids, "orchard")
	if err != nil || calls != 0 || len(plain.Hits) != 2 || plain.Hits[0].DocumentID != ids[1] || plain.Hits[0].MatchedBy != nil {
		t.Fatal("default search changed", err)
	}
	if _, err := service.SearchRanked(ctx, ids, "orchard", SearchOptions{Mode: "invalid"}); err == nil || calls != 0 {
		t.Fatal("accepted an unknown mode")
	}
	opts := SearchOptions{Mode: Hybrid, Rerank: true}
	engine.fail = true
	got, err := service.SearchRanked(ctx, ids, "orchard", opts)
	if err != nil || calls != 1 || got.AppliedMode != Hybrid || !got.RerankUnavailable || len(got.Hits) != 2 || got.Hits[0].DocumentID != ids[0] ||
		got.Hits[0].Score != 0 || !slices.Equal(got.Hits[0].MatchedBy, []string{"semantic", "keyword"}) {
		t.Fatal("failed reranker did not preserve hybrid ranking", err)
	}
	engine.fail = false
	got, err = service.SearchRanked(ctx, ids, "orchard", opts)
	if err != nil || calls != 2 || !got.Reranked || len(got.Hits) != 2 || got.Hits[0].DocumentID != ids[1] || got.Hits[0].Score != 1 ||
		!slices.Equal(got.Hits[1].MatchedBy, []string{"semantic", "keyword"}) {
		t.Fatal("model did not rerank the hybrid order or lost match provenance", err)
	}

	service.hybrid = func(_ context.Context, _ string, texts []string) ([]searchworker.Match, error) {
		if !slices.Equal(texts, []string{"orchard"}) {
			t.Fatal("worker saw ineligible text")
		}
		return nil, errors.New("worker failed")
	}
	opts.Minimum = 0.5
	got, err = service.SearchRanked(ctx, ids, "orchard", opts)
	if err != nil || !got.HybridUnavailable || got.AppliedMode != Semantic || len(got.Hits) != 1 || got.Hits[0].DocumentID != ids[1] || got.Reranked {
		t.Fatal("hybrid failure did not preserve cutoff and semantic results", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	defer cancel()
	service.hybrid = func(context.Context, string, []string) ([]searchworker.Match, error) {
		cancel()
		return nil, context.Canceled
	}
	opts.Minimum = 0
	if _, err = service.SearchRanked(canceled, ids, "orchard", opts); !errors.Is(err, context.Canceled) || engine.calls != 2 {
		t.Fatal("cancellation triggered fallback or model reranking", err)
	}
}
