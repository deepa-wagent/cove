package persistence

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"math"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/tokenfunplus/cove/services/local-service/internal/documents"
)

const removeStudioAudioSchema = removeSearchGraphSchema + `
DROP TRIGGER audio_search_insert;
DROP TRIGGER audio_search_delete;
DROP TABLE audio_search;
DROP VIEW audio_search_content;
DROP TABLE studio_audio_segments;
DROP TABLE studio_audio;`

func savedAudioFixture() StudioAudioInput {
	return StudioAudioInput{
		File: documents.Input{
			Name: "Conference.wav",
			Data: append([]byte("RIFF\x64\x1f\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x40\x1f\x00\x00\x01\x00\x08\x00data\x40\x1f\x00\x00"), bytes.Repeat([]byte{128}, 8000)...),
		},
		Segments: []AudioSegment{{0, .25, "Budget"}, {.5, 1, "\u6570\u636e\u5e93 \u30c6\u30b9\u30c8"}},
	}
}

func TestStudioAudioMigrationAndLifecycle(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	path := filepath.Join(dir, "cove.sqlite")
	open := func() *SQLiteStore {
		t.Helper()
		s, err := OpenSQLite(path)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	if _, err := s.db.Exec(removeStudioAudioSchema + "PRAGMA user_version=39"); err != nil {
		t.Fatal(err)
	}
	checkBackupTest(t, s.Close())
	s = open()
	if pragmaInt(t, s.db, "user_version") != schemaVersion {
		t.Fatal("missing audio migration")
	}
	in := savedAudioFixture()
	item, err := s.SaveStudioAudio(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if item.ID == "" || item.Title != in.File.Name || item.SegmentCount != 2 {
		t.Fatal("incomplete audio summary")
	}
	check := func(n int) {
		t.Helper()
		for _, term := range []string{"conference", "budget", "\u6570\u636e\u5e93", "\u30c6\u30b9\u30c8"} {
			checkStudioIndex(t, s, "audio_search", term, n)
		}
		if _, err := s.db.Exec("INSERT INTO audio_search(audio_search,rank) VALUES('integrity-check',1)"); err != nil {
			t.Fatal(err)
		}
		var segments int
		if err := s.db.QueryRow("SELECT count(*) FROM studio_audio_segments").Scan(&segments); err != nil || segments != n*2 {
			t.Fatal("stale audio segments", err)
		}
	}
	check(1)
	checkBackupTest(t, s.Close())
	backups := BackupStore{Directory: dir}
	copy, err := backups.Create()
	checkBackupTest(t, err)
	s = open()
	checkBackupTest(t, s.DeleteStudioAudio(ctx, item.ID))
	check(0)
	if _, err := s.ReadStudioAudio(ctx, item.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("deleted original survived")
	}
	checkBackupTest(t, s.Close())
	_, err = backups.Restore(copy.ID)
	checkBackupTest(t, err)
	s = open()
	defer s.Close()
	restored, err := s.ReadStudioAudio(ctx, item.ID)
	if err != nil || restored.StudioAudioSummary != item || !reflect.DeepEqual(restored.StudioAudioInput, in) {
		t.Fatal("original or transcript changed", err)
	}
	check(1)
	checkBackupTest(t, s.ClearChatData(ctx))
	check(0)
	if items, err := s.ListStudioAudio(ctx); err != nil || items == nil || len(items) != 0 {
		t.Fatal("clear retained recordings", err)
	}
}

func TestStudioAudioValidationAndAtomicSave(t *testing.T) {
	s := projectTestStore(t)
	ctx := t.Context()
	for ext, header := range map[string]string{
		".WAV": "RIFF....WAVE", ".m4a": "....ftypM4A ", ".mp3": "\xff\xfb", ".aac": "\xff\xf1",
		".aiff": "FORM....AIFF", ".caf": "caff", ".flac": "fLaC",
	} {
		if !validAudioFile(documents.Input{Name: "Clip" + ext, Data: []byte(header + strings.Repeat("\x00", 12))}) {
			t.Fatal("unsupported speech tool format", ext)
		}
	}
	for _, mutate := range []func(*StudioAudioInput){
		func(in *StudioAudioInput) { in.File.Name = "../private.wav" },
		func(in *StudioAudioInput) { in.File.Name = "file.htm" },
		func(in *StudioAudioInput) { in.File.Name = "file.mp3" },
		func(in *StudioAudioInput) { in.File.Data = []byte("<html>invalid</html>") },
		func(in *StudioAudioInput) {
			data := make([]byte, 16<<20+1)
			copy(data, in.File.Data)
			in.File.Data = data
		},
		func(in *StudioAudioInput) { in.Segments = nil },
		func(in *StudioAudioInput) {
			in.Segments = make([]AudioSegment, MaxAudioSegments+1)
			for i := range in.Segments {
				in.Segments[i] = AudioSegment{float64(i) / 100, float64(i+1) / 100, "word"}
			}
		},
		func(in *StudioAudioInput) { in.Segments[0].Text = "  " },
		func(in *StudioAudioInput) { in.Segments[0].Text = strings.Repeat("a", 120001) },
		func(in *StudioAudioInput) { in.Segments[0].Start = -1 },
		func(in *StudioAudioInput) { in.Segments[0].End = 0 },
		func(in *StudioAudioInput) { in.Segments[1].Start = .1 },
		func(in *StudioAudioInput) { in.Segments[1].End = 301 },
		func(in *StudioAudioInput) { in.Segments[0].End = math.NaN() },
	} {
		in := savedAudioFixture()
		mutate(&in)
		if _, err := s.SaveStudioAudio(ctx, in); !errors.Is(err, ErrAudioInput) {
			t.Fatal("invalid recording accepted", err)
		}
	}
	in := savedAudioFixture()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.SaveStudioAudio(cancelled, in); !errors.Is(err, context.Canceled) {
		t.Fatal("expected cancellation", err)
	}
	if _, err := s.db.Exec("CREATE TRIGGER fail_second BEFORE INSERT ON studio_audio_segments WHEN new.ordinal=1 BEGIN SELECT RAISE(ABORT,'test'); END;"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveStudioAudio(ctx, in); err == nil {
		t.Fatal("accepted partial transcription")
	}
	checkStudioIndex(t, s, "audio_search", "budget", 0)
	if items, err := s.ListStudioAudio(ctx); err != nil || len(items) != 0 {
		t.Fatal("partial recording retained", err)
	}
	if _, err := s.db.Exec("DROP TRIGGER fail_second"); err != nil {
		t.Fatal(err)
	}
	for range 32 {
		if _, err := s.SaveStudioAudio(ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.SaveStudioAudio(ctx, in); !errors.Is(err, ErrAudioFull) {
		t.Fatal("library quota ignored", err)
	}
}
