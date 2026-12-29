# Scope model execution to shared resources

Accepted on 2026-12-28.

## Context

A service-wide busy check made an App request, a browser waiting for verification
or a Debate between turns prevent unrelated conversations from starting. These
operations have separate owners. The Mac's managed inference workers do share a
memory budget and a resident model.

## Decision

Keep one Go Local Service. Chat owns Generation creation, retries, event delivery,
cancellation and settlement. The API routes sidebar pages and archive cleanup through Chat
as required by [ADR 0012](0012-make-chat-the-local-service-application-facade.md). Persistence
owns pagination and ordering.

Check request identity before rejecting a conflicting turn. Resolve provider
catalogs outside the admission lock, then recheck ownership and authorization
before recording and registering work. Release the lock before inference.

- Each Conversation can have one active Batch, including its retries and browser
  Generations. Comparison Targets still run concurrently. An edited branch owns
  its workers under its new Conversation ID. Project changes check affected
  conversations. A phone lease still protects its own thread.
- Only one Debate can run or finish pausing, as required by its persisted state.
  A pending browser receipt must be reconciled before another Debate starts.
  Neither condition reserves ordinary Chat or App execution.
- Each installed App instance owns its running task or unsaved result. Scope
  claims, grant revocation, cancellation and save retries to that owner. Separate
  instances can work at the same time. A transient local tool owns its request.
- Only desktop work that uses the Active Model Set locks that preference.
  The Launcher can still observe aggregate activity for maintenance.

The Model Execution scheduler in `internal/modelexec` owns one lease per managed
local runtime. Cloud, externally hosted and browser-verified requests bypass
that lease. Managed local calls wait with their own cancellation and timeout.
Streaming holds the lease through close and worker cleanup. Speculative work
skips a busy runtime. Shutdown stops new leases and drains the current owner.
Model removal reserves the selected artifact under the admission lock, then
waits for the runtime outside the lock. This also protects queued work.

## Compatibility

This supersedes the global admission rules in
[ADR 0014](0014-model-submissions-as-generation-batches.md),
[ADR 0022](0022-bound-browser-generation-lifetimes.md),
[ADR 0037](0037-add-service-owned-continuous-debate-sessions.md),
[ADR 0038](0038-support-browser-verified-nearai-debate-turns.md) and
[ADR 0073](0073-host-declarative-mini-apps-on-the-mac.md). It narrows the model
removal lock in [ADR 0050](0050-serialize-local-model-and-document-lifecycle-changes.md)
and preserves the resident worker limit in
[ADR 0058](0058-improve-local-capability-feedback-and-recovery.md).

No schema migration, new process or new HTTP endpoint is required. Existing
browser claims, phone permissions, model destinations and request deadlines
remain in force. Waiting for the local lease counts toward the request deadline.
