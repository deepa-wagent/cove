# Speech

Open **Settings > Speech**. The active badge shows the saved destination. Selecting a different card lets you configure and preview it before saving. **On this Mac** is the default.

## Cloud voices

| Provider | Key and permissions | Voice and speed |
| --- | --- | --- |
| [ElevenLabs](https://elevenlabs.io/docs/overview/models) | API key with Voices read and Text to Speech access | Choose an account voice or enter a voice ID. Speed ranges from 0.7× to 1.2×. |
| [AnyToSpeech](https://anytospeech.com/integrations) | Integration key with `tts:write` and `jobs:read` access | Choose a voice or enter an ID. AnyToSpeech selects the model. Playback speed ranges from 0.5× to 2×. |
| [Fish Audio](https://docs.fish.audio/features/text-to-speech) | API key with `tts:write`. Add `models:read` to browse voices. | Enter a voice model ID or leave it blank. Speed ranges from 0.5× to 2× on paid models. |

1. Choose a provider. You can edit voice settings before connecting. **Test & save key** checks access without synthesizing text. Fish Audio checks the key separately from loading voices. A successful test stores the key in Keychain immediately. **Discard changes** only resets preferences.
2. With a saved key, use **Test & load voices** to refresh the list. Search by name, language or ID. ElevenLabs and Fish Audio show up to 100 voices. Use a manual ID for another accessible voice. Expand **Voices by language** for optional English, Chinese and Japanese overrides.
3. Preview sends the sample to the named provider and may use paid credits. **Save speech settings** sets the default. Switching back to **On this Mac** keeps saved voice choices. You can replace or remove a provider key separately.

### ElevenLabs

Choose a speech model and enter the voice ID separately. For Flash v2.5 and Multilingual v2, enable **Customize voice settings** to adjust stability, similarity, style exaggeration and speaker boost. Turn it off to use the voice’s own settings. Switching to a model outside this pair clears these overrides. See the [ElevenLabs voice settings guide](https://elevenlabs.io/docs/eleven-creative/playground/text-to-speech).

![ElevenLabs setup with custom voice settings expanded](images/speech-setup-elevenlabs.png)

### AnyToSpeech

Enter the default voice ID or connect to browse voices. The [AnyToSpeech MCP connector](https://anytospeech.com/mcp) receives text and the resolved voice ID. It must advertise compatible synthesis and job lookup tools. Cove accepts inline audio or a download on the same origin. MP3 conversion uses the macOS system decoder. A successful key test does not guarantee that the account can synthesize every voice or format.

For AnyToSpeech and Eleven v3, **Playback speed** sets the initial pace in Cove. Downloads retain the original pace. Changing just this speed can reuse cached audio. Other ElevenLabs models use **Reading speed** during synthesis, so downloads also reflect the selected speed.

![AnyToSpeech setup with automatic model selection, voice ID and playback speed](images/speech-setup-anytospeech.png)

### Fish Audio

- **Speech model** selects the TTS engine. The available models are S3 Pro, S3 Pro Free, S2.1 Pro, S2 Pro and Drama 3.
- **Voice model ID** accepts a Fish Audio voice page URL or the model ID on that page. Cove sends it as `reference_id`. **Test & load voices** can populate this field if the key also has `models:read`. A private voice can be used without browsing the public library.
- **Reading speed** and **Latency** control pacing and the balance between quality and response time. S3 Pro Free uses 1× speed and supports balanced or normal latency. See the [Fish Audio TTS API](https://docs.fish.audio/api-reference/endpoint/openapi-v1/text-to-speech).

### Connections and privacy

Cloud speech uses your macOS system proxy. If the system lists an unavailable automatic proxy script alongside an explicit proxy, Cove can use the explicit proxy. Keep your local proxy app running. Settings > Network controls model downloads and Wikipedia separately.

Cove asks before each cloud reading by default. To skip the prompt for a provider, select **Don't ask again** and confirm **Send**. This applies to answers and selected text you choose to read across chats on this Mac, even after a restart. To restore the prompt, open **Settings > Speech**, select that provider, check **Ask before sending answers** and save.

For Debate, confirm once each time you enable read aloud. Local-only desktop answers, Mini Apps and phone readings use local speech. [Ask Cove for Chrome](chrome-extension.md#reading-aloud) asks before each cloud reading, independently of desktop approvals. A failed synthesis stops the reading until you choose to retry. Accepted provider requests may still be billed after you stop. See [Privacy](privacy.md#speech).

## Local speech

Open Settings > On this Mac > Discover and choose **Speak text**. Download and install a model, then open **Speech settings**. No command line, Python environment, Provider Key, or Hugging Face login is required. The bundled workers currently support Apple Silicon with macOS 13.3 or later.

| Model | Complete download | Language | Preset voices |
| --- | ---: | --- | ---: |
| Mili TTS v0.3.0 | 7.4 MB | Chinese and English | 3 |
| Supertonic 3 | 398.9 MB | Japanese | 10 |
| Kokoro 82M v1.0 | 132.4 MB | English | 28 |
| Kokoro 82M v1.1 | 147.1 MB | Chinese and English | 103 |
| Kitten TTS Nano 0.8 INT8 | 31.2 MB | English | 8 |
| MeloTTS | 167.0 MB | Chinese and English | 1 |
| Pocket TTS 18M | 125.4 MB | English | 3 |

Sizes include the selected compressed package, supporting data, and voice states. Expanded installation and the bundled runtime need additional disk space. The exact URLs, revisions, file lengths, and SHA-256 values are in `services/local-service/internal/speech/models.json`; four packages come from sherpa-onnx's public `tts-models` release, while Pocket comes from Kyutai's pinned public `pocket-tts-without-voice-cloning` repository. Pocket includes Alba, Anna, and Bill Boerst, without voice cloning. Supertonic uses the four original ONNX networks, packed voice presets, a Unicode index, and its Open RAIL-M license. Each model keeps its own license.

Mili TTS reads Mandarin, English, and mixed passages with Suqing (default), Linxi, or Luchuan. Its download includes a shared Q8_0 model, three voice adapters, and the Q4_1 Chinese pronunciation model. The bundled Rust worker uses one CPU thread and applies speed to both playback and WAV export. Automatic mode tries Kokoro, MeloTTS, then Mili for Chinese. Mili is also the last English fallback. Choose Mili explicitly to use it ahead of other installed voices.

If you return to beta 31, it ignores Mili voice settings and presets and uses automatic selection where you chose Mili. Saving speech settings in beta 31 discards those Mili choices. Opening settings alone preserves them.

![Mili TTS in Discover with the 7.4 MB download and install button](images/speech-mili-discover.png)

Automatic mode detects Japanese when a passage contains hiragana or katakana, including text beginning with kanji. Japanese readings use Supertonic 3. Select it manually for kanji-only text, which otherwise uses the Chinese setting. English and Chinese retain independent model overrides. Each model retains its own voice and speed. Melo exposes voice variation; Pocket exposes sampling temperature. Volume, CPU threads, and code inclusion are shared preferences. Use Preview voice to try unsaved voice options; save preferences before reading an answer. Selecting a speech model does not change the chat model.

In SDK 1.4 development hosts, a browser Mini App with speech permission can
request Japanese reading with Supertonic 3, including kanji-only text. Cove
shows the requested text for approval and uses the saved Supertonic 3 voice
and volume. See the [browser App author guide](browser-app-authoring.md).

## Voice presets and usage

Choose a destination and set the voice, model and speed. Under **Voice library**, use **Add preset** to name the current settings. Save speech settings to keep the preset. Search or favorite a preset and use the arrow next to an answer's speaker to switch voices for this window. Recent choices stay in memory for this window. Presets are scoped to a destination and carry no approval.

**Check connection** checks access, latency and routing without synthesizing a sample. A successful result does not guarantee a paid request will succeed. **Speech usage** counts attempted synthesis passages, input characters and cache hits since the service started. Providers determine actual charges. Replacing or removing a key resets that provider's automatic and manual approvals. Open confirmations, queued readings and previews from the previous account expire. Reopen Speech settings and confirm the new account before resuming.

## Reading new answers

**Read new answers automatically** defaults to **Off**. Choose **After each answer finishes** or **While the answer streams**. Check the separate approval box before saving an automatic cloud mode. New text may reach the speech provider before the answer is saved. Model comparisons, restored activity and Mini App turns do not trigger automatic reading. Web research and verified responses wait for completion. The reader can hold text containing links or code until the answer finishes.

Cove detects English, Chinese and Japanese by sentence. Automatic local mode needs an installed voice for each language used. Cloud profiles can set a distinct voice for each language. English abbreviations and short passages without distinctive characters can be ambiguous.

## Playback

The sound icon below each saved assistant answer reads its visible body. Selecting text also offers a reading action. Code is skipped unless enabled; reasoning, citation markers, formatting, images, and link addresses are not read. Missing models open a prompt linking directly to speech models in Discover and preserve the unsent draft. Unsupported language, excessive length, failed downloads, and runtime problems are reported in the interface.

Use the timeline, ten-second skip buttons or the highlighted sentence to navigate. Open the sentence list in the player to jump to another passage. Sentence timing within a synthesized passage is approximate. Use Space to pause or resume, Left and Right to skip ten seconds, and Shift with Left or Right to move between sentences when focus is outside editing controls. Browser support determines which macOS media keys are available. Live speed changes in Web Audio also affect pitch.

![A paused bilingual reading with the current sentence highlighted and playback controls above the composer](images/speech-player.png)

Enable **Continue reading across chats** to keep the current answer playing when you navigate. Starting another reading replaces it. Pause holds playback while synthesis can continue. Stop cancels the active job. **Replay** uses audio already in the player. The service can also reuse completed passages in this chat and browser session for up to 30 minutes of inactivity, subject to a 32 MiB limit. Changes to the voice, text or passage boundaries can require fresh synthesis.

**Download audio** exports WAV, MP3 or M4A on this Mac. Check the filename before sharing because it can include the chat title. Playback volume and live speed adjustments do not change the file. Jobs support up to 6,000 normalized characters, 128 synthesis passages, five minutes of synthesis and 32 MiB of audio. Long readings can be split by selecting a shorter passage.

## Debate read aloud

Use **Debate voices** to assign saved presets to individual seats for this view. Debate's sound toggle beside Pause and Stop automatically reads new completed participant turns. It starts Off for each opened Debate view. Turning it on includes turns currently streaming and future turns, while settled history, failed attempts, reasoning, and stage summaries stay silent. Concurrent openings play in turn order; only one voice plays at a time. The player identifies the round, model, and role and uses your saved speech preferences.

Pause in the audio player holds playback; Debate Pause controls model generation separately. Generation can get ahead of listening, so a queued count appears beside the sound toggle. Turning it off, stopping Debate, leaving the view, or stopping/replacing the reading discards the pending queue. Re-enable to listen from the current live boundary. Missing voices lead to Discover or Speech settings; installation never silently turns on audio. A browser autoplay restriction offers Resume. Reading errors disable automatic playback until you enable it again. See [ADR 0056](adr/0056-read-debate-turns-with-local-speech.md).

## Development and verification

`make build-service` builds web assets and prepares both inference and speech workers. `node scripts/prepare-speech-runtime.mjs` pins all downloads and builds the adapter/Kitten ARM64 phonemizer under ignored `.artifacts/speech`. It also builds the locked Mili TTS worker with Cargo. This needs Apple's command line tools, Rust 1.96 or later, and initial network access. Both sherpa adapters use ONNX Runtime 1.28.2; preparation rejects worker/library deployment targets above macOS 13.3. `COVE_SPEECH_RUNTIME` can override this directory in development. Distributed services resolve `speech` next to their executable.

Run the speech, persistence, Chat, API, and web tests plus `make check`. Native acceptance is opt-in with `COVE_TEST_LOCAL_SPEECH=1`, `COVE_TEST_SPEECH_ASSETS` pointing to the verified upstream package cache, and `COVE_SPEECH_RUNTIME` pointing to prepared workers. Optional `COVE_TEST_SPEECH_MODEL` selects one model; `COVE_TEST_SPEECH_OUTPUT` writes synthetic example WAVs. Use a temporary `COVE_DATA_DIR`. The native check verifies actual non-silent WAV output, session isolation, export, and prompt worker cancellation; it does not establish pronunciation quality across languages.

Packaging copies only runtime binaries, libraries, notices, licenses, and source/build information, then signs each nested binary. Download archives and build tools are not runtime dependencies. See [ADR 0055](adr/0055-add-managed-local-speech-and-answer-reading.md) and the native notices in `scripts/native/SPEECH_NOTICES.md`.

Local voice previews use the current unsaved volume, CPU-thread choice, and model profile. Empty preview text disables playback. Switching between Installed, Discover, and Speech preserves the speech draft during that settings session and stops a preview when leaving Speech. Closing Settings ends the draft session. Interrupted bundle downloads can resume on retry; cancel or discard removes partial downloads. See [ADR 0058](adr/0058-improve-local-capability-feedback-and-recovery.md).
