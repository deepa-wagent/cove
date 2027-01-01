# Index Studio search across saved chats, memories and canvases

This extends [history search](0031-index-local-history-substring-search.md),
[Studio](0105-save-canvas-versions-and-explicit-memories.md),
[shared memories](0112-review-local-tasks-and-share-memory.md) and
[document ranking](0133-add-local-hybrid-document-search.md). It replaces
Studio's chat-only query path. The sidebar and document search keep their
existing contracts.

## Storage and scope

Schema 39 adds external-content SQLite FTS5 trigram indexes for conversation
titles and current library titles and bodies. It reuses the saved message
index. Migration backfills both new indexes in the upgrade transaction.
Insert, update, pause, resume and delete triggers maintain them with the
originals. This keeps persistence in charge of storage, including protected
data directories and [backups](0118-back-up-and-restore-local-work.md).
A return to schema 38 requires a compatible pre-upgrade backup.

Studio searches saved user and assistant messages and titles across projects
with the chosen active or archived filter. The library scope is personal
plus the current project. Only the latest saved canvas and active shared
memories qualify. Chat-only memories, earlier canvas versions, reasoning,
Temporary chat, unsent drafts and attachment contents are outside this
search. Studio excludes [leading tagged reasoning](0033-separate-provider-reasoning-from-answer-text.md)
from assistant matches before applying the candidate limit, as well as from
previews and copied answers. The saved message and sidebar index retain
the original text. Clearing history removes the chat entries and preserves
independent library items. Project deletion removes its library entries.

## Search and navigation

The Chat Surface debounces requests to the authenticated, CSRF-checked
`POST /api/studio/search` route. Search text stays out of URLs. Chat limits
the query to 256 characters and the operation to three seconds. No embedding
model, Provider access or automatic prompt insertion is involved.

1. The local Rust worker receives the query over a private pipe. With protocol
   version 2 and an empty passage list it proposes up to eight literal terms
   in English, Chinese or Japanese. When space permits, these include
   alternate apostrophe and character-width spellings for the original-text
   index. At most two expansions require short
   substring scans. The original phrase is always included by the host.
2. Persistence reads one scoped snapshot. It quotes FTS phrases, verifies
   literal text against originals and scans short or NUL-containing terms.
   It takes up to 64 candidates each from matching messages, conversation
   titles, memories and canvases. Chat turns compete across conversations
   before taking further turns from the same conversation. This bounded
   shortlist can omit some matches for broad queries.
3. The worker ranks bounded passages by BM25 and returns only request-local
   positions and exact identifier evidence. Chat prefers exact identifiers,
   then literal phrases, then individual keywords. It rechecks scope, presence
   and revisions after ranking, deduplicates chats, prefers a matching turn
   over a title at the same tier and returns at most 50 hits per kind.
   A failed worker leaves verified literal results with a visible notice.
   Cancelled searches stop without retry.
4. Selecting a chat uses the existing draft and navigation guards. Selecting
   a memory or canvas opens the saved item for review. Project shortcuts,
   actions and the Saved highlight filter stay in the browser. Closing the
   panel releases its query cache.

## Full-page review

The sidebar opens the same authenticated shell at `/search`. Studio and
document dialogs can also expand into that workspace. The page keeps the
chat mounted and inert, preserves its draft and shares the Studio query
and cancellation logic. Neither query text nor document IDs enter browser
history. The preview verifies the chat or library scope and revision before
showing current text. Recordings load only on selection. A narrow window
shows the selected preview in place of the list.

Document and Project tabs use the existing explicit document selection,
model, cutoff and source preparation controls. The All filter searches
Studio sources including [saved audio](0135-save-searchable-audio.md).
No document index is queried implicitly. Native desktop clients keep their
[request-local search](0132-pair-native-desktop-apps.md) over caller-supplied
bytes, including separate matches within the same source section.
