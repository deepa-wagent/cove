# Save reviewed recordings for Studio search

This extends [Studio search](0134-index-studio-search.md) and changes the
foreground-only retention rule in [offline file processing](0081-add-offline-file-processing-and-multilingual-retrieval.md)
and [reviewed tools](0110-compose-reviewed-local-tools.md) for one explicit
save action. It leaves speech playback, chat prompts and Mini App permissions
and APIs unchanged.

## Review and storage

In the standalone Find speech tool, the user includes a transcript, reviews
the result and chooses **Save recording and transcript**. Running a tool,
adding text to a draft and sharing a result do not save a recording. There
is no automatic import of past audio.

Schema 40 starts empty. Persistence stores an immutable personal copy of
the selected audio, its filename and transcript intervals in SQLite. Managed
speech intervals keep their timings. The browser groups system word timings
into short passages using pauses, punctuation, an eight-second span and a
200 UTF-16 code unit limit when joining words. It preserves the recognizer's
spaces. Silence and empty passages do not become search hits.

The library holds at most 32 files of up to 16 MiB each. The foreground
processor handles decoding and the five-minute input limit. Storage checks
the extension and container signature, plus 1 to 6,000 ordered, nonoverlapping
intervals in the first 300 seconds and at most 120,000 transcript characters.
These checks cannot establish whether a transcript describes the audio.

## Search and deletion

An external-content FTS5 index covers timed passages, with the filename
indexed once alongside the first passage. Studio adds up to 64 candidates to
the existing four groups, raising the protocol v2 limit to 320. Chat rechecks
each recording and interval after ranking. A recording may match more than
once. Search results include the zero-based segment index and start and end
times in seconds. They contain no audio bytes. Personal recordings are
available across projects and independent of the active or archived chat view.

The Audio filter also lists recordings without a query. Opening a result
fetches the recording through the authenticated Local Service and seeks
without autoplay. The timeline owns the media URL until it closes. Codec
support depends on the browser. The user can still read or delete the
transcript if playback is unavailable.

Deleting a recording or clearing chat data removes the saved copy, its
intervals and FTS entries together. Deleting a conversation does not remove
a personal recording. Existing backups and separately copied text remain.
