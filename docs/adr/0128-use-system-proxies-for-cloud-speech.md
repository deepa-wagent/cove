# Use system proxies for cloud speech

Accepted on 2026-12-29.

## Context

A Finder-launched Local Service may lack the proxy environment variables that
make Fish Audio reachable from a terminal. macOS can return a PAC URL followed
by separate HTTPS and SOCKS proxies for the same destination.

## Decision

Extend [cloud speech](0127-offer-opt-in-cloud-speech.md) with system routing for
key checks, voice discovery, synthesis and audio retrieval. Resolve only the
provider origin with CFNetwork. Keep text, credentials, voice IDs and signed
paths out of proxy discovery. Use the environment when the system has no proxy
configuration. Preserve fixed HTTPS origins and reject redirects.

If the top-level PAC lookup fails, cloud speech may use explicit proxies that
macOS also returned for the same destination. Exclude direct connections in
this case. Fail if no usable proxy remains. Never replay synthesis requests.
[Download routing](0060-configure-model-download-proxies-in-settings.md)
keeps its existing strict PAC behavior. Its manual proxy preference does not
select a proxy for cloud speech.

## Consequences

Fish Audio key setup checks only the current key's synthesis scope. Voice
discovery is a separate request. A private voice model ID can be entered
without catalog access. The speech engine goes in the model header and the
voice model ID goes in the reference_id field. Preferences retain their
existing meaning and add optional latency without a database migration.
