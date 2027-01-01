package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

type StudioQuery struct {
	Query     string `json:"query"`
	Archived  bool   `json:"archived"`
	ProjectID string `json:"project_id"`
	Source    string `json:"source"`
}

type StudioItem struct {
	*StudioTiming
	Kind      string `json:"kind"`
	ID        string `json:"id"`
	ProjectID string `json:"project_id,omitempty"`
	Title     string `json:"title"`
	Excerpt   string `json:"excerpt,omitempty"`
	MessageID string `json:"message_id,omitempty"`
	Revision  int64  `json:"revision,omitempty"`
}

// A pointer distinguishes a recording's first interval (index and start
// may both be zero) from a result without a timeline.
type StudioTiming struct {
	SegmentIndex int     `json:"segment_index"`
	Start        float64 `json:"start"`
	End          float64 `json:"end"`
}

type StudioCandidate struct {
	StudioItem
	Literal   bool
	UpdatedAt int64
}

type StudioStore interface {
	StudioCandidates(context.Context, StudioQuery, []string) ([]StudioCandidate, error)
	CurrentStudioCandidates(context.Context, StudioQuery, []StudioCandidate) ([]bool, error)
}

// Only identifiers from the fixed statements below reach SQL. Quote each
// phrase separately, so punctuation and FTS operators remain literal input.
// Short and NUL-containing terms cannot be represented by a trigram.
func studioPredicate(index, row string, columns []string, terms []string) (string, []any) {
	var phrases, clauses []string
	var args []any
	for _, term := range terms {
		if utf8.RuneCountInString(term) >= 3 && !strings.ContainsRune(term, 0) {
			phrases = append(phrases, `"`+strings.ReplaceAll(term, `"`, `""`)+`"`)
			continue
		}
		for _, col := range columns {
			clauses = append(clauses, containsStudioText(col))
			args = append(args, term)
		}
	}
	if len(phrases) > 0 {
		clauses = append(clauses, row+" IN (SELECT rowid FROM "+index+" WHERE "+index+" MATCH ?)")
		args = append(args, strings.Join(phrases, " OR "))
	}
	return "(" + strings.Join(clauses, " OR ") + ")", args
}

func containsStudioText(col string) string {
	return "cove_contains(CAST(NULLIF(" + col + ",'') AS BLOB),CAST(? AS BLOB))=1"
}

func studioTerms(query string, keywords []string) []string {
	terms := []string{query}
	seen := map[string]bool{query: true}
	for _, term := range keywords {
		term = strings.ToLower(term)
		if term != "" && !seen[term] {
			terms = append(terms, term)
			seen[term] = true
		}
	}
	return terms
}

// Prefer an occurrence at a word boundary inside long bodies. A mention of
// COVE-1280 at the top of a canvas should not hide COVE-128 near the end.
// Only the Rust tokenizer decides whether the excerpt is an exact match.
func studioExcerpt(body, lowered, term string) string {
	if term == "" {
		return ""
	}
	first := strings.Index(lowered, term)
	if first < 0 {
		return ""
	}
	continues := func(b byte) bool {
		return b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b == '_' || b == '-'
	}
	pos := first
	for pos >= 0 {
		end := pos + len(term)
		if (pos == 0 || !continues(lowered[pos-1])) && (end == len(lowered) || !continues(lowered[end])) {
			return searchExcerptAt(body, lowered, term, pos)
		}
		next := strings.Index(lowered[end:], term)
		if next < 0 {
			break
		}
		pos = end + next
	}
	return searchExcerptAt(body, lowered, term, first)
}

// Use the same WAL snapshot for all candidate lists. Each has an
// independent cap so a large chat cannot displace a saved library item.
// Release the snapshot before invoking the worker.
func (s *SQLiteStore) StudioCandidates(ctx context.Context, input StudioQuery, keywords []string) ([]StudioCandidate, error) {
	db := s.reader
	if db == nil {
		db = s.db
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	literal := strings.ToLower(input.Query)
	terms := studioTerms(literal, keywords)
	var candidates []StudioCandidate
	read := func(audio bool, statement string, args ...any) error {
		rows, err := tx.QueryContext(ctx, statement, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var hit StudioCandidate
			var body string
			fields := []any{&hit.Kind, &hit.ID, &hit.ProjectID, &hit.Title, &hit.MessageID, &hit.Revision, &hit.UpdatedAt, &body}
			if audio {
				hit.StudioTiming = &StudioTiming{}
				fields = append(fields, &hit.SegmentIndex, &hit.Start, &hit.End)
			}
			if err := rows.Scan(fields...); err != nil {
				return err
			}
			// Verify against the saved originals, including NULs, and extract
			// just the window around the first applicable search term.
			title := ""
			if hit.MessageID == "" && (!audio || hit.SegmentIndex == 0) {
				title = strings.ToLower(hit.Title)
			}
			lowered := strings.ToLower(body)
			hit.Literal = strings.Contains(title, literal) || strings.Contains(lowered, literal)
			found := false
			for _, term := range terms {
				found = found || strings.Contains(title, term)
				if hit.Excerpt = studioExcerpt(body, lowered, term); hit.Excerpt != "" {
					found = true
					break
				}
			}
			if found {
				candidates = append(candidates, hit)
			}
		}
		return rows.Err()
	}

	all := input.Source == "" || input.Source == "all"
	if all || input.Source == "chat" {
		// Take one turn per chat before its next matching turn. Retain
		// alternatives so a substring in an early message cannot mask
		// an exact token in a later one. Chat deduplicates after ranking.
		predicate, args := studioPredicate("message_search", "m.rowid", []string{"m.body"}, terms)
		statement := `WITH matches AS MATERIALIZED (
 SELECT m.rowid AS message_row,c.rowid AS chat_row,m.created_at,m.id,
        ` + containsStudioText("m.body") + ` AS full_match
 FROM messages m JOIN conversations c ON c.id=m.conversation_id
 WHERE (c.archived_at IS NOT NULL)=? AND m.role IN ('user','assistant') AND ` + predicate + `
), ranked AS (
 SELECT *, row_number() OVER (PARTITION BY chat_row ORDER BY full_match DESC,created_at,id) AS position FROM matches
)
SELECT 'chat',c.id,coalesce(c.project_id,''),c.title,m.id,0,c.updated_at,m.body
FROM ranked r JOIN conversations c ON c.rowid=r.chat_row JOIN messages m ON m.rowid=r.message_row
ORDER BY r.full_match DESC,r.position,c.archived_at DESC,c.pinned_at DESC,c.updated_at DESC,c.id LIMIT 64`
		if err := read(false, statement, append([]any{literal, input.Archived}, args...)...); err != nil {
			return nil, err
		}
		predicate, args = studioPredicate("conversation_title_search", "c.rowid", []string{"c.title"}, terms)
		statement = `SELECT 'chat',c.id,coalesce(c.project_id,''),c.title,'',0,c.updated_at,''
FROM conversations c WHERE (c.archived_at IS NOT NULL)=? AND ` + predicate + `
ORDER BY ` + containsStudioText("c.title") + ` DESC,c.archived_at DESC,c.pinned_at DESC,c.updated_at DESC,c.id LIMIT 64`
		if err := read(false, statement, append(append([]any{input.Archived}, args...), literal)...); err != nil {
			return nil, err
		}
	}
	for _, kind := range []string{"memory", "canvas"} {
		if !all && input.Source != kind {
			continue
		}
		predicate, args := studioPredicate("library_search", "l.rowid", []string{"l.title", "l.body"}, terms)
		statement := `SELECT l.kind,l.id,coalesce(l.project_id,''),l.title,'',l.revision,l.updated_at,l.body
FROM chat_library l WHERE l.kind=? AND l.paused=0 AND (l.project_id IS NULL OR l.project_id=?) AND ` + predicate + `
ORDER BY (` + containsStudioText("l.title") + " OR " + containsStudioText("l.body") + `) DESC,l.updated_at DESC,l.id LIMIT 64`
		if err := read(false, statement, append(append([]any{kind, input.ProjectID}, args...), literal, literal)...); err != nil {
			return nil, err
		}
	}
	if all || input.Source == "audio" {
		predicate, args := studioPredicate("audio_search", "s.rowid", []string{"s.title", "s.body"}, terms)
		statement := `SELECT 'audio',a.id,'',a.title,'',0,a.created_at,s.body,s.ordinal,s.start,s.end
FROM studio_audio_segments s JOIN studio_audio a ON a.id=s.audio_id WHERE ` + predicate + `
ORDER BY (` + containsStudioText("s.title") + " OR " + containsStudioText("s.body") + `) DESC,a.created_at DESC,a.id,s.ordinal LIMIT 64`
		if err := read(true, statement, append(args, literal, literal)...); err != nil {
			return nil, err
		}
	}
	return candidates, tx.Commit()
}

// Ranking happens outside the read transaction. Recheck the bounded set in
// one statement so edits, pauses, archive moves and deletes during ranking
// cannot expose a stale excerpt. Only references go back to SQLite.
func (s *SQLiteStore) CurrentStudioCandidates(ctx context.Context, input StudioQuery, candidates []StudioCandidate) ([]bool, error) {
	refs := make([][7]any, len(candidates))
	for i, c := range candidates {
		refs[i] = [7]any{c.Kind, c.ID, c.ProjectID, c.MessageID, c.Revision, c.UpdatedAt, nil}
		if c.StudioTiming != nil {
			refs[i][6] = c.SegmentIndex
		}
	}
	data, err := json.Marshal(refs)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `WITH requested AS (
 SELECT key AS pos,value->>0 AS kind,value->>1 AS id,value->>2 AS project,value->>3 AS message,
        value->>4 AS revision,value->>5 AS updated,value->>6 AS segment FROM json_each(?)
)
SELECT r.pos FROM requested r JOIN conversations c ON r.kind='chat' AND c.id=r.id
WHERE (c.archived_at IS NOT NULL)=? AND coalesce(c.project_id,'')=r.project AND c.updated_at=r.updated
AND (r.message='' OR EXISTS(SELECT 1 FROM messages m WHERE m.id=r.message AND m.conversation_id=c.id AND m.role IN ('user','assistant')))
UNION ALL
SELECT r.pos FROM requested r JOIN chat_library l ON l.id=r.id AND r.kind=l.kind
WHERE l.paused=0 AND (l.project_id IS NULL OR l.project_id=?) AND coalesce(l.project_id,'')=r.project
AND l.revision=r.revision AND l.updated_at=r.updated
UNION ALL
SELECT r.pos FROM requested r JOIN studio_audio a ON r.kind='audio' AND a.id=r.id
JOIN studio_audio_segments s ON s.audio_id=a.id AND s.ordinal=r.segment
WHERE a.created_at=r.updated`, string(data), input.Archived, input.ProjectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	valid := make([]bool, len(candidates))
	for rows.Next() {
		var i int
		if err := rows.Scan(&i); err != nil {
			return nil, err
		}
		valid[i] = true
	}
	return valid, rows.Err()
}
