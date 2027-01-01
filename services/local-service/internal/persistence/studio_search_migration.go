package persistence

// Studio reuses message_search for saved messages. External content keeps
// titles and current library text in their original tables. The views supply
// the same normalized input for writes, rebuilds and integrity checks.
const studioSearchMigration = `
CREATE VIEW conversation_title_search_content AS
  SELECT rowid, cove_search_text(CAST(NULLIF(title,'') AS BLOB)) AS title FROM conversations;
CREATE VIRTUAL TABLE conversation_title_search USING fts5(
  title, content='conversation_title_search_content', content_rowid='rowid', tokenize='trigram case_sensitive 1'
);
CREATE TRIGGER conversation_title_search_insert AFTER INSERT ON conversations BEGIN
  INSERT INTO conversation_title_search(rowid,title)
    SELECT rowid,title FROM conversation_title_search_content WHERE rowid=new.rowid;
END;
CREATE TRIGGER conversation_title_search_delete AFTER DELETE ON conversations BEGIN
  INSERT INTO conversation_title_search(conversation_title_search,rowid,title)
    VALUES('delete',old.rowid,cove_search_text(CAST(NULLIF(old.title,'') AS BLOB)));
END;
CREATE TRIGGER conversation_title_search_update AFTER UPDATE OF title ON conversations BEGIN
  INSERT INTO conversation_title_search(conversation_title_search,rowid,title)
    VALUES('delete',old.rowid,cove_search_text(CAST(NULLIF(old.title,'') AS BLOB)));
  INSERT INTO conversation_title_search(rowid,title)
    SELECT rowid,title FROM conversation_title_search_content WHERE rowid=new.rowid;
END;
INSERT INTO conversation_title_search(conversation_title_search) VALUES ('rebuild');

CREATE VIEW library_search_content AS
  SELECT rowid, cove_search_text(CAST(NULLIF(title,'') AS BLOB)) AS title,
    cove_search_text(CAST(NULLIF(body,'') AS BLOB)) AS body
  FROM chat_library WHERE paused=0;
CREATE VIRTUAL TABLE library_search USING fts5(
  title, body, content='library_search_content', content_rowid='rowid', tokenize='trigram case_sensitive 1'
);
CREATE TRIGGER library_search_insert AFTER INSERT ON chat_library BEGIN
  INSERT INTO library_search(rowid,title,body)
    SELECT rowid,title,body FROM library_search_content WHERE rowid=new.rowid;
END;
CREATE TRIGGER library_search_delete AFTER DELETE ON chat_library WHEN old.paused=0 BEGIN
  INSERT INTO library_search(library_search,rowid,title,body)
    VALUES('delete',old.rowid,cove_search_text(CAST(NULLIF(old.title,'') AS BLOB)),
      cove_search_text(CAST(NULLIF(old.body,'') AS BLOB)));
END;
CREATE TRIGGER library_search_update AFTER UPDATE OF title,body,paused ON chat_library BEGIN
  INSERT INTO library_search(library_search,rowid,title,body)
    SELECT 'delete',old.rowid,cove_search_text(CAST(NULLIF(old.title,'') AS BLOB)),
      cove_search_text(CAST(NULLIF(old.body,'') AS BLOB)) WHERE old.paused=0;
  INSERT INTO library_search(rowid,title,body)
    SELECT rowid,title,body FROM library_search_content WHERE rowid=new.rowid;
END;
INSERT INTO library_search(library_search) VALUES ('rebuild');
PRAGMA user_version=39;`
