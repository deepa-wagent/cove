package retrieval

import (
	"context"
	"errors"

	"github.com/tokenfunplus/cove/services/local-service/internal/documents"
	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
)

// SearchTemporary shares the model and its removal gate, but never opens the
// user's library. A new index lives only for this call, even for identical files.
func (service *Service) SearchTemporary(ctx context.Context, source documents.Prepared, query string) (Results, error) {
	var results Results
	err := service.Exclusive(ctx, func() error {
		scoped := service.WithStore(&temporaryIndex{})
		if err := scoped.Import(ctx, source); err != nil {
			return err
		}
		var err error
		results, err = scoped.searchRanked(ctx, []string{source.ID}, query, rankingOptions{distinctSections: false})
		return err
	})
	return results, err
}

type temporaryIndex struct {
	source documents.Prepared
	chunks []persistence.LocalChunk
}

func (idx *temporaryIndex) SaveLocalDocument(ctx context.Context, source documents.Prepared, _, _ string, chunks []persistence.LocalChunk) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, chunk := range chunks {
		if len(chunk.Vector) != 512 {
			return errors.New("The document embedding has an invalid dimension.")
		}
	}
	idx.source, idx.chunks = source, chunks
	return nil
}

func (idx *temporaryIndex) ReadLocalDocument(ctx context.Context, id string) (documents.Prepared, error) {
	if id != idx.source.ID {
		return documents.Prepared{}, errors.ErrUnsupported
	}
	return idx.source, ctx.Err()
}

func (idx *temporaryIndex) ReadLocalSnapshot(ctx context.Context, id string) (documents.Snapshot, error) {
	source, err := idx.ReadLocalDocument(ctx, id)
	return source.Snapshot, err
}

func (idx *temporaryIndex) ReadLocalChunks(ctx context.Context, id, _, _ string) ([]persistence.LocalChunk, error) {
	if id != idx.source.ID {
		return nil, errors.ErrUnsupported
	}
	return idx.chunks, ctx.Err()
}

// Library-wide operations have no meaning for a request-local index.
func (*temporaryIndex) ListLocalDocuments(context.Context) ([]persistence.LocalDocument, error) {
	return nil, errors.ErrUnsupported
}
func (*temporaryIndex) DeleteLocalDocument(context.Context, string) error {
	return errors.ErrUnsupported
}
func (*temporaryIndex) ClearLocalIndexes(context.Context) error { return errors.ErrUnsupported }
