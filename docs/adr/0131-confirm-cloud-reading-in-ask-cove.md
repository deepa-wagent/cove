# Confirm cloud reading in Ask Cove

Accepted on 2026-12-29.

## Context

A reader may want the same voice for a web selection, article, PDF or answer
in Chrome and on the Mac. A page can change its contents and cannot authorize
a charge or select the destination for a reading.

## Decision

Supersede the local-only extension rule in [ADR 0127](0127-offer-opt-in-cloud-speech.md)
and [ADR 0129](0129-remember-cloud-answer-approval.md) for readings explicitly
approved in the paired Ask Cove panel. Other callers keep their existing rules.

- Keep `POST speech` local, including the toolbar speaker. The toolbar's
  **Cove voices** action can stage a window-scoped selection in the panel.
  Pages receive no credentials or cloud controls.
- Require a live extension grant. `GET speech/options` lists configured providers,
  saved voice IDs, supported models, speed limits and a configuration revision.
  Only the Local Service accesses the Secret Store or contacts a provider.
- Each cloud reading needs a panel confirmation for the remaining text snapshot,
  destination and voice controls. Each bounded `POST speech/cloud` names the
  explicit destination and revision. The service checks them under the speech
  settings lock. No desktop approval, automatic reading or chat history access
  is implied. Browser overrides do not modify the Mac profile.
- Protect an approved passage from other readings and unrelated settings
  saves. Changing the default destination or replacing or removing the
  selected key cancels synthesis. Include the panel's saved voice choices
  in its revision so removing a preset invalidates stale selections.
- Chat scopes each request to the paired conversation and cancels the work on
  disconnect. Batch sentences from the start because the panel waits for
  the complete WAV and playback rate. Retain audio in the player
  only for the current passage. Never switch providers on failure or replay
  paid requests automatically.

## Consequences

Older clients and services keep local playback. Browser chat generation stays
on the Mac. Confirmed text leaves the Mac only for the selected speech service.
A stop cannot retract a passage already submitted. A synthesis retry asks again.
