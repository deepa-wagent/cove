package retrieval

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/tokenfunplus/cove/services/local-service/internal/documents"
	"github.com/tokenfunplus/cove/services/local-service/internal/localmodels"
	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
	"github.com/tokenfunplus/cove/services/local-service/internal/searchworker"
)

type countingEmbedder struct {
	fixtureEngine
	embedded int
}

func (e *countingEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	e.embedded += len(texts)
	return e.fixtureEngine.Embed(ctx, texts)
}

func (e *countingEmbedder) EmbedModel(ctx context.Context, _ string, texts []string) ([][]float32, error) {
	return e.Embed(ctx, texts)
}

func TestIncrementalReindexUsesOnlySameModelAndDocument(t *testing.T) {
	ctx := t.Context()
	store, err := persistence.OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	line := strings.Repeat("x", 319)
	doc, err := documents.Parse(ctx, documents.Input{Name: "duplicate.txt", Data: []byte(line + "\n" + line + "\norchard")})
	if err != nil {
		t.Fatal(err)
	}
	embedder := &countingEmbedder{}
	s := New(store, embedder)
	check := func(service *Service, want int) {
		t.Helper()
		embedder.embedded = 0
		if err := service.Import(ctx, doc); err != nil || embedder.embedded != want {
			t.Fatalf("embedded %d passages, want %d: %v", embedder.embedded, want, err)
		}
	}
	check(s, 2)
	check(s, 0)
	// Model an updated extraction of the same original bytes.
	doc.Sections[len(doc.Sections)-1].Text = "revised"
	check(s, 1)
	if got, err := s.SearchAbove(ctx, []string{doc.ID}, "orchard", .5); err != nil || len(got.Hits) != 0 {
		t.Fatal("retained a stale passage", err)
	}
	qwen, err := s.WithModel(localmodels.MultilingualEmbeddingID)
	if err != nil {
		t.Fatal(err)
	}
	check(qwen, 2)
	doc.ID += "-other"
	check(qwen, 2)
}

func TestReindexRepairsInvalidCachedEmbeddings(t *testing.T) {
	ctx := t.Context()
	store, err := persistence.OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	doc, err := documents.Parse(ctx, documents.Input{Name: "broken.txt", Data: []byte(
		strings.Repeat("x", 320) + "\n" + strings.Repeat("y", 320) + "\norchard")})
	if err != nil {
		t.Fatal(err)
	}
	embedder := &countingEmbedder{}
	s := New(store, embedder)
	chunks := Chunks(doc.Snapshot)
	for i := range chunks {
		chunks[i].Vector = make([]float32, 512)
	}
	// A valid first row, an empty second row and an oversized last row.
	chunks[0].Vector[1] = 1
	chunks[2].Vector[0] = 2
	if err := store.SaveLocalDocument(ctx, doc, s.ModelHash(), IndexVersion, chunks); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Search(ctx, []string{doc.ID}, "orchard"); !errors.Is(err, persistence.ErrInvalidLocalIndex) {
		t.Fatal("invalid cached vectors must not produce misleading similarities")
	}
	embedder.embedded = 0
	if err := s.Reindex(ctx, doc.ID, nil); err != nil {
		t.Fatal(err)
	}
	if embedder.embedded != 2 {
		t.Fatalf("re-embedded %d passages, want only the two invalid rows", embedder.embedded)
	}
	result, err := s.SearchAbove(ctx, []string{doc.ID}, "orchard", .5)
	if err != nil || len(result.Hits) != 1 || result.Hits[0].Score != 1 {
		t.Fatal("reindex did not restore normalized similarity", err)
	}
}

// Points on a small arc have distinct neighbors. Use non-integral coordinates
// so a score computed directly from INT8 would not equal the exact score.
type arcEngine struct{ fixtureEngine }

func (arcEngine) Embed(_ context.Context, texts []string) ([][]float32, error) {
	rows := make([][]float32, len(texts))
	for i, text := range texts {
		n := 53
		if strings.HasPrefix(text, "row-") {
			if _, err := fmt.Sscanf(text, "row-%d", &n); err != nil {
				return nil, err
			}
		}
		rows[i] = make([]float32, 512)
		angle := float64(n) * 0.018
		rows[i][0], rows[i][1] = float32(math.Cos(angle)), float32(math.Sin(angle))
	}
	return rows, nil
}

func arcDocument(t testing.TB, count int) documents.Prepared {
	t.Helper()
	var text strings.Builder
	for i := 0; i < count; i++ {
		fmt.Fprintf(&text, "row-%03d %s\n", i, strings.Repeat("x", 311))
	}
	doc, err := documents.Parse(t.Context(), documents.Input{Name: "arc.txt", Data: []byte(text.String())})
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

type countedVector struct {
	searchworker.Vector
	builds int
}

func (v *countedVector) Build(ctx context.Context, rows [][]float32) ([]byte, error) {
	v.builds++
	return v.Vector.Build(ctx, rows)
}

func TestApproximateRustRefinesCachesAndRepairs(t *testing.T) {
	path := os.Getenv("COVE_TEST_SEARCH_WORKER")
	if path == "" {
		t.Skip("set COVE_TEST_SEARCH_WORKER for Rust integration")
	}
	ctx := t.Context()
	db, err := persistence.OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	doc := arcDocument(t, 100)
	project, err := db.SaveProject(ctx, "", persistence.ProjectInput{Name: "Sources"})
	if err != nil {
		t.Fatal(err)
	}
	project, err = db.AddProjectSource(ctx, project.ID, project.Revision, doc)
	if err != nil {
		t.Fatal(err)
	}
	project, err = db.SetProjectSourceUsage(ctx, project.ID, project.Sources[0].ID, project.Revision, "search")
	if err != nil {
		t.Fatal(err)
	}
	type library interface {
		Store
		persistence.VectorStore
	}
	for name, lib := range map[string]library{"personal": db, "project": db.ProjectLibrary(project.ID)} {
		t.Run(name, func(t *testing.T) {
			v := &countedVector{Vector: searchworker.Vector{Executable: path}}
			defer v.Close()
			s := New(db, arcEngine{}).WithVectorEngine(v).WithStore(lib)
			if err := s.Import(ctx, doc); err != nil {
				t.Fatal(err)
			}
			ids := []string{doc.ID}
			exact, err := s.SearchAbove(ctx, ids, "target", .9999)
			if err != nil || len(exact.Hits) != 1 || exact.Hits[0].Ordinal != 53 || v.builds != 0 {
				t.Fatalf("unexpected exact baseline: %d hits, %v", len(exact.Hits), err)
			}
			opts := SearchOptions{Minimum: .9999, Mode: Approximate}
			check := func(wantBuilds int) persistence.VectorIndex {
				t.Helper()
				got, err := s.SearchRanked(ctx, ids, "target", opts)
				if err != nil || got.AppliedMode != Approximate || got.ApproximateUnavailable || v.builds != wantBuilds || len(got.Hits) != 1 {
					t.Fatalf("approximate search: mode %s, fallback %v, builds %d, hits %d, %v", got.AppliedMode, got.ApproximateUnavailable, v.builds, len(got.Hits), err)
				}
				a, b := got.Hits[0], exact.Hits[0]
				if a.Score != b.Score || a.Selection != b.Selection || a.Text != b.Text || a.Source.Sections[0] != b.Source.Sections[0] {
					t.Fatal("approximate search changed the score or citation")
				}
				index, err := lib.VectorIndex(ctx, doc.ID, s.ModelHash(), IndexVersion)
				if err != nil || index.Count != 100 || len(index.Graph) < 100*512 || len(index.Graph) >= 100*512*4 {
					t.Fatal("expected a compact graph", err)
				}
				return index
			}
			check(1)
			if err := s.Import(ctx, doc); err != nil {
				t.Fatal(err)
			}
			index := check(1)
			index.Graph = []byte("broken")
			if err := lib.SaveVectorGraph(ctx, index); err != nil {
				t.Fatal(err)
			}
			check(2)
			other, err := s.WithModel(localmodels.MultilingualEmbeddingID)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = other.SearchRanked(ctx, ids, "target", opts); err == nil {
				t.Fatal("mixed model indexes")
			}
		})
	}
}

type failedVector struct{ cancel context.CancelFunc }

func (f failedVector) Build(context.Context, [][]float32) ([]byte, error) {
	if f.cancel != nil {
		f.cancel()
	}
	return nil, errors.New("unavailable")
}
func (failedVector) Search(context.Context, []byte, int, []float32, int) ([]int, error) {
	return nil, errors.New("unavailable")
}

func TestApproximateFallsBackPerDocumentUnlessCanceled(t *testing.T) {
	ctx := t.Context()
	db, err := persistence.OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := New(db, arcEngine{}).WithVectorEngine(failedVector{})
	doc := arcDocument(t, 100)
	small, err := documents.Parse(ctx, documents.Input{Name: "small.txt", Data: []byte("row-053 exact")})
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range []documents.Prepared{doc, small} {
		if err := s.Import(ctx, source); err != nil {
			t.Fatal(err)
		}
	}
	opts := SearchOptions{Mode: Approximate, Minimum: .9999}
	for _, ids := range [][]string{{small.ID}, {doc.ID, small.ID}} {
		got, err := s.SearchRanked(ctx, ids, "target", opts)
		if err != nil || got.AppliedMode != Semantic || got.ApproximateUnavailable != (len(ids) > 1) || len(got.Hits) != len(ids) {
			t.Fatal("unexpected exact fallback", err)
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if _, err := s.WithVectorEngine(failedVector{cancel}).SearchRanked(ctx, []string{doc.ID}, "target", opts); !errors.Is(err, context.Canceled) {
		t.Fatal("worker cancellation triggered fallback", err)
	}
}

// Includes local storage, a warm worker round trip and exact refinement. The synthetic
// embedder intentionally excludes the common model inference latency.
func BenchmarkDocumentCandidates(b *testing.B) {
	path := os.Getenv("COVE_TEST_SEARCH_WORKER")
	if path == "" {
		b.Skip("set COVE_TEST_SEARCH_WORKER for Rust integration")
	}
	ctx := b.Context()
	db, err := persistence.OpenSQLite(":memory:")
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	for _, count := range []int{100, 180} {
		doc := arcDocument(b, count)
		v := &searchworker.Vector{Executable: path}
		defer v.Close()
		s := New(db, arcEngine{}).WithVectorEngine(v)
		if err := s.Import(ctx, doc); err != nil {
			b.Fatal(err)
		}
		for _, mode := range []SearchMode{Semantic, Approximate} {
			b.Run(fmt.Sprintf("%d/%s", count, mode), func(b *testing.B) {
				query := func() {
					got, err := s.SearchRanked(ctx, []string{doc.ID}, "target", SearchOptions{Mode: mode})
					if err != nil || got.AppliedMode != mode || len(got.Hits) == 0 || got.Hits[0].Ordinal != 53 {
						b.Fatal("invalid result or fallback", err)
					}
				}
				query()
				b.ReportAllocs()
				b.ResetTimer()
				for b.Loop() {
					query()
				}
			})
		}
	}
}
