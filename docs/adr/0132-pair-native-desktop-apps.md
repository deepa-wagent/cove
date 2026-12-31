# Pair native desktop apps for local text generation

A standalone Mac app can use Cove's managed models while Cove is running.
It needs neither an installed Mini App nor a Chat Surface. Existing browser,
Mini App, Launcher, phone and Chrome credentials retain their current scope.

## Authorization

Settings > General > Desktop apps uses the authenticated Browser Session
and normal CSRF checks to issue, list and revoke named connections. A name
helps the user find a connection. It does not authenticate the app binary.
Give the code only to a trusted app. The first holder can redeem it once
within five minutes. Each grant lasts up to twelve hours, expires on Local
Service restart and supports one active request at a time. At most eight
connections can be active or awaiting pairing at once. Time asleep counts
toward every deadline. On wake, Cove checks the displayed expiry before
accepting work or sending more output, and cancels expired work even when
the client is still uploading or the model has not produced a response.

The code carries a version, the current IPv4 loopback listener port and a
random secret. The native client uses only that port on 127.0.0.1 and
rejects redirects. The service keeps only digests in memory. Local processes
able to read a code or bearer token can exercise its rights. Avoid logging
or persisting either value. A desktop grant has no access to conversations,
the workspace prompt, Provider Keys, Mini App storage, files or cloud models.

## Transport

Native clients use the loopback HTTP prefix `/api/desktop/v1/` with
`X-Cove-Desktop: 1` and no browser origin. Browser requests are rejected.
For requests with bodies, send JSON. Split `cove1.<port>.<secret>` and send only the secret
as `code` to `POST pair`. Use the returned `token` as a bearer credential.

New clients include `X-Cove-Pair-Confirmation: 1` on `POST pair`. A reply with
`confirm: true` consumes the code and reserves the slot for 30 seconds. The
provisional bearer only authorizes an empty `POST confirm` or
`DELETE connection`. During this reservation, Settings lists the connection
as pending with `awaiting_confirmation` set to true and hides the consumed code.
Confirmation returns 204, starts the 12-hour grant and
is idempotent without extending it. Abandoned reservations expire. Clients
that cancel after receiving a bearer should revoke it. Without the header,
or when the response omits the flag on a legacy host, pairing activates the
grant immediately as in the original v1 exchange.

- `GET models` lists installed, runtime-ready chat models in `models`.
- `POST generate` accepts an explicit `model_id` and a `prompt` of up to
  12,000 Unicode code points. Each NDJSON `delta` event appends `text`,
  first clearing the previous output when `reset` is true. Only `done`
  confirms success. An `error` or early EOF leaves the result incomplete.
- Cancel by closing the stream. `DELETE connection` revokes the caller's grant.
  Revocation and expiry cancel in-flight inference. Before streaming, they
  return HTTP 401. After headers, a writable stream receives a terminal
  `error` with code `disconnected`. Clients invalidate the grant on either
  signal. EOF alone is inconclusive.

Chat uses a transient local exchange under the [shared model scheduler](0126-scope-model-execution-to-shared-resources.md).
The request supplies the entire prompt. It leaves chat history and active
model selection unchanged. No database migration is required.

## Optional local tools

Settings can grant any subset of `ocr`, `transcribe`, `image` and `search`
at issuance. All four default to off. New permissions require a new
connection. The original desktop code remains compatible with text-only
clients. A grant is bound to a single token and has one shared active
operation slot across text and tools.

`GET tools` returns the granted `capabilities` and ready `models`. Each entry
lists its `id`, `name` and `capability`. A granted tool can have no installed
model. All tool requests use the same headers as generation. Unapproved
operations return 403 before media decoding. A model from the wrong family
or one that is no longer ready returns 422, including when removal interrupts
a queued request. If Cove cannot read the model inventory, it returns 503.
Other worker failures return 502 without paths or worker diagnostics.

File operations receive `model_id`, a basename in `name` and caller-supplied
bytes in `data_base64`. The Swift client sends just a format hint such as
`input.pdf`. The desktop API cannot request a path, a library ID or a URL.

- `POST ocr` reads one PNG, JPEG or PDF of up to 4 MiB and returns up to
  60,000 recognized characters in `text`. Images must have at most 8,192 pixels
  on each side and 16,777,216 pixels in total. PDFs may have up to 50 pages.
- `POST transcribe` accepts one `.wav`, `.m4a`, `.mp3`, `.aac`, `.aiff`, `.caf`
  or `.flac` file of up to 16 MiB and five minutes. Set `language` to `en`,
  `zh` or `ja`, or leave it empty for automatic detection. The response
  contains up to 60,000 characters in `text`.
- `POST image` takes `model_id` and a `prompt` of up to 1,000 characters
  and returns `png_base64`.
- `POST search` also takes a `query` of up to 400 characters. It searches one
  text, Markdown or text-based PDF file of up to 4 MiB. The parser accepts
  up to 60,000 extracted characters, with at most 4,000 lines for text and
  Markdown or 50 pages for PDFs. Search returns up to five ranked chunks,
  including separate matches within a single page or paragraph. The embedding
  index exists in memory for that request only. Each item in `matches` includes
  `text`, `score` and an optional unambiguous PDF `page`.

Local app storage belongs to the native caller under its Application Support
directory. Revoking a connection does not erase that data. The native app
can separately offer the [existing Quick Panel draft handoff](0087-extend-native-macos-workflows.md).
The user chooses the text to transfer and reviews it in Cove before sending.
Neither operation adds privileges to the desktop API.
