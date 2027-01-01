package retrieval

import (
	"strings"
	"testing"

	"github.com/tokenfunplus/cove/services/local-service/internal/documents"
	"github.com/tokenfunplus/cove/services/local-service/internal/localmodels"
)

func TestDesktopSearchUsesExplicitEmbeddingModelAndRanksTemporaryChunks(t *testing.T) {
	ctx := t.Context()
	// 320 characters fill a complete first chunk before the relevant line.
	content := strings.Repeat("x", 320) + "\norchard fruit"
	source, err := documents.Parse(ctx, documents.Input{Name: "test.md", Data: []byte(content)})
	if err != nil {
		t.Fatal(err)
	}
	service := New(nil, multilingualFixtureEngine{})
	for _, id := range []string{localmodels.EmbeddingID, localmodels.MultilingualEmbeddingID} {
		engine, err := service.WithModel(id)
		if err != nil {
			t.Fatal(err)
		}
		results, err := engine.SearchTemporary(ctx, source, "orchard")
		if err != nil || results.ModelSHA256 != engine.ModelHash() || len(results.Hits) != 2 || results.Hits[0].Text != "orchard fruit" || results.Hits[0].Score <= results.Hits[1].Score {
			t.Fatal("temporary index did not preserve ranking or selected model", err)
		}
	}
}

func TestDesktopSearchDoesNotReuseLibraryOrPreviousRequestEmbeddings(t *testing.T) {
	ctx := t.Context()
	source, err := documents.Parse(ctx, documents.Input{Name: "same.txt", Data: []byte("orchard fruit")})
	if err != nil {
		t.Fatal(err)
	}
	engine := &countingEmbedder{}
	service := New(&temporaryIndex{}, engine)
	if err = service.Import(ctx, source); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		engine.embedded = 0
		if _, err = service.SearchTemporary(ctx, source, "orchard"); err != nil {
			t.Fatal(err)
		}
		if engine.embedded != 2 {
			t.Fatal("each temporary search must embed both the supplied document and the query")
		}
	}
}

func TestDesktopSearchKeepsMultiplePassagesFromOneSection(t *testing.T) {
	ctx := t.Context()
	for _, sectionID := range []string{"L1", "P7"} {
		t.Run(sectionID, func(t *testing.T) {
			text := strings.Repeat("x", 5*320) + "orchard fruit"
			source := documents.Prepared{Snapshot: documents.Snapshot{
				ID: "doc", Sections: []documents.Section{{ID: sectionID, Text: text}},
			}}
			service := New(&temporaryIndex{}, fixtureEngine{})
			results, err := service.SearchTemporary(ctx, source, "orchard")
			if err != nil || len(results.Hits) != 5 || results.Hits[0].Text != "orchard fruit" {
				t.Fatal("expected the five best chunks, even on one page or line", err)
			}
			for index, hit := range results.Hits {
				if len(hit.Source.Sections) != 1 || hit.Source.Sections[0].ID != sectionID || index > 0 && hit.Ordinal != index-1 {
					t.Fatal("temporary search lost section identity or stable ranking")
				}
			}

			// Normal library search returns full sections and must still deduplicate.
			if err := service.Import(ctx, source); err != nil {
				t.Fatal(err)
			}
			library, err := service.Search(ctx, []string{source.ID}, "orchard")
			if err != nil || len(library.Hits) != 1 || library.Hits[0].Text != "orchard fruit" {
				t.Fatal("library deduplication changed", err)
			}
		})
	}
}
