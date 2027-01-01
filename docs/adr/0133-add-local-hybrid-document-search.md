# Add opt-in hybrid ranking for document search

This extends [local retrieval](0048-add-managed-local-inference-and-document-retrieval.md),
[search review](0062-improve-pdf-extraction-and-local-search-review.md) and
[optional reranking](0110-compose-reviewed-local-tools.md).

## Scope and order

The existing local document search route accepts an optional `mode` of
`semantic` or `hybrid`. Omission preserves semantic ranking and the existing
response shape for callers including Mini Apps. The dialog opens in semantic
mode. Library and Project searches use the same retrieval service with their
own scoped stores. No new source type, background index or migration is required.

1. Under the existing retrieval lease, check the selected documents and model,
   compute semantic similarity, and apply the user's minimum. This applies even
   to identifier matches. All eligible chunks participate in hybrid ranking.
2. For hybrid queries, combine lexical BM25 and semantic ranks using reciprocal
   rank fusion with one-based ranks and a constant of 60. Only passages with
   matching terms receive a lexical contribution. For a standalone identifier
   or amount, prioritize whole-token matches. Break ties by semantic order.
3. If requested, run the existing model reranker over the first 20 candidates.
   This can change the order of exact matches. Deduplicate by original section
   and keep at most five results. The score remains the embedding similarity.
   Review, selection, section resolution and snapshots retain their existing rules.

The Rust analyzer lowercases English, preserves internal apostrophes, handles
codes and decimal amounts, and folds full-width ASCII and half-width katakana.
It indexes no normalized text on disk. It matches overlapping pairs within
Han, hiragana and katakana runs, with individual characters for short terms.
On macOS the Core Foundation word tokenizer supplies additional Chinese and
Japanese query words longer than two characters. The worker looks for these
words in normalized passages. Word boundaries can vary with the system
dictionary. Portable builds keep the character and word rules. The search
language is independent of the interface language.

## Process and fallback

The Local Service starts its sibling `cove-search` once per nonempty hybrid
candidate set. It sends one bounded JSON request on stdin containing protocol
version 1, the query and the text array in semantic order. Only request-local
positions come back. The adapter validates the version, complete permutation,
and membership of exact matches in the lexical set. It discards stderr and
limits input to 2 MiB, output to 96 KiB and execution to two seconds. The
worker does not open the database, write an index, listen on a port or receive
credentials. Process separation alone does not provide an OS sandbox.

An unavailable worker or invalid reply preserves semantic order and sets
`hybrid_unavailable` with `applied_mode: "semantic"`. Successful hybrid results
report `applied_mode: "hybrid"` and per-hit `matched_by` evidence. A failed
model rerank retains the preceding order and reports `rerank_unavailable`.
Canceling the parent request stops the search without retry or fallback.
