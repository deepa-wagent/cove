# Add optional approximate retrieval and reuse document embeddings

This extends [local retrieval](0048-add-managed-local-inference-and-document-retrieval.md),
[model selection](0081-add-offline-file-processing-and-multilingual-retrieval.md)
and [hybrid search](0133-add-local-hybrid-document-search.md). The default
stays exact. The new option applies to the personal document library and
selected Project materials marked **Search when needed**.

## Index updates

Reindexing reuses normalized 512-dimensional embeddings for identical passage
text only within the same source, store, model hash and chunking version.
New ordinals and citations always come from the new extraction. Embed each
distinct missing text once in batches of up to 16. Local storage upserts
changed chunks and removes obsolete rows in the snapshot transaction.
Projects retain their existing single JSON index per source. A changed file
with a different source ID starts a separate index.

Project searches validate the complete query and selection before indexing.
Search rejects invalid vector lengths and norms during scoring. When this
happens the document picker offers **Index again** for the selected files.
Reindexing recomputes the damaged rows and can still reuse valid ones.

Schema 41 adds disposable graph tables, initially empty. Existing FP32
vectors remain readable. A graph is local to one document or Project
source. Foreign keys and triggers discard graphs when vectors are replaced,
indexes are cleared or sources disappear. Graph writes and subsequent
candidate reads check the index timestamp, model, version and owner. Only
an approximate query builds a missing graph. A changed graph is rebuilt
as a unit on demand.

## Selection and precision

A request with `mode` set to `approximate` uses exact scans through 96
passages per document, the minimum Rust search beam. A larger document
uses a deterministic hierarchical navigable small world graph with up to
12 neighbors per upper layer and 24 at the base. Each vector is quantized
symmetrically by its maximum absolute coordinate to signed INT8. The
worker returns 32 candidate ordinals per document, or 64 above 256 rows.
Go reads the shortlisted original vectors and computes the similarity,
cutoff, optional model rerank and section selection with existing rules.
Approximation can omit a relevant passage. Hybrid ranking still examines
all eligible passages to preserve lexical matches. No search reads the
original file bytes until review requires them.

Results report `applied_mode` as `approximate` when any document used a
graph. An incompatible or damaged graph gets one rebuild attempt. Worker
or cache failure falls back to a full scan for the affected document and
sets `approximate_unavailable`. Cancellation stops the operation. A missing
model or mismatched source still requires indexing.

## Process and tradeoffs

The bundled Rust worker builds one graph from at most 1,024 little-endian
FP32 rows over private pipes. The versioned graph includes a checksum and
is bounded to 1 MiB. Search frames contain row count, candidate count, query
vector and graph. The reply contains only ordinals. Stream frames have a
little-endian 32-bit byte length. Both sides bound sizes and validate
positions. The service serializes calls and reuses the process for bursts,
closing it after 15 idle seconds, on a bad frame or timeout, or at shutdown.
Each frame is independent and the worker retains no query or graph cache.

The graph adds storage alongside the original vectors. Cold construction
and process startup can cost more than a small scan. Benchmark repeated
queries separately from model inference and compare recall against exact
ranking before changing thresholds or defaults.
