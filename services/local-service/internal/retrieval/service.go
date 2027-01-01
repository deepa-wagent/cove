// Package retrieval searches explicitly selected documents on this Mac.
package retrieval

import (
	"context"
	"errors"
	"math"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tokenfunplus/cove/services/local-service/internal/documents"
	"github.com/tokenfunplus/cove/services/local-service/internal/localmodels"
	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
	"github.com/tokenfunplus/cove/services/local-service/internal/searchworker"
)

const IndexVersion = "cove-rune320-v1"

type Embedder interface {
	Embed(context.Context, []string) ([][]float32, error)
	Installed(string) bool
}
type Store interface {
	ListLocalDocuments(context.Context) ([]persistence.LocalDocument, error)
	SaveLocalDocument(context.Context, documents.Prepared, string, string, []persistence.LocalChunk) error
	ReadLocalDocument(context.Context, string) (documents.Prepared, error)
	ReadLocalSnapshot(context.Context, string) (documents.Snapshot, error)
	ReadLocalChunks(context.Context, string, string, string) ([]persistence.LocalChunk, error)
	DeleteLocalDocument(context.Context, string) error
	ClearLocalIndexes(context.Context) error
}
type Service struct {
	store  Store
	engine Embedder
	gate   chan struct{}
	model  localmodels.Model
	hybrid searchworker.Ranker
	vector VectorEngine
}
type Selection struct {
	DocumentID        string `json:"document_id"`
	Ordinal           int    `json:"ordinal"`
	ExtractionVersion string `json:"extraction_version,omitempty"`
}
type SearchMode string

const (
	Semantic    SearchMode = "semantic"
	Hybrid      SearchMode = "hybrid"
	Approximate SearchMode = "approximate"
)

type SearchOptions struct {
	Minimum float64    `json:"minimum_similarity"`
	Rerank  bool       `json:"rerank,omitempty"`
	Mode    SearchMode `json:"mode,omitempty"`
}

// Validate the whole request before Project search creates any missing indexes.
func (opts SearchOptions) Validate(ids []string, query string) error {
	if opts.Mode != "" && opts.Mode != Semantic && opts.Mode != Hybrid && opts.Mode != Approximate {
		return errors.New("Choose semantic, hybrid or approximate search.")
	}
	if math.IsNaN(opts.Minimum) || math.IsInf(opts.Minimum, 0) || opts.Minimum < 0 || opts.Minimum > 1 {
		return errors.New("Choose a minimum similarity between zero and one.")
	}
	query = strings.TrimSpace(query)
	if len(ids) == 0 || len(ids) > 4 || query == "" || utf8.RuneCountInString(query) > 400 {
		return errors.New("Select one to four documents and enter a query of up to 400 characters.")
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if seen[id] {
			return errors.New("Select each document only once.")
		}
		seen[id] = true
	}
	return nil
}

type Hit struct {
	Selection
	MatchedBy []string           `json:"matched_by,omitempty"`
	Score     float64            `json:"score"`
	Text      string             `json:"text"`
	Source    documents.Snapshot `json:"source"`
}
type Results struct {
	AppliedMode            SearchMode `json:"applied_mode,omitempty"`
	ApproximateUnavailable bool       `json:"approximate_unavailable,omitempty"`
	HybridUnavailable      bool       `json:"hybrid_unavailable,omitempty"`
	Reranked               bool       `json:"reranked,omitempty"`
	RerankUnavailable      bool       `json:"rerank_unavailable,omitempty"`
	Hits                   []Hit      `json:"hits"`
	ElapsedMS              int64      `json:"elapsed_ms"`
	ModelSHA256            string     `json:"model_sha256"`
	IndexVersion           string     `json:"index_version"`
}

func New(store Store, engine Embedder) *Service {
	return NewWithRanker(store, engine, nil)
}

func NewWithRanker(store Store, engine Embedder, ranker searchworker.Ranker) *Service {
	model, _ := localmodels.Lookup(localmodels.EmbeddingID)
	return &Service{store: store, engine: engine, gate: make(chan struct{}, 1), model: model, hybrid: ranker}
}

// WithStore reuses the embedding engine for an explicitly scoped document store.
// Callers serialize the scoped operation with the parent library lease.
func (service *Service) WithStore(store Store) *Service {
	scoped := NewWithRanker(store, service.engine, service.hybrid)
	scoped.model = service.model
	scoped.vector = service.vector
	return scoped
}

func (service *Service) WithModel(id string) (*Service, error) {
	if id == "" || id == service.model.ID {
		return service, nil
	}
	model, err := localmodels.Lookup(id)
	if err != nil || model.Role != "embedding" {
		return nil, errors.New("Choose a local document search model.")
	}
	scoped := *service
	scoped.model = model
	return &scoped, nil
}

func (service *Service) ModelHash() string { return service.model.SHA256 }

func (service *Service) embed(ctx context.Context, texts []string) ([][]float32, error) {
	if service.model.ID == localmodels.EmbeddingID {
		return service.engine.Embed(ctx, texts)
	}
	engine, ok := service.engine.(interface {
		EmbedModel(context.Context, string, []string) ([][]float32, error)
	})
	if !ok {
		return nil, errors.New("Multilingual embedding inference is unavailable.")
	}
	return engine.EmbedModel(ctx, service.model.ID, texts)
}

func (service *Service) Exclusive(ctx context.Context, work func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case service.gate <- struct{}{}:
		defer func() { <-service.gate }()
		if err := ctx.Err(); err != nil {
			return err
		}
		return work()
	case <-ctx.Done():
		return ctx.Err()
	}
}
func Chunks(source documents.Snapshot) []persistence.LocalChunk {
	result := []persistence.LocalChunk{}
	current := persistence.LocalChunk{DocumentID: source.ID}
	length := 0
	flush := func() {
		if current.Text != "" {
			current.Ordinal = len(result)
			result = append(result, current)
			current = persistence.LocalChunk{DocumentID: source.ID}
			length = 0
		}
	}
	for _, section := range source.Sections {
		text := []rune(strings.TrimSpace(section.Text))
		for len(text) > 0 {
			room := 320 - length
			if current.Text != "" {
				room--
			}
			if room <= 1 {
				flush()
				room = 320
			}
			count := min(len(text), room)
			piece := string(text[:count])
			text = text[count:]
			if current.Text != "" {
				current.Text += "\n"
				length++
			}
			current.Text += piece
			length += count
			if len(current.Sections) == 0 || current.Sections[len(current.Sections)-1] != section.ID {
				current.Sections = append(current.Sections, section.ID)
			}
			if length >= 319 {
				flush()
			}
		}
	}
	flush()
	return result
}

func (service *Service) Import(ctx context.Context, source documents.Prepared) error {
	return service.ImportWith(ctx, func() (documents.Prepared, error) { return source, nil })
}

// ImportWith admits source parsing and indexing as one library operation.
func (service *Service) ImportWith(ctx context.Context, prepare func() (documents.Prepared, error)) error {
	return service.Exclusive(ctx, func() error {
		source, err := prepare()
		if err != nil {
			return err
		}
		return service.importSource(ctx, source)
	})
}

func (service *Service) Reindex(ctx context.Context, id string, parser documents.Parser) error {
	return service.Exclusive(ctx, func() error {
		source, err := service.store.ReadLocalDocument(ctx, id)
		if err != nil {
			return err
		}
		if documents.NeedsPDFReextraction(source.Snapshot) {
			refreshed, err := parser(ctx, documents.Input{Name: source.Name, Data: source.Data})
			if err != nil {
				return err
			}
			if refreshed.ID != source.ID || refreshed.ExtractionVersion != documents.PDFExtractionVersion {
				return errors.New("The PDF could not be re-extracted from its original bytes.")
			}
			refreshed.Data = source.Data
			source = refreshed
		}
		return service.importSource(ctx, source)
	})
}

func (service *Service) importSource(ctx context.Context, source documents.Prepared) error {
	if !service.engine.Installed(service.model.ID) {
		return errors.New("Install the local document search model first.")
	}
	chunks := Chunks(source.Snapshot)
	if len(chunks) == 0 || len(chunks) > 1024 {
		return errors.New("The document cannot be indexed within the local chunk limit.")
	}
	if err := service.embedChanges(ctx, source.ID, chunks); err != nil {
		return err
	}
	return service.store.SaveLocalDocument(ctx, source, service.ModelHash(), IndexVersion, chunks)
}

func (service *Service) Search(ctx context.Context, ids []string, query string) (Results, error) {
	return service.SearchAbove(ctx, ids, query, 0)
}

// SearchAbove applies a user-selected ranking cutoff, never a confidence estimate.
func (service *Service) SearchAbove(ctx context.Context, ids []string, query string, minimum float64) (Results, error) {
	return service.SearchRanked(ctx, ids, query, SearchOptions{Minimum: minimum})
}

type rankingOptions struct {
	SearchOptions
	distinctSections bool
}

type rankedChunk struct {
	chunk     persistence.LocalChunk
	score     float64
	matchedBy []string
}

// SearchRanked refines candidates using original embeddings. Apply the cutoff
// before keyword fusion or model reranking, preserving the score and citation.
func (service *Service) SearchRanked(ctx context.Context, ids []string, query string, opts SearchOptions) (Results, error) {
	return service.searchRanked(ctx, ids, query, rankingOptions{SearchOptions: opts, distinctSections: true})
}

func (service *Service) searchRanked(ctx context.Context, ids []string, query string, opts rankingOptions) (Results, error) {
	started := time.Now()
	result := Results{Hits: []Hit{}, ModelSHA256: service.ModelHash(), IndexVersion: IndexVersion, AppliedMode: opts.Mode}
	err := service.Exclusive(ctx, func() error {
		if err := opts.Validate(ids, query); err != nil {
			return err
		}
		query = strings.TrimSpace(query)
		if !service.engine.Installed(service.model.ID) {
			return errors.New("Install the local document search model first.")
		}
		plan, err := service.prepareSearch(ctx, ids, opts.Mode, &result)
		if err != nil {
			return err
		}
		vectors, err := service.embed(ctx, []string{QueryText(service.model.ID, query)})
		if err != nil {
			return err
		}
		if len(vectors) != 1 || !validVector(vectors[0]) {
			return errors.New("The query embedding is invalid.")
		}
		candidates, err := service.candidates(ctx, plan, vectors[0], &result)
		if err != nil {
			return err
		}
		rankedChunks := make([]rankedChunk, 0, len(candidates))
		for _, chunk := range candidates {
			if err := ctx.Err(); err != nil {
				return err
			}
			if len(chunk.Vector) != len(vectors[0]) {
				return persistence.ErrInvalidLocalIndex
			}
			var score, squaredNorm float64
			for i, v := range chunk.Vector {
				score += float64(v) * float64(vectors[0][i])
				squaredNorm += float64(v) * float64(v)
			}
			if !unitLength(squaredNorm) {
				return persistence.ErrInvalidLocalIndex
			}
			if score >= opts.Minimum {
				rankedChunks = append(rankedChunks, rankedChunk{chunk: chunk, score: score})
			}
		}
		sort.SliceStable(rankedChunks, func(i, j int) bool { return rankedChunks[i].score > rankedChunks[j].score })
		if opts.Mode == Hybrid && len(rankedChunks) > 0 {
			ordered, err := service.hybridOrder(ctx, query, rankedChunks)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				result.AppliedMode, result.HybridUnavailable = Semantic, true
			} else {
				rankedChunks = ordered
			}
		}
		if opts.Rerank && len(rankedChunks) > 1 {
			texts := passageTexts(rankedChunks[:min(20, len(rankedChunks))])
			result.RerankUnavailable = true
			if ranker, ok := service.engine.(interface {
				Rerank(context.Context, string, []string) ([]localmodels.Rank, error)
			}); ok && service.engine.Installed(localmodels.RerankID) {
				ranks, e := ranker.Rerank(ctx, query, texts)
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if e == nil && len(ranks) == len(texts) {
					ordered := make([]rankedChunk, len(ranks))
					for i, r := range ranks {
						ordered[i] = rankedChunks[r.Index]
					}
					copy(rankedChunks, ordered)
					result.Reranked, result.RerankUnavailable = true, false
				}
			}
		}
		covered := map[string]bool{}
		for _, item := range rankedChunks {
			if len(result.Hits) == 5 {
				break
			}
			// Library attachments expand to full sections. A desktop search
			// returns only each chunk's text, so several hits can share a page.
			if opts.distinctSections {
				novel := false
				for _, section := range item.chunk.Sections {
					key := item.chunk.DocumentID + ":" + section
					if !covered[key] {
						novel = true
						covered[key] = true
					}
				}
				if !novel {
					continue
				}
			}

			source := service.selectSections(plan.sources[item.chunk.DocumentID], []persistence.LocalChunk{item.chunk})
			result.Hits = append(result.Hits, Hit{
				Selection: Selection{DocumentID: item.chunk.DocumentID, Ordinal: item.chunk.Ordinal},
				Score:     item.score, MatchedBy: item.matchedBy, Text: item.chunk.Text, Source: source.Snapshot,
			})
		}
		return ctx.Err()
	})
	result.ElapsedMS = time.Since(started).Milliseconds()
	return result, err
}

func passageTexts(items []rankedChunk) []string {
	texts := make([]string, len(items))
	for i := range items {
		texts[i] = items[i].chunk.Text
	}
	return texts
}

func (service *Service) hybridOrder(ctx context.Context, query string, items []rankedChunk) ([]rankedChunk, error) {
	if service.hybrid == nil {
		return nil, errors.New("Hybrid search is unavailable.")
	}
	matches, err := service.hybrid(ctx, query, passageTexts(items))
	if err != nil {
		return nil, err
	}
	// The worker adapter validates a full permutation before returning it.
	ordered := make([]rankedChunk, len(matches))
	for i, match := range matches {
		item := items[match.Index]
		item.matchedBy = []string{"semantic"}
		if match.Keyword {
			item.matchedBy = append(item.matchedBy, "keyword")
		}
		if match.Exact {
			item.matchedBy = append(item.matchedBy, "exact")
		}
		ordered[i] = item
	}
	return ordered, nil
}

// Selected reads immutable originals again; clients cannot supply citation text.
func (service *Service) Selected(ctx context.Context, selections []Selection, consume func([]documents.Prepared) error) error {
	return service.Exclusive(ctx, func() error {
		if len(selections) == 0 || len(selections) > 5 {
			return errors.New("Choose between one and five search results.")
		}
		grouped := map[string][]persistence.LocalChunk{}
		sources := map[string]documents.Prepared{}
		var order []string
		for _, selection := range selections {
			source, ok := sources[selection.DocumentID]
			if !ok {
				if len(order) == 4 {
					return errors.New("Attach results from at most four documents.")
				}
				var err error
				source, err = service.store.ReadLocalDocument(ctx, selection.DocumentID)
				if err != nil {
					return err
				}
				sources[selection.DocumentID] = source
				order = append(order, selection.DocumentID)
			}
			if selection.ExtractionVersion != source.ExtractionVersion &&
				(selection.ExtractionVersion != "" || source.ExtractionVersion == documents.PDFExtractionVersion || source.ExtractionVersion == documents.OCRExtractionVersion) {
				return errors.New("The selected result belongs to a different extraction. Search again.")
			}
			chunks, err := service.store.ReadLocalChunks(ctx, selection.DocumentID, service.ModelHash(), IndexVersion)
			if err != nil {
				return err
			}
			if selection.Ordinal < 0 || selection.Ordinal >= len(chunks) {
				return errors.New("The selected result is no longer in the local index. Search again.")
			}
			grouped[selection.DocumentID] = append(grouped[selection.DocumentID], chunks[selection.Ordinal])
		}
		prepared := make([]documents.Prepared, 0, len(order))
		for _, id := range order {
			prepared = append(prepared, service.selectSections(sources[id], grouped[id]))
		}
		return consume(prepared)
	})
}

func (service *Service) selectSections(source documents.Prepared, chunks []persistence.LocalChunk) documents.Prepared {
	selected := map[string]bool{}
	for _, chunk := range chunks {
		for _, id := range chunk.Sections {
			selected[id] = true
		}
	}
	sections := []documents.Section{}
	characters := 0
	for _, section := range source.Sections {
		if selected[section.ID] {
			sections = append(sections, section)
			characters += utf8.RuneCountInString(section.Text)
		}
	}
	source.Sections = sections
	source.Characters = characters
	source.Retrieval = &documents.Retrieval{ModelID: service.model.ID, ModelSHA256: service.ModelHash(), IndexVersion: IndexVersion}
	return source
}

// QueryText applies the retrieval instruction expected by a pinned embedding model.
func QueryText(modelID, query string) string {
	prefix := "\u4e3a\u8fd9\u4e2a\u53e5\u5b50\u751f\u6210\u8868\u793a\u4ee5\u7528\u4e8e\u68c0\u7d22\u76f8\u5173\u6587\u7ae0\uff1a"
	if modelID == localmodels.MultilingualEmbeddingID {
		prefix = "Instruct: Given a search query, retrieve relevant passages that answer the query\nQuery: "
	}
	return prefix + query
}
