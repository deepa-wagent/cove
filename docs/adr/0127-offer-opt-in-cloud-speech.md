# Offer opt-in cloud speech for desktop reading

Accepted on 2026-12-28.

## Context

Some readers want a hosted voice or a specific account voice without installing
a speech model. Chat model selection and speech preferences have different
credentials, privacy boundaries and lifetimes.

## Decision

Extend [ADR 0055](0055-add-managed-local-speech-and-answer-reading.md) and
[ADR 0056](0056-read-debate-turns-with-local-speech.md). This supersedes their
local-only destination for desktop answer and Debate reading. All existing
installations and new profiles start on this Mac.

- Settings has a dedicated Speech tab. Store the selected destination and
  per-provider model, voice, speed and language overrides in the existing
  speech settings JSON. Missing or empty `provider` means local. No schema
  migration is needed. Put keys in separate `cove-speech/<id>` Secret Store
  accounts. Connection tests fetch capabilities or voices without synthesizing.
- Chat resolves saved bodies and enforces local-only Batch and Project restrictions.
  Without a matching explicit provider, a cloud reading returns a confirmation
  requirement or a stale selection error before any provider request. The browser
  asks for each answer or selection and once per Debate read-aloud activation.
  Preview names its provider and carries a separate unsaved profile. Mini Apps,
  phone and extension readings retain their local-only behavior.
- The speech manager owns the adapters. ElevenLabs and Fish Audio supply mono
  PCM. AnyToSpeech uses its fixed MCP endpoint and advertises its synthesis and
  job lookup parameters. Restrict calls to these operations. Accept inline audio
  or same-origin HTTPS artifacts and decode MP3 through the macOS system decoder.
  Reject incompatible schemas and redirects. Keep transport errors, keys,
  remote response bodies and signed URLs out of user diagnostics.
- Reuse bounded, session-owned WAV playback and export. Never retry synthesis
  automatically or fall back to another provider. Cancel in-flight work on
  key rotation or removal and when switching destinations. An accepted call
  may still incur charges even after cancellation.

## Consequences

Only explicit key tests, voice refreshes and cloud reads contact a speech
provider. Provider access, quotas, voice availability and retention policies
apply independently of the chat model. The user can return to local reading
while retaining cloud voice preferences. See [Speech](../local-speech.md).
