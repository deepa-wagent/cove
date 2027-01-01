package chat

import (
	"context"

	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
)

// SaveStudioAudio is called only for an explicit save after foreground review.
// Serialize writes with ClearChatData so a queued save cannot undo a clear.
func (s *Service) SaveStudioAudio(ctx context.Context, in persistence.StudioAudioInput) (persistence.StudioAudioSummary, error) {
	store, ok := s.store.(persistence.StudioAudioStore)
	if !ok {
		return persistence.StudioAudioSummary{}, ErrHistoryUnavailable
	}
	epoch := s.libraryEpoch.Load()
	s.startMu.Lock()
	defer s.startMu.Unlock()
	if epoch != s.libraryEpoch.Load() {
		return persistence.StudioAudioSummary{}, ErrHistoryUnavailable
	}
	return store.SaveStudioAudio(ctx, in)
}

func (s *Service) ListStudioAudio(ctx context.Context) ([]persistence.StudioAudioSummary, error) {
	store, ok := s.store.(persistence.StudioAudioStore)
	if !ok {
		return nil, ErrHistoryUnavailable
	}
	return store.ListStudioAudio(ctx)
}

func (s *Service) ReadStudioAudio(ctx context.Context, id string) (persistence.StudioAudio, error) {
	store, ok := s.store.(persistence.StudioAudioStore)
	if !ok {
		return persistence.StudioAudio{}, ErrHistoryUnavailable
	}
	return store.ReadStudioAudio(ctx, id)
}

func (s *Service) DeleteStudioAudio(ctx context.Context, id string) error {
	store, ok := s.store.(persistence.StudioAudioStore)
	if !ok {
		return ErrHistoryUnavailable
	}
	s.startMu.Lock()
	defer s.startMu.Unlock()
	return store.DeleteStudioAudio(ctx, id)
}
