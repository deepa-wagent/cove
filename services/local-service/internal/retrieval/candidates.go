package retrieval

import (
	"context"
	"errors"

	"github.com/tokenfunplus/cove/services/local-service/internal/documents"
	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
)

type searchBatch struct {
	index  persistence.VectorIndex
	chunks []persistence.LocalChunk
}

type searchPlan struct {
	sources map[string]documents.Prepared
	batches []searchBatch
	graphs  persistence.VectorStore
}

func (s *Service) exactChunks(ctx context.Context, id string) ([]persistence.LocalChunk, error) {
	chunks, err := s.store.ReadLocalChunks(ctx, id, s.ModelHash(), IndexVersion)
	if err == nil && len(chunks) == 0 {
		return nil, errors.New("Index the selected documents with this search model first.")
	}
	return chunks, err
}

// Validate every selection before starting query inference. In approximate
// mode defer reading full precision rows until the worker selects ordinals.
func (s *Service) prepareSearch(ctx context.Context, ids []string, mode SearchMode, result *Results) (searchPlan, error) {
	plan := searchPlan{sources: make(map[string]documents.Prepared), batches: make([]searchBatch, len(ids))}
	if mode == Approximate {
		result.AppliedMode = Semantic
		plan.graphs, _ = s.store.(persistence.VectorStore)
	}
	for i, id := range ids {
		if _, seen := plan.sources[id]; seen {
			return plan, errors.New("Select each document only once.")
		}
		snapshot, err := s.store.ReadLocalSnapshot(ctx, id)
		if err != nil {
			return plan, err
		}
		plan.sources[id] = documents.Prepared{Snapshot: snapshot}
		if plan.graphs != nil && s.vector != nil {
			index, err := plan.graphs.VectorIndex(ctx, id, s.ModelHash(), IndexVersion)
			if ctx.Err() != nil {
				return plan, ctx.Err()
			}
			if err == nil && index.Count > smallIndex && index.Count <= 1024 {
				plan.batches[i].index = index
				continue
			}
		}
		chunks, err := s.exactChunks(ctx, id)
		if err != nil {
			return plan, err
		}
		plan.batches[i].chunks = chunks
		if mode == Approximate && len(chunks) > smallIndex {
			result.ApproximateUnavailable = true
		}
	}
	return plan, nil
}

func (s *Service) candidates(ctx context.Context, plan searchPlan, query []float32, result *Results) ([]persistence.LocalChunk, error) {
	var candidates []persistence.LocalChunk
	for _, batch := range plan.batches {
		chunks := batch.chunks
		if batch.index.Count > 0 {
			var err error
			chunks, err = s.shortlist(ctx, plan.graphs, batch.index, query)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if err != nil {
				result.ApproximateUnavailable = true
				chunks, err = s.exactChunks(ctx, batch.index.ID)
				if err != nil {
					return nil, err
				}
			} else {
				result.AppliedMode = Approximate
			}
		}
		candidates = append(candidates, chunks...)
	}
	return candidates, nil
}
