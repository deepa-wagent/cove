package retrieval

import (
	"context"
	"errors"
	"math"
	"slices"

	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
)

type VectorEngine interface {
	Build(context.Context, [][]float32) ([]byte, error)
	Search(context.Context, []byte, int, []float32, int) ([]int, error)
}

func (s *Service) WithVectorEngine(engine VectorEngine) *Service {
	scoped := *s
	scoped.vector = engine
	return &scoped
}

func validVector(vector []float32) bool {
	if len(vector) != 512 {
		return false
	}
	var squaredNorm float64
	for _, v := range vector {
		squaredNorm += float64(v) * float64(v)
	}
	return unitLength(squaredNorm)
}

// Both models normalize after projection. Allow FP32 rounding while rejecting
// non-finite or mis-scaled vectors during reuse and cosine scoring.
func unitLength(squaredNorm float64) bool {
	return math.Abs(squaredNorm-1) <= 1e-4
}

// Reuse only identical text in the same document, model and chunking
// version. Section ownership and ordinals always come from the new parse.
// Explicit reindex can also repair an unreadable or malformed old index.
func (s *Service) embedChanges(ctx context.Context, id string, chunks []persistence.LocalChunk) error {
	known := make(map[string][]float32)
	old, err := s.store.ReadLocalChunks(ctx, id, s.ModelHash(), IndexVersion)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err == nil {
		for _, c := range old {
			if c.DocumentID == id && validVector(c.Vector) {
				known[c.Text] = c.Vector
			}
		}
	}
	var missing []string
	for _, c := range chunks {
		if _, ok := known[c.Text]; !ok {
			missing = append(missing, c.Text)
			known[c.Text] = nil
		}
	}
	for batch := range slices.Chunk(missing, 16) {
		if err := ctx.Err(); err != nil {
			return err
		}
		vectors, err := s.embed(ctx, batch)
		if err != nil {
			return err
		}
		if len(vectors) != len(batch) {
			return errors.New("The embedding runtime returned the wrong batch length.")
		}
		for i, text := range batch {
			if !validVector(vectors[i]) {
				return errors.New("The embedding runtime returned an invalid vector.")
			}
			known[text] = vectors[i]
		}
	}
	for i, c := range chunks {
		chunks[i].Vector = known[c.Text]
	}
	return ctx.Err()
}

// The minimum search beam already visits 96 nodes. Below that size
// scanning the original vectors avoids a round trip and loses no recall.
const smallIndex = 96

// Build only on explicit approximate search. One immutable graph belongs
// to one document generation. If a graph is outdated or damaged, rebuild it
// once from authoritative vectors before falling back to the exact scan.
func (s *Service) shortlist(ctx context.Context, store persistence.VectorStore, index persistence.VectorIndex, query []float32) ([]persistence.LocalChunk, error) {
	k := 32
	if index.Count > 256 {
		k = 64
	}
	var positions []int
	var err error
	if len(index.Graph) > 0 {
		positions, err = s.vector.Search(ctx, index.Graph, index.Count, query, k)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	if len(index.Graph) == 0 || err != nil {
		chunks, e := s.store.ReadLocalChunks(ctx, index.ID, index.Model, index.Version)
		if e != nil {
			return nil, e
		}
		if len(chunks) != index.Count {
			return nil, errGraph
		}
		rows := make([][]float32, len(chunks))
		for i, c := range chunks {
			if c.Ordinal != i || c.DocumentID != index.ID {
				return nil, errGraph
			}
			rows[i] = c.Vector
		}
		index.Graph, err = s.vector.Build(ctx, rows)
		if err != nil {
			return nil, err
		}
		positions, err = s.vector.Search(ctx, index.Graph, index.Count, query, k)
		if err != nil {
			return nil, err
		}
		if err = store.SaveVectorGraph(ctx, index); err != nil {
			return nil, err
		}
	}
	// Read only shortlisted FP32 rows. Restore canonical order so identical
	// exact scores have the same tie break as ordinary semantic search.
	if len(positions) != k {
		return nil, errGraph
	}
	slices.Sort(positions)
	selected, err := store.VectorCandidates(ctx, index, positions)
	if err != nil {
		return nil, err
	}
	if len(selected) != k {
		return nil, errGraph
	}
	for i, c := range selected {
		if c.DocumentID != index.ID || c.Ordinal != positions[i] || len(c.Vector) != 512 {
			return nil, errGraph
		}
	}
	return selected, nil
}

var errGraph = errors.New("The approximate index is unavailable.")
