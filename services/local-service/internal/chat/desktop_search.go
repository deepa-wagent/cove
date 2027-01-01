package chat

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/tokenfunplus/cove/services/local-service/internal/documents"
	"github.com/tokenfunplus/cove/services/local-service/internal/retrieval"
)

// SearchDesktopDocument parses only caller-provided bytes. It cannot resolve
// document IDs, inspect projects or create draft tokens.
func (s *Service) SearchDesktopDocument(ctx context.Context, modelID string, input documents.Input, query string) (retrieval.Results, error) {
	if s.retrieval == nil || modelID == "" {
		return retrieval.Results{}, ErrLocalOnly
	}
	if strings.TrimSpace(query) == "" || utf8.RuneCountInString(query) > 400 {
		return retrieval.Results{}, documents.ErrInvalidDocument
	}
	engine, err := s.retrieval.WithModel(modelID)
	if err != nil {
		return retrieval.Results{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	source, err := s.parseAttachment(ctx, input)
	if err != nil {
		return retrieval.Results{}, err
	}
	return engine.SearchTemporary(ctx, source, query)
}
