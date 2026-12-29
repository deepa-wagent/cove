# Stream and reuse desktop speech

Accepted on 2026-12-29.

## Context

Clicking Read aloud twice can send the same text to a paid service twice.
Long responses delay initial playback. Readers also need to distinguish
speakers, resume a passage and follow a new answer as it arrives.

## Decision

Extend [ADR 0055](0055-add-managed-local-speech-and-answer-reading.md),
[ADR 0056](0056-read-debate-turns-with-local-speech.md) and
[ADR 0127](0127-offer-opt-in-cloud-speech.md). Supersede their restrictions on
navigation, temporary audio lifetime, voice assignment and WAV-only export.
Extend [ADR 0129](0129-remember-cloud-answer-approval.md) with a separate,
default-off choice for automatic reading.

- Manual cloud approval never grants automatic playback. Switching keys or
  removing one revokes provider approvals, advances a local revision and
  evicts associated reusable audio. Stale drafts cannot reinstate old grants.
  Presets carry only voice settings. They cannot switch providers.
- Chat resolves a Generation under the data-change lock. For a live single
  answer it references the immutable public prefix already built for the
  current attempt. The browser identifies ranges by Unicode code point.
  Speech projects complete prefixes under its preference lock. Requests
  cannot supply automatic text, reasoning, tool results or unverified bodies.
  Web research and private verification wait for completion. Local-only
  turns and Projects never inherit a cloud voice. Debate retains its own
  activation and queue, with optional per-seat presets in the open view.
- Speech groups sentences by voice and emits bounded chunks. Fish Audio and
  ElevenLabs deliver PCM incrementally. AnyToSpeech returns complete passages.
  Cache only complete passages in process memory for the same owner, source
  conversation, destination, revision, resolved settings and text digest.
  Limit reuse to 128 entries, 32 MiB and 30 minutes idle. Stop removes the
  job's accessible files. Deletion and shutdown invalidate reusable audio.
- The player uses local buffers for seeking, replay, volume and speed.
  It estimates sentence times within each passage. Users can keep an answer
  playing while navigating. MP3 encoding runs in a browser worker. M4A uses
  the system encoder on canonical mono PCM. All export paths stay local.
- Persist preferences in the existing SQLite settings JSON. Usage totals
  count attempted synthesis passages, characters and cache hits during this
  service run. They contain no text or account identifiers.

## Consequences

Earlier audio can mean more billable requests. An interruption may leave
partial audio already submitted. Streaming playback cannot retract it.
A changed voice, changed text grouping or evicted cache entry may require new
synthesis. See [Speech](../local-speech.md) for the controls and limits.
