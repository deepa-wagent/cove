package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
)

// Graphs are disposable. They are attached to a single set of vectors and
// become unreachable in the same transaction that changes those vectors.
const searchGraphMigration = `
CREATE TABLE local_search_graphs(
 document_id TEXT PRIMARY KEY REFERENCES local_documents(id) ON DELETE CASCADE,
 graph BLOB NOT NULL CHECK(length(graph) BETWEEN 1 AND 1048576)
);
CREATE TABLE project_search_graphs(
 source_id TEXT PRIMARY KEY REFERENCES project_source_indexes(source_id) ON DELETE CASCADE,
 graph BLOB NOT NULL CHECK(length(graph) BETWEEN 1 AND 1048576)
);
CREATE TRIGGER local_graph_model AFTER UPDATE OF model_hash,index_version ON local_documents
 WHEN new.model_hash<>old.model_hash OR new.index_version<>old.index_version BEGIN
 DELETE FROM local_search_graphs WHERE document_id=old.id;
END;
CREATE TRIGGER local_graph_insert AFTER INSERT ON local_document_chunks BEGIN
 DELETE FROM local_search_graphs WHERE document_id=new.document_id;
END;
CREATE TRIGGER local_graph_update AFTER UPDATE OF ordinal,vector ON local_document_chunks
 WHEN new.vector<>old.vector OR new.ordinal<>old.ordinal BEGIN
 DELETE FROM local_search_graphs WHERE document_id=old.document_id;
END;
CREATE TRIGGER local_graph_delete AFTER DELETE ON local_document_chunks BEGIN
 DELETE FROM local_search_graphs WHERE document_id=old.document_id;
END;
CREATE TRIGGER project_graph_update AFTER UPDATE ON project_source_indexes
 WHEN new.model_hash<>old.model_hash OR new.index_version<>old.index_version OR new.chunks<>old.chunks BEGIN
 DELETE FROM project_search_graphs WHERE source_id=old.source_id;
END;
PRAGMA user_version=41;`

type VectorIndex struct {
	ID, Model, Version, Stamp string
	Count                     int
	Graph                     []byte
}

// A worker receives positions within one document, never a cross-scope
// index. Match the original generation on writes and on exact refinement.
type VectorStore interface {
	VectorIndex(context.Context, string, string, string) (VectorIndex, error)
	SaveVectorGraph(context.Context, VectorIndex) error
	VectorCandidates(context.Context, VectorIndex, []int) ([]LocalChunk, error)
}

func (s *SQLiteStore) VectorIndex(ctx context.Context, id, model, version string) (VectorIndex, error) {
	v := VectorIndex{ID: id, Model: model, Version: version}
	err := s.db.QueryRowContext(ctx, `SELECT d.indexed_at,
 (SELECT count(*) FROM local_document_chunks c WHERE c.document_id=d.id),g.graph
 FROM local_documents d LEFT JOIN local_search_graphs g ON g.document_id=d.id
 WHERE d.id=? AND d.model_hash=? AND d.index_version=?`, id, model, version).Scan(&v.Stamp, &v.Count, &v.Graph)
	return v, err
}

func (p *ProjectLibrary) VectorIndex(ctx context.Context, id, model, version string) (VectorIndex, error) {
	v := VectorIndex{ID: id, Model: model, Version: version}
	err := p.store.db.QueryRowContext(ctx, `SELECT i.indexed_at,json_array_length(i.chunks),g.graph
 FROM project_source_indexes i JOIN project_sources s ON s.id=i.source_id
 LEFT JOIN project_search_graphs g ON g.source_id=i.source_id
 WHERE s.project_id=? AND json_extract(s.snapshot,'$.id')=? AND s.usage='search'
 AND i.model_hash=? AND i.index_version=?`, p.id, id, model, version).Scan(&v.Stamp, &v.Count, &v.Graph)
	return v, err
}

func graphWrite(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *SQLiteStore) SaveVectorGraph(ctx context.Context, v VectorIndex) error {
	return graphWrite(s.db.ExecContext(ctx, `INSERT INTO local_search_graphs(document_id,graph)
 SELECT id,? FROM local_documents WHERE id=? AND model_hash=? AND index_version=? AND indexed_at=?
 ON CONFLICT(document_id) DO UPDATE SET graph=excluded.graph`, v.Graph, v.ID, v.Model, v.Version, v.Stamp))
}

func (p *ProjectLibrary) SaveVectorGraph(ctx context.Context, v VectorIndex) error {
	return graphWrite(p.store.db.ExecContext(ctx, `INSERT INTO project_search_graphs(source_id,graph)
 SELECT i.source_id,? FROM project_source_indexes i JOIN project_sources s ON s.id=i.source_id
 WHERE s.project_id=? AND json_extract(s.snapshot,'$.id')=? AND s.usage='search'
 AND i.model_hash=? AND i.index_version=? AND i.indexed_at=?
 ON CONFLICT(source_id) DO UPDATE SET graph=excluded.graph`, v.Graph, p.id, v.ID, v.Model, v.Version, v.Stamp))
}

func (s *SQLiteStore) VectorCandidates(ctx context.Context, v VectorIndex, positions []int) ([]LocalChunk, error) {
	keys, err := json.Marshal(positions)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT c.ordinal,c.sections,c.text,c.vector FROM local_documents d
 JOIN local_document_chunks c ON c.document_id=d.id
 WHERE d.id=? AND d.model_hash=? AND d.index_version=? AND d.indexed_at=?
 AND c.ordinal IN (SELECT value FROM json_each(?)) ORDER BY c.ordinal`, v.ID, v.Model, v.Version, v.Stamp, string(keys))
	if err != nil {
		return nil, err
	}
	return readLocalChunkRows(rows, v.ID)
}

func (p *ProjectLibrary) VectorCandidates(ctx context.Context, v VectorIndex, positions []int) ([]LocalChunk, error) {
	keys, err := json.Marshal(positions)
	if err != nil {
		return nil, err
	}
	rows, err := p.store.db.QueryContext(ctx, `SELECT c.value FROM project_source_indexes i
 JOIN project_sources s ON s.id=i.source_id JOIN json_each(i.chunks) c
 WHERE s.project_id=? AND json_extract(s.snapshot,'$.id')=? AND s.usage='search'
 AND i.model_hash=? AND i.index_version=? AND i.indexed_at=?
 AND c.key IN (SELECT value FROM json_each(?)) ORDER BY c.key`, p.id, v.ID, v.Model, v.Version, v.Stamp, string(keys))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var chunks []LocalChunk
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var chunk LocalChunk
		if err := json.Unmarshal([]byte(raw), &chunk); err != nil {
			return nil, err
		}
		chunks = append(chunks, chunk)
	}
	return chunks, rows.Err()
}
