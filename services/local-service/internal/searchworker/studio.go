package searchworker

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const studioVersion = 2

// Studio runs query analysis and lexical ranking independently of the model
// lifecycle. Debounced searches from different windows share a single slot.
type Studio struct {
	executable string
	gate       chan struct{}
}

func NewStudio(executable string) *Studio {
	return &Studio{executable: executable, gate: make(chan struct{}, 1)}
}

func (s *Studio) call(ctx context.Context, query string, passages []string) ([]byte, error) {
	callCtx, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
	defer cancel()
	select {
	case s.gate <- struct{}{}:
		defer func() { <-s.gate }()
	case <-callCtx.Done():
		return nil, callCtx.Err()
	}
	return invoke(callCtx, s.executable, studioVersion, query, passages)
}

func (s *Studio) Terms(ctx context.Context, query string) ([]string, error) {
	data, err := s.call(ctx, query, []string{})
	if err != nil {
		return nil, err
	}
	return decodeTerms(data)
}

func decodeTerms(data []byte) ([]string, error) {
	var reply struct {
		Version int      `json:"v"`
		Terms   []string `json:"terms"`
	}
	if json.Unmarshal(data, &reply) != nil || reply.Version != studioVersion || reply.Terms == nil || len(reply.Terms) > 8 {
		return nil, errUnavailable
	}
	seen := map[string]bool{}
	short := 0
	for _, word := range reply.Terms {
		n := utf8.RuneCountInString(word)
		if n < 3 {
			short++
		}
		if n > 256 || short > 2 || strings.TrimSpace(word) == "" || strings.IndexFunc(word, unicode.IsControl) != -1 || seen[word] {
			return nil, errUnavailable
		}
		seen[word] = true
	}
	return reply.Terms, nil
}

// Lexical returns only matching positions, in BM25 order. Literal substring
// verification and the choice of which sources are visible stay with the host.
func (s *Studio) Lexical(ctx context.Context, query string, passages []string) ([]Match, error) {
	data, err := s.call(ctx, query, passages)
	if err != nil {
		return nil, err
	}
	return decodeLexical(data, len(passages))
}

func decodeLexical(data []byte, n int) ([]Match, error) {
	var reply struct {
		Version int    `json:"v"`
		Lexical []*int `json:"lexical"`
		Exact   []*int `json:"exact"`
	}
	if json.Unmarshal(data, &reply) != nil || reply.Version != studioVersion {
		return nil, errUnavailable
	}
	lexical, exact := positions(reply.Lexical, n), positions(reply.Exact, n)
	if lexical == nil || exact == nil {
		return nil, errUnavailable
	}
	for i, hit := range exact {
		if hit && !lexical[i] {
			return nil, errUnavailable
		}
	}
	out := make([]Match, 0, len(reply.Lexical))
	for _, idx := range reply.Lexical {
		out = append(out, Match{Index: *idx, Keyword: true, Exact: exact[*idx]})
	}
	return out, nil
}
