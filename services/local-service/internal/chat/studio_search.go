package chat

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
	"github.com/tokenfunplus/cove/services/local-service/internal/searchworker"
)

var ErrStudioQuery = errors.New("invalid Studio search")

type StudioRanker interface {
	Terms(context.Context, string) ([]string, error)
	Lexical(context.Context, string, []string) ([]searchworker.Match, error)
}

// SetStudioRanker installs the offline keyword worker at startup. Studio
// remains usable without the model manager or a downloaded embedding model.
func (s *Service) SetStudioRanker(ranker StudioRanker) { s.studioRanker = ranker }

type StudioHit struct {
	persistence.StudioItem
	MatchedBy string `json:"matched_by"`
}

type StudioResults struct {
	Hits               []StudioHit `json:"hits"`
	RankingUnavailable bool        `json:"ranking_unavailable,omitempty"`
}

func (s *Service) SearchStudio(ctx context.Context, input persistence.StudioQuery) (StudioResults, error) {
	result := StudioResults{Hits: []StudioHit{}}
	input.Query = strings.TrimSpace(input.Query)
	if input.Query == "" || utf8.RuneCountInString(input.Query) > 256 || len(input.ProjectID) > 128 || strings.ContainsRune(input.ProjectID, 0) {
		return result, ErrStudioQuery
	}
	switch input.Source {
	case "", "all", "chat", "memory", "canvas", "audio":
	default:
		return result, ErrStudioQuery
	}
	store, ok := s.store.(persistence.StudioStore)
	if !ok {
		return result, ErrHistoryUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var terms []string
	result.RankingUnavailable = s.studioRanker == nil
	if s.studioRanker != nil {
		var err error
		terms, err = s.studioRanker.Terms(ctx, input.Query)
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		if err != nil {
			result.RankingUnavailable = true
			terms = nil
		}
	}
	candidates, err := store.StudioCandidates(ctx, input, terms)
	if err != nil || len(candidates) == 0 {
		return result, err
	}
	var matches []searchworker.Match
	if !result.RankingUnavailable {
		texts := make([]string, len(candidates))
		for i, c := range candidates {
			texts[i] = studioPassage(c)
		}
		matches, err = s.studioRanker.Lexical(ctx, input.Query, texts)
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		if err != nil {
			result.RankingUnavailable = true
			matches = nil
		}
	}
	current, err := store.CurrentStudioCandidates(ctx, input, candidates)
	if err != nil {
		return result, err
	}
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	result.Hits = studioHits(candidates, current, matches)
	return result, nil
}

func studioPassage(c persistence.StudioCandidate) string {
	if c.MessageID != "" || (c.StudioTiming != nil && c.SegmentIndex != 0) {
		// Titles compete separately. Repeating them on each turn would
		// attribute title matches to unrelated messages.
		return c.Excerpt
	}
	// Preserve the entire matched window even for older, unusually long titles.
	title := []rune(c.Title)
	return string(title[:min(232, len(title))]) + "\n" + c.Excerpt
}

// An exact ID wins over a longer ID containing it. Rank full phrases before
// individual keywords and keep literal substrings that are not whole tokens.
// A title and a turn can qualify independently, but open each chat only once.
func studioHits(candidates []persistence.StudioCandidate, current []bool, matches []searchworker.Match) []StudioHit {
	hits := []StudioHit{}
	type location struct {
		kind, id string
		segment  int
	}
	seen := map[location]int{}
	counts := map[string]int{}
	add := func(i int, reason string) {
		c := candidates[i]
		key := location{kind: c.Kind, id: c.ID}
		if c.StudioTiming != nil {
			key.segment = c.SegmentIndex
		}
		if !current[i] {
			return
		}
		if previous, ok := seen[key]; ok {
			// Keep the winning rank, but navigate to a matching turn
			// when both it and the title qualified in the same tier.
			if hits[previous].MatchedBy == reason && hits[previous].MessageID == "" && c.MessageID != "" {
				hits[previous].StudioItem = c.StudioItem
			}
			return
		}
		if counts[c.Kind] >= 50 {
			return
		}
		seen[key] = len(hits)
		counts[c.Kind]++
		hits = append(hits, StudioHit{StudioItem: c.StudioItem, MatchedBy: reason})
	}
	for _, m := range matches {
		if m.Exact {
			add(m.Index, "exact")
		}
	}
	for _, m := range matches {
		if candidates[m.Index].Literal {
			add(m.Index, "literal")
		}
	}
	for i, c := range candidates {
		if c.Literal {
			add(i, "literal")
		}
	}
	for _, m := range matches {
		add(m.Index, "keyword")
	}
	return hits
}
