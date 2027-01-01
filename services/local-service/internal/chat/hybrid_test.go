package chat

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/tokenfunplus/cove/services/local-service/internal/documents"
	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
	"github.com/tokenfunplus/cove/services/local-service/internal/retrieval"
	"github.com/tokenfunplus/cove/services/local-service/internal/searchworker"
)

func TestInvalidProjectSearchDoesNotBuildIndexes(t *testing.T) {
	ctx := t.Context()
	store, err := persistence.OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	service := NewService(store, nil, nil)
	service.localDocuments = store
	service.retrieval = retrieval.New(store, localFixtureEngine{})
	project, err := store.SaveProject(ctx, "", persistence.ProjectInput{Name: "Search"})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := documents.Parse(ctx, documents.Input{Name: "report.txt", Data: []byte("Find me")})
	if err != nil {
		t.Fatal(err)
	}
	project, err = store.AddProjectSource(ctx, project.ID, project.Revision, doc)
	if err != nil {
		t.Fatal(err)
	}
	project, err = service.SetProjectSourceUsage(ctx, project.ID, project.Sources[0].ID, project.Revision, "search")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		ids   []string
		query string
	}{
		{[]string{doc.ID}, "  "},
		{[]string{doc.ID}, strings.Repeat("x", 401)},
		{[]string{doc.ID, doc.ID}, "find"},
		{[]string{doc.ID, "missing"}, "find"},
	} {
		if _, err := service.SearchProjectDocumentsWithModel(ctx, project.ID, tc.ids, tc.query, "", retrieval.SearchOptions{Mode: retrieval.Approximate}); err == nil {
			t.Fatal("invalid search accepted")
		}
		if items, err := service.ListProjectDocuments(ctx, project.ID); err != nil || len(items) != 1 || items[0].Chunks != 0 {
			t.Fatal("invalid search persisted a project index", err)
		}
	}
}

// Run by make test-service with the actual bundled binary and deterministic
// embeddings. An identifier beyond both the display and reranker limits
// must survive search, source selection and Project scope checks.
func TestHybridSearchWorkerIntegration(t *testing.T) {
	path := os.Getenv("COVE_TEST_SEARCH_WORKER")
	if path == "" {
		t.Skip("set COVE_TEST_SEARCH_WORKER to the built cove-search executable")
	}
	ctx := t.Context()
	store, err := persistence.OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	service := NewService(store, nil, nil)
	service.localDocuments = store
	service.retrieval = retrieval.NewWithRanker(store, localFixtureEngine{}, searchworker.New(path))
	var lines []string
	for i := 0; i < 21; i++ {
		lines = append(lines, fmt.Sprintf("COVE-1280 %03d %s", i, strings.Repeat("x", 305)))
	}
	lines = append(lines, "COVE-128 \u5907\u4efd\u8bbe\u7f6e")
	source, err := documents.Parse(ctx, documents.Input{Name: "issues.txt", Data: []byte(strings.Join(lines, "\n"))})
	if err != nil {
		t.Fatal(err)
	}
	if err = service.retrieval.Import(ctx, source); err != nil {
		t.Fatal(err)
	}
	ids := []string{source.ID}
	const query = "COVE-128"
	opts := retrieval.SearchOptions{Mode: retrieval.Hybrid}
	check := func(result retrieval.Results, err error) retrieval.Selection {
		t.Helper()
		if err != nil || result.AppliedMode != retrieval.Hybrid || result.HybridUnavailable || len(result.Hits) != 5 {
			t.Fatal("hybrid search failed", err)
		}
		first := result.Hits[0]
		if first.Ordinal != 21 || first.Score != 1 || !slices.Equal(first.MatchedBy, []string{"semantic", "keyword", "exact"}) ||
			!slices.Equal(first.Source.Sections, source.Sections[21:]) {
			t.Fatal("exact identifier did not recover the original section")
		}
		return first.Selection
	}
	plain, err := service.SearchLocalDocuments(ctx, ids, query)
	if err != nil || len(plain.Hits) != 5 || plain.Hits[0].Ordinal != 0 {
		t.Fatal("unexpected semantic baseline", err)
	}
	selected := check(service.SearchLocalDocumentsWithModel(ctx, ids, query, "", opts))
	local, err := service.PrepareLocalSources(ctx, "owner", []retrieval.Selection{selected})
	if err != nil || len(local) != 1 || !slices.Equal(local[0].Snapshot.Sections, source.Sections[21:]) {
		t.Fatal("library citation changed", err)
	}
	project, err := store.SaveProject(ctx, "", persistence.ProjectInput{Name: "Search"})
	if err != nil {
		t.Fatal(err)
	}
	project, err = store.AddProjectSource(ctx, project.ID, project.Revision, source)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.SearchProjectDocumentsWithModel(ctx, project.ID, ids, query, "", opts); err == nil {
		t.Fatal("project search accepted an always-included source from the library")
	}
	project, err = service.SetProjectSourceUsage(ctx, project.ID, project.Sources[0].ID, project.Revision, "search")
	if err != nil {
		t.Fatal(err)
	}
	selected = check(service.SearchProjectDocumentsWithModel(ctx, project.ID, ids, query, "", opts))
	prepared, err := service.PrepareProjectSources(ctx, project.ID, "owner", []retrieval.Selection{selected})
	if err != nil || len(prepared) != 1 || prepared[0].Snapshot.Retrieval.ProjectID != project.ID || !slices.Equal(prepared[0].Snapshot.Sections, source.Sections[21:]) {
		t.Fatal("project citation changed", err)
	}
	if err := service.DeleteLocalDocument(ctx, source.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = service.SearchLocalDocumentsWithModel(ctx, ids, query, "", opts); err == nil {
		t.Fatal("found deleted library item")
	}
	check(service.SearchProjectDocumentsWithModel(ctx, project.ID, ids, query, "", opts))
}
