# Remember cloud answer approval by speech provider

Accepted on 2026-12-29.

## Context

Readers who use one cloud voice across many answers have to confirm the same
destination on every click. The choice to send text and incur possible charges
should remain explicit and reversible.

## Decision

This supersedes the per-reading confirmation requirement in
[ADR 0127](0127-offer-opt-in-cloud-speech.md) for desktop answers and selections.

- Ask by default. A user can check **Don't ask again** and confirm the named
  destination, or change the provider's prompt setting in Settings > Speech.
  Cancelling the dialog leaves the preference unchanged.
- Store the optional `skip_answer_confirmation` flag in the provider's existing
  speech profile. Missing or false means ask. No database migration is needed.
- Chat enforces local-only restrictions first. The speech manager checks the
  current destination under its settings lock. Only a confirmed answer request
  naming that destination can remember approval during playback initiation.
  A stale confirmation cannot approve a different provider.
- Debate still requires confirmation each time read aloud is enabled. Preview
  keeps its explicit destination. Mini Apps, phones and extensions stay local.

## Consequences

Approval applies across chats and restarts on this Mac for that provider.
The reader still starts each reading. The provider may charge for each request.
Restoring the prompt affects future readings and cannot retract text already sent.
