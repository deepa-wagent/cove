package persistence

import (
	"path/filepath"
	"testing"
)

const removeStudioSearchSchema = removeStudioAudioSchema + `
DROP TRIGGER conversation_title_search_insert;
DROP TRIGGER conversation_title_search_update;
DROP TRIGGER conversation_title_search_delete;
DROP TABLE conversation_title_search;
DROP VIEW conversation_title_search_content;
DROP TRIGGER library_search_insert;
DROP TRIGGER library_search_update;
DROP TRIGGER library_search_delete;
DROP TABLE library_search;
DROP VIEW library_search_content;`

func checkStudioIndex(t *testing.T, s *SQLiteStore, index, term string, want int) {
	t.Helper()
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM "+index+" WHERE "+index+" MATCH ?", term).Scan(&count); err != nil || count != want {
		t.Fatalf("%s matches for %q = %d, want %d, err=%v", index, term, count, want, err)
	}
}

func checkStudioIndexIntegrity(t *testing.T, s *SQLiteStore) {
	t.Helper()
	if _, err := s.db.Exec(`INSERT INTO conversation_title_search(conversation_title_search,rank) VALUES('integrity-check',1);
INSERT INTO library_search(library_search,rank) VALUES('integrity-check',1);`); err != nil {
		t.Fatal(err)
	}
}

func TestStudioIndexesUpgradeSchema38(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "existing.sqlite")
	s, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(removeStudioSearchSchema + "PRAGMA user_version=38"); err != nil {
		t.Fatal(err)
	}
	chat, err := s.CreateConversation(ctx, "Review \u00c4PFEL")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.SaveMemory(ctx, chat.ID, Memory{Scope: "conversation", Text: "Private"}); err != nil {
		t.Fatal(err)
	}
	for _, item := range []LibraryItem{
		{Kind: "memory", Title: "Language", Body: "Personal \u6570\u636e\u5e93"},
		{Kind: "memory", Title: "Paused", Body: "Hidden", Paused: true},
		{Kind: "canvas", Title: "Outline", Body: "First\x00Second \u30c6\u30b9\u30c8"},
	} {
		if _, err = s.SaveLibraryItem(ctx, item); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		s, err = OpenSQLite(path)
		if err != nil {
			t.Fatal(err)
		}
		if pragmaInt(t, s.db, "user_version") != schemaVersion {
			t.Fatal("incomplete Studio search migration")
		}
		checkStudioIndex(t, s, "conversation_title_search", "\u00e4pfel", 1)
		for _, term := range []string{"language", "outline", "\u6570\u636e\u5e93", "\u30c6\u30b9\u30c8", "second"} {
			checkStudioIndex(t, s, "library_search", term, 1)
		}
		for _, term := range []string{"paused", "hidden", "private"} {
			checkStudioIndex(t, s, "library_search", term, 0)
		}
		checkStudioIndexIntegrity(t, s)
		if err = s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStudioIndexMigrationFailureRollsBack(t *testing.T) {
	s := projectTestStore(t)
	if _, err := s.db.Exec(removeStudioSearchSchema + "PRAGMA user_version=38; CREATE TABLE library_search(id INTEGER)"); err != nil {
		t.Fatal(err)
	}
	if err := s.migrate(); err == nil {
		t.Fatal("migration accepted a conflicting table")
	}
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name LIKE 'conversation_title_search%' OR name='library_search_content'`).Scan(&count); err != nil || count != 0 || pragmaInt(t, s.db, "user_version") != 38 {
		t.Fatal("failed migration left partial state", err)
	}
}

func TestStudioIndexesTrackEditsPausesAndRemoval(t *testing.T) {
	ctx := t.Context()
	s := projectTestStore(t)
	chat, err := s.CreateConversation(ctx, "Before")
	if err != nil {
		t.Fatal(err)
	}
	checkStudioIndex(t, s, "conversation_title_search", "before", 1)
	if err = s.RenameConversation(ctx, chat.ID, "After"); err != nil {
		t.Fatal(err)
	}
	checkStudioIndex(t, s, "conversation_title_search", "before", 0)
	checkStudioIndex(t, s, "conversation_title_search", "after", 1)
	save := func(item LibraryItem) LibraryItem {
		t.Helper()
		saved, err := s.SaveLibraryItem(ctx, item)
		if err != nil {
			t.Fatal(err)
		}
		return saved
	}
	memory := save(LibraryItem{Kind: "memory", Title: "Tone", Body: "Concise"})
	checkStudioIndex(t, s, "library_search", "concise", 1)
	memory.Paused = true
	memory = save(memory)
	checkStudioIndex(t, s, "library_search", "tone", 0)
	checkStudioIndex(t, s, "library_search", "concise", 0)
	memory.Paused = false
	memory.Body = "Detailed"
	memory = save(memory)
	checkStudioIndex(t, s, "library_search", "detailed", 1)
	project, err := s.SaveProject(ctx, "", ProjectInput{Name: "Scoped"})
	if err != nil {
		t.Fatal(err)
	}
	canvas := save(LibraryItem{ProjectID: project.ID, Kind: "canvas", Title: "Outline", Body: "Previous"})
	canvas.Title, canvas.Body = "Revised", "Current"
	save(canvas)
	checkStudioIndex(t, s, "library_search", "outline", 0)
	checkStudioIndex(t, s, "library_search", "previous", 0)
	checkStudioIndex(t, s, "library_search", "revised", 1)
	checkStudioIndexIntegrity(t, s)
	if err = s.ClearChatData(ctx); err != nil {
		t.Fatal(err)
	}
	checkStudioIndex(t, s, "conversation_title_search", "after", 0)
	checkStudioIndex(t, s, "library_search", "current", 1)
	checkStudioIndex(t, s, "library_search", "detailed", 1)
	project, err = s.GetProject(ctx, project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteProject(ctx, project.ID, project.Revision, false, project.MembershipToken, project.LibraryToken); err != nil {
		t.Fatal(err)
	}
	checkStudioIndex(t, s, "library_search", "current", 0)
	if err = s.DeleteLibraryItem(ctx, memory.ID, memory.Revision); err != nil {
		t.Fatal(err)
	}
	checkStudioIndex(t, s, "library_search", "detailed", 0)
	checkStudioIndexIntegrity(t, s)
}
