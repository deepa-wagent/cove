package persistence

import (
	"context"
	"database/sql"
	"errors"
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/tokenfunplus/cove/services/local-service/internal/documents"
)

// Recordings and their timed transcripts are immutable. Index the recording
// name once, on the first segment, and keep the original bytes off the search
// path. Cascades also remove the FTS postings in the deletion transaction.
const studioAudioMigration = `
CREATE TABLE studio_audio (
  id TEXT PRIMARY KEY, title TEXT NOT NULL, segment_count INTEGER NOT NULL,
  created_at INTEGER NOT NULL, original BLOB NOT NULL
);
CREATE TABLE studio_audio_segments (
  id INTEGER PRIMARY KEY,
  audio_id TEXT NOT NULL REFERENCES studio_audio(id) ON DELETE CASCADE,
  ordinal INTEGER NOT NULL, start REAL NOT NULL, end REAL NOT NULL,
  title TEXT NOT NULL, body TEXT NOT NULL,
  UNIQUE(audio_id,ordinal)
);
CREATE VIEW audio_search_content AS
  SELECT id AS rowid, cove_search_text(CAST(NULLIF(title,'') AS BLOB)) AS title,
    cove_search_text(CAST(body AS BLOB)) AS body FROM studio_audio_segments;
CREATE VIRTUAL TABLE audio_search USING fts5(
  title, body, content='audio_search_content', content_rowid='rowid', tokenize='trigram case_sensitive 1'
);
CREATE TRIGGER audio_search_insert AFTER INSERT ON studio_audio_segments BEGIN
  INSERT INTO audio_search(rowid,title,body)
    SELECT rowid,title,body FROM audio_search_content WHERE rowid=new.rowid;
END;
CREATE TRIGGER audio_search_delete AFTER DELETE ON studio_audio_segments BEGIN
  INSERT INTO audio_search(audio_search,rowid,title,body)
    VALUES('delete',old.rowid,cove_search_text(CAST(NULLIF(old.title,'') AS BLOB)),
      cove_search_text(CAST(old.body AS BLOB)));
END;
PRAGMA user_version=40;`

const MaxAudioSegments = 6000

type AudioSegment struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	Text  string  `json:"text"`
}

type StudioAudioInput struct {
	File     documents.Input `json:"file"`
	Segments []AudioSegment  `json:"segments"`
}

type StudioAudioSummary struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	SegmentCount int    `json:"segment_count"`
	CreatedAt    int64  `json:"created_at"`
}

type StudioAudio struct {
	StudioAudioSummary
	StudioAudioInput
}

type StudioAudioStore interface {
	SaveStudioAudio(context.Context, StudioAudioInput) (StudioAudioSummary, error)
	ListStudioAudio(context.Context) ([]StudioAudioSummary, error)
	ReadStudioAudio(context.Context, string) (StudioAudio, error)
	DeleteStudioAudio(context.Context, string) error
}

var (
	ErrAudioInput = errors.New("invalid recording or transcript")
	ErrAudioFull  = errors.New("recording library full")
)

// The foreground speech tool already decoded the file. Require a matching
// container signature before retaining the original for local audio playback.
func validAudioFile(file documents.Input) bool {
	name, b := file.Name, file.Data
	if len(b) < 12 || len(b) > 16<<20 || !utf8.ValidString(name) || utf8.RuneCountInString(name) > 255 ||
		strings.ContainsAny(name, "/\\") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return false
	}
	ext := path.Ext(name)
	if strings.TrimSpace(strings.TrimSuffix(name, ext)) == "" {
		return false
	}
	switch strings.ToLower(ext) {
	case ".wav":
		return string(b[:4]) == "RIFF" && string(b[8:12]) == "WAVE"
	case ".m4a":
		return string(b[4:8]) == "ftyp"
	case ".mp3":
		return string(b[:3]) == "ID3" || (b[0] == 0xff && b[1]&0xe6 == 0xe2)
	case ".aac":
		return string(b[:4]) == "ADIF" || (b[0] == 0xff && b[1]&0xf6 == 0xf0)
	case ".aiff":
		return string(b[:4]) == "FORM" && (string(b[8:12]) == "AIFF" || string(b[8:12]) == "AIFC")
	case ".caf":
		return string(b[:4]) == "caff"
	case ".flac":
		return string(b[:4]) == "fLaC"
	}
	return false
}

func validStudioAudio(in StudioAudioInput) bool {
	if !validAudioFile(in.File) || len(in.Segments) == 0 || len(in.Segments) > MaxAudioSegments {
		return false
	}
	var last float64
	var total int
	for _, segment := range in.Segments {
		total += utf8.RuneCountInString(segment.Text)
		if !(last <= segment.Start && segment.Start < segment.End && segment.End <= 300) ||
			total > documents.MaxSourceCharacters || !utf8.ValidString(segment.Text) ||
			strings.ContainsRune(segment.Text, 0) || strings.TrimSpace(segment.Text) == "" {
			return false
		}
		last = segment.End
	}
	return true
}

func (s *SQLiteStore) SaveStudioAudio(ctx context.Context, in StudioAudioInput) (StudioAudioSummary, error) {
	var empty StudioAudioSummary
	if !validStudioAudio(in) {
		return empty, ErrAudioInput
	}
	id, err := newID()
	if err != nil {
		return empty, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM studio_audio").Scan(&count); err != nil {
		return empty, err
	}
	if count >= 32 {
		return empty, ErrAudioFull
	}
	created := time.Now()
	_, err = tx.ExecContext(ctx, `INSERT INTO studio_audio(id,title,original,segment_count,created_at) VALUES(?,?,?,?,?)`,
		id, in.File.Name, in.File.Data, len(in.Segments), created.UnixNano())
	if err != nil {
		return empty, err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO studio_audio_segments(audio_id,ordinal,start,end,title,body) VALUES(?,?,?,?,?,?)`)
	if err != nil {
		return empty, err
	}
	defer stmt.Close()
	title := in.File.Name
	for i, segment := range in.Segments {
		if _, err := stmt.ExecContext(ctx, id, i, segment.Start, segment.End, title, segment.Text); err != nil {
			return empty, err
		}
		title = ""
	}
	if err := tx.Commit(); err != nil {
		return empty, err
	}
	return StudioAudioSummary{ID: id, Title: in.File.Name, SegmentCount: len(in.Segments), CreatedAt: created.UnixMilli()}, nil
}

func (s *SQLiteStore) ListStudioAudio(ctx context.Context) ([]StudioAudioSummary, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id,title,segment_count,created_at/1000000 FROM studio_audio ORDER BY created_at DESC,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []StudioAudioSummary{}
	for rows.Next() {
		var item StudioAudioSummary
		if err := rows.Scan(&item.ID, &item.Title, &item.SegmentCount, &item.CreatedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *SQLiteStore) ReadStudioAudio(ctx context.Context, id string) (StudioAudio, error) {
	var empty, item StudioAudio
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, "SELECT id,title,segment_count,created_at/1000000,original FROM studio_audio WHERE id=?", id).
		Scan(&item.ID, &item.Title, &item.SegmentCount, &item.CreatedAt, &item.File.Data)
	if err != nil {
		return empty, err
	}
	item.File.Name = item.Title
	rows, err := tx.QueryContext(ctx, "SELECT start,end,body FROM studio_audio_segments WHERE audio_id=? ORDER BY ordinal", id)
	if err != nil {
		return empty, err
	}
	defer rows.Close()
	for rows.Next() {
		var segment AudioSegment
		if err := rows.Scan(&segment.Start, &segment.End, &segment.Text); err != nil {
			return empty, err
		}
		item.Segments = append(item.Segments, segment)
	}
	if err := rows.Err(); err != nil {
		return empty, err
	}
	if len(item.Segments) != item.SegmentCount || !validStudioAudio(item.StudioAudioInput) {
		return empty, errors.New("invalid saved recording")
	}
	return item, tx.Commit()
}

func (s *SQLiteStore) DeleteStudioAudio(ctx context.Context, id string) error {
	result, err := s.db.ExecContext(ctx, "DELETE FROM studio_audio WHERE id=?", id)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil {
		return err
	} else if count == 0 {
		return sql.ErrNoRows
	}
	return nil
}
