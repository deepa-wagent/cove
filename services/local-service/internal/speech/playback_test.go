package speech

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tokenfunplus/cove/services/local-service/internal/credentials"
	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
)

func TestPCMPlaybackBeginsBeforeProviderEOF(t *testing.T) {
	for _, provider := range []string{"elevenlabs", "fish-audio"} {
		t.Run(provider, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			reader, writer := io.Pipe()
			defer writer.Close()
			var requests atomic.Int32
			transport := voiceTransport(func(r *http.Request) (*http.Response, error) {
				requests.Add(1)
				if provider == "elevenlabs" && r.URL.Path != "/v1/text-to-speech/base/stream" ||
					provider == "fish-audio" && r.URL.Path != "/v1/tts" {
					t.Error("did not request streaming speech")
				}
				response, _ := speechProviderReply("audio/pcm", "")
				response.Body = reader
				return response, nil
			})
			m, secrets := newCloudJobManager(t, transport)
			if provider == "elevenlabs" {
				enableCloudReading(t, m)
			} else {
				if err := secrets.ReplaceAfterValidation(ctx, speechAccount(provider), 0, credentials.Secret{Value: "fixture"}); err != nil {
					t.Fatal(err)
				}
				m.cloud.client.Transport = transport
				s := DefaultSettings()
				s.Provider = provider
				s.CloudProfiles = map[string]CloudProfile{provider: {ModelID: "s3-pro", Speed: 1}}
				if err := m.SaveSettings(ctx, s); err != nil {
					t.Fatal(err)
				}
			}
			input := Request{UseDefault: true, Answer: true, Provider: provider, Text: "A sample.", ConversationID: "one"}
			job, err := m.Start(ctx, "owner", input)
			if err != nil {
				t.Fatal(err)
			}
			prefix := bytes.Repeat([]byte{1, 2}, 12000)
			stream := make(chan error, 1)
			go func() {
				if _, err := writer.Write(prefix[:3]); err != nil {
					stream <- err
					return
				}
				_, err := writer.Write(prefix[3:])
				stream <- err
			}()
			select {
			case err := <-stream:
				if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal("first samples not consumed")
			}
			for {
				status, err := m.Status("owner", job.ID)
				if err != nil {
					t.Fatal(err)
				}
				if status.ReadyChunks == 1 {
					if status.State != "generating" || !slices.Equal(status.ChunkDurationsMS, []int{500}) || status.ChunkSentences[0] != 0 {
						t.Fatal("first PCM buffer was not published while generating")
					}
					break
				}
				select {
				case <-ctx.Done():
					t.Fatal("waiting for EOF blocked playback")
				case <-time.After(5 * time.Millisecond):
				}
			}
			wave, err := m.Audio("owner", job.ID, 0)
			if err != nil || !bytes.Equal(wave, pcm16Wave(prefix, 24000)) {
				t.Fatal("incorrect first PCM buffer", err)
			}
			again, err := m.Start(ctx, "owner", input)
			if err != nil || again.ID != job.ID || requests.Load() != 1 {
				t.Fatal("duplicate request while still streaming", err)
			}
			tail := []byte{3, 4, 5, 6}
			go func() { writer.Write(tail); writer.Close() }()
			audio, err := m.WaitForAudio(ctx, "owner", job.ID)
			if err != nil || !bytes.Equal(audio, pcm16Wave(append(prefix, tail...), 24000)) {
				t.Fatal("streamed WAV export dropped or duplicated samples", err)
			}
			status, _ := m.Status("owner", job.ID)
			if status.ReadyChunks != 2 || status.TotalChunks != 2 || len(status.ChunkDurationsMS) != 2 {
				t.Fatal("incorrect final chunk metadata")
			}
		})
	}
}

func TestCacheScopeUsageAndRevocation(t *testing.T) {
	ctx := t.Context()
	var calls atomic.Int32
	m, _ := newCloudJobManager(t, func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return speechProviderReply("audio/pcm", "\x10\x00")
	})
	enableCloudReading(t, m)
	input := Request{Provider: "elevenlabs", UseDefault: true, Answer: true, ConversationID: "one", Text: "Replay."}
	read := func(owner string, cached bool) {
		t.Helper()
		old := calls.Load()
		job, err := m.Start(ctx, owner, input)
		if err != nil || job.Cached != cached {
			t.Fatal("unexpected replay admission", err, cached)
		}
		if _, err := m.WaitForAudio(ctx, owner, job.ID); err != nil {
			t.Fatal(err)
		}
		if (old == calls.Load()) != cached {
			t.Fatal("unexpected synthesis on replay")
		}
		if err := m.Stop(ctx, owner, job.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Audio(owner, job.ID, 0); !errors.Is(err, ErrNotFound) {
			t.Fatal("cached reading left old URL accessible")
		}
	}
	read("reader", false)
	volume := 0.4
	input.Volume = &volume
	read("reader", true)
	if got := m.Usage()["elevenlabs"]; got != (Usage{Characters: 7, Requests: 1, CacheHits: 1}) {
		t.Fatal("incorrect session usage", got)
	}
	read("other", false)
	input.ConversationID = "two"
	read("reader", false)
	if err := m.CancelConversation(ctx, "one"); err != nil {
		t.Fatal(err)
	}
	read("reader", true)
	input.ConversationID = "one"
	read("reader", false)
	input.Text = "New text."
	read("reader", false)
	input.Text = "Replay."
	s, _ := m.Settings(ctx)
	profile := s.CloudProfiles["elevenlabs"]
	profile.Speed = 1.1
	s.CloudProfiles["elevenlabs"] = profile
	if err := m.SaveSettings(ctx, s); err != nil {
		t.Fatal(err)
	}
	read("reader", false)
	read("reader", true)
	if _, err := m.Connect(ctx, "elevenlabs", "rotated-fixture", true); err != nil {
		t.Fatal(err)
	}
	s, _ = m.Settings(ctx)
	input.ApprovalRevision = s.ApprovalRevisions[input.Provider]
	read("reader", false)
	if err := m.CancelConversation(ctx, ""); err != nil {
		t.Fatal(err)
	}
	read("reader", false)
}

func TestStaleSpeechRequestsCannotFollowAKeyChange(t *testing.T) {
	ctx := t.Context()
	var calls atomic.Int32
	m, _ := newCloudJobManager(t, func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return speechProviderReply("audio/pcm", "\x10\x00")
	})
	enableCloudReading(t, m)
	const id = "elevenlabs"
	for _, key := range []string{"rotated-fixture", "speech-fixture"} {
		before, err := m.Settings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Connect(ctx, id, key, true); err != nil {
			t.Fatal(err)
		}
		current, err := m.Settings(ctx)
		if err != nil {
			t.Fatal(err)
		}
		profile := current.CloudProfiles[id]
		profile.AutoReadApproved = true
		current.CloudProfiles[id] = profile
		current.AutoRead = "completed"
		if err := m.SaveSettings(ctx, current); err != nil {
			t.Fatal(err)
		}
		for _, req := range []Request{
			{UseDefault: true, Answer: true, RememberProvider: true},
			{UseDefault: true, Answer: true},
			{UseDefault: true, Answer: true, Auto: true},
			{UseDefault: true}, // Debate
			{CloudPreview: &profile},
		} {
			req.Text, req.Provider, req.ApprovalRevision = "Sample.", id, before.ApprovalRevisions[id]
			if _, err := m.Start(ctx, "reader", req); err == nil {
				t.Fatal("an earlier account's reading was accepted")
			}
		}
		saved, err := m.Settings(ctx)
		if err != nil || saved.CloudProfiles[id].SkipAnswerConfirmation || calls.Load() != 0 {
			t.Fatal("stale request sent text or granted manual approval", err)
		}
	}
}

func TestAutomaticSpeechRequiresIndependentConsent(t *testing.T) {
	ctx := t.Context()
	m, _ := newCloudJobManager(t, func(*http.Request) (*http.Response, error) { return speechProviderReply("audio/pcm", "\x01\x00") })
	enableCloudReading(t, m)
	input := Request{Auto: true, Answer: true, UseDefault: true, Provider: "elevenlabs", Text: "Read this."}
	denied := func(req Request) {
		t.Helper()
		if _, err := m.Start(ctx, "reader", req); err == nil {
			t.Fatal("automatic request bypassed approval")
		}
	}
	denied(input)
	settings, _ := m.Settings(ctx)
	profile := settings.CloudProfiles[input.Provider]
	profile.SkipAnswerConfirmation = true
	settings.AutoRead = "completed"
	save := func() {
		t.Helper()
		settings.CloudProfiles[input.Provider] = profile
		if err := m.SaveSettings(ctx, settings); err != nil {
			t.Fatal(err)
		}
	}
	save()
	denied(input)
	profile.AutoReadApproved = true
	save()
	missing := input
	missing.Provider = ""
	denied(missing)
	streaming := input
	streaming.Streaming = true
	denied(streaming)
	remember := input
	remember.RememberProvider = true
	denied(remember)
	settings.AutoRead = "streaming"
	save()
	job, err := m.Start(ctx, "reader", streaming)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.WaitForAudio(ctx, "reader", job.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Connect(ctx, input.Provider, "speech-fixture", true); err != nil {
		t.Fatal(err)
	}
	stored, _ := m.Settings(ctx)
	if !stored.CloudProfiles[input.Provider].AutoReadApproved {
		t.Fatal("revalidating same key revoked approval")
	}
	for _, remove := range []bool{false, true} {
		if remove {
			if err := m.SaveSettings(ctx, settings); err == nil {
				t.Fatal("stale settings restored approvals after rotation")
			}
			settings, _ = m.Settings(ctx)
			settings.AutoRead = "streaming"
			save()
			if err := m.RemoveKey(ctx, input.Provider); err != nil {
				t.Fatal(err)
			}
		} else if _, err := m.Connect(ctx, input.Provider, "rotated-fixture", true); err != nil {
			t.Fatal(err)
		}
		stored, _ = m.Settings(ctx)
		got := stored.CloudProfiles[input.Provider]
		if got.AutoReadApproved || got.SkipAnswerConfirmation || stored.AutoRead != "off" {
			t.Fatal("new account inherited consent")
		}
		denied(input)
		denied(Request{Answer: true, UseDefault: true, Text: "Read this."})
	}
}

func TestLanguagePassagesAndSentenceSeek(t *testing.T) {
	var paths, texts []string
	m, _ := newCloudJobManager(t, func(r *http.Request) (*http.Response, error) {
		var body struct{ Text string }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return nil, err
		}
		paths = append(paths, r.URL.Path)
		texts = append(texts, body.Text)
		return speechProviderReply("audio/pcm", "\x01\x00")
	})
	enableCloudReading(t, m)
	const en = "Read 2.5 aloud. Next sentence!"
	const zh = "\u4e2d\u6587\u3002"
	const ja = "\u4eca\u65e5\u3067\u3059\u3002"
	input := Request{Answer: true, UseDefault: true, Provider: "elevenlabs", Text: en + " " + zh + ja}
	read := func() JobStatus {
		t.Helper()
		job, err := m.Start(t.Context(), "reader", input)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.WaitForAudio(t.Context(), "reader", job.ID); err != nil {
			t.Fatal(err)
		}
		job, err = m.Status("reader", job.ID)
		if err != nil {
			t.Fatal(err)
		}
		return job
	}
	job := read()
	if !slices.Equal(paths, []string{"/v1/text-to-speech/base/stream", "/v1/text-to-speech/chinese/stream", "/v1/text-to-speech/japanese/stream"}) ||
		!slices.Equal(texts, []string{en, zh, ja}) || !slices.Equal(job.ChunkSentences, []int{0, 2, 3}) || !slices.Equal(job.ChunkEndSentences, []int{1, 2, 3}) {
		t.Fatal("mixed reading did not batch adjacent voices or preserve sentence metadata")
	}
	input.StartSentence = 2
	job = read()
	if !job.Cached || job.StartSentence != 2 || len(job.Sentences) != 4 || !slices.Equal(job.ChunkSentences, []int{2, 3}) || len(paths) != 3 {
		t.Fatal("seek did not use already-prepared passages")
	}
	input.StartSentence = 4
	if _, err := m.Start(t.Context(), "reader", input); err == nil {
		t.Fatal("invalid sentence accepted")
	}
	input.StartSentence = 0
	input.Answer = false
	input.Text = "First. " + strings.Repeat("Listen to this sentence. ", 10)
	job = read()
	if texts[3] != "First." || len(texts) != 5 || len(job.Sentences) != 0 {
		t.Fatal("long reading did not prioritize the first sentence or exposed a non-answer transcript")
	}
}

func TestPresetValidationAndConsentIsolation(t *testing.T) {
	s := DefaultSettings()
	p := CloudProfile{ModelID: "eleven_v3", VoiceID: "voice", Speed: 1, SkipAnswerConfirmation: true, AutoReadApproved: true}
	preset := persistence.SpeechPreset{ID: "favorite-1", Name: "Narration", Provider: "elevenlabs", ModelID: "eleven_v3", CloudProfile: &p}
	s.Presets = []persistence.SpeechPreset{preset}
	if err := ValidateSettings(&s); err != nil {
		t.Fatal(err)
	}
	if got := s.Presets[0].CloudProfile; got.SkipAnswerConfirmation || got.AutoReadApproved {
		t.Fatal("voice preset carried an approval")
	}
	req := Request{Answer: true, UseDefault: true, PresetID: preset.ID}
	if err := authorizeReading(s, &req); err == nil {
		t.Fatal("cloud preset bypassed local destination")
	}
	s.Provider = preset.Provider
	req.Provider = preset.Provider
	if err := authorizeReading(s, &req); err != nil || req.CloudPreview == nil || req.CloudPreview.VoiceID != "voice" {
		t.Fatal("matching preset unavailable", err)
	}
	s.Provider = ""
	for _, mutate := range []func(*persistence.SpeechPreset){
		func(p *persistence.SpeechPreset) { p.ID = "../test" },
		func(p *persistence.SpeechPreset) { p.ID = "sk-fish-fixture" },
		func(p *persistence.SpeechPreset) { p.Name = strings.Repeat("x", 65) },
		func(p *persistence.SpeechPreset) { p.ModelID = "another-model" },
		func(p *persistence.SpeechPreset) { p.CloudProfile = nil },
		func(p *persistence.SpeechPreset) { p.Provider = "" },
	} {
		invalid := preset
		mutate(&invalid)
		s.Presets = []persistence.SpeechPreset{invalid}
		if ValidateSettings(&s) == nil {
			t.Fatal("invalid speech preset accepted")
		}
	}
	s.Presets = []persistence.SpeechPreset{preset, preset}
	if ValidateSettings(&s) == nil {
		t.Fatal("duplicate preset IDs accepted")
	}
}

func TestMixedModelRateAndCacheLimits(t *testing.T) {
	wave := pcm16Wave(bytes.Repeat([]byte{1, 0}, 16000), 16000)
	mixed := mixedVoiceWave(wave, passage{})
	if binary.LittleEndian.Uint32(mixed[24:]) != 24000 || len(mixed) != 48044 {
		t.Fatal("local mixed playback duration changed")
	}
	cache := audioCache{}
	now := time.Now()
	key := cacheKey{owner: "owner"}
	cache.put(key, [][]byte{wave}, now)
	if cache.get(key, now.Add(audioLifetime)) != nil {
		t.Fatal("cache did not expire")
	}
	for i := 0; i <= passageLimit; i++ {
		k := key
		k.text[0] = byte(i)
		cache.put(k, [][]byte{wave}, now.Add(time.Duration(i)))
	}
	if len(cache) != passageLimit || cache[key] != nil {
		t.Fatal("cache did not evict oldest passage")
	}
	large := make([]byte, 1<<20)
	cache.put(key, [][]byte{large}, now.Add(time.Hour))
	for i := 1; i <= 32; i++ {
		k := key
		k.text[0] = byte(i)
		cache.put(k, [][]byte{large}, now.Add(time.Hour+time.Duration(i)))
	}
	if len(cache) != 32 || cache[key] != nil {
		t.Fatal("cache exceeded total byte limit")
	}
}

// The passage limit governs synthesis calls. A single PCM response can produce
// more than 128 playback buffers without approaching the overall job limit.
func TestLongStreamCanReadPast128Buffers(t *testing.T) {
	const prefixBytes = 24000
	const bufferBytes = 96000
	const length = prefixBytes + 128*bufferBytes
	m, _ := newCloudJobManager(t, func(*http.Request) (*http.Response, error) {
		return speechProviderReply("audio/pcm", strings.Repeat("\x01\x02", length/2))
	})
	enableCloudReading(t, m)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	job, err := m.Start(ctx, "reader", Request{Provider: "elevenlabs", UseDefault: true, Answer: true, Text: "A long reading."})
	if err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	done := m.jobs[job.ID].done
	m.mu.Unlock()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("stream did not complete")
	}
	final, err := m.Status("reader", job.ID)
	if err != nil || final.State != "completed" || final.TotalChunks != 129 || final.ReadyChunks != 129 {
		t.Fatal("long stream did not produce every buffer", err, final.Error)
	}
	if wave, err := m.Audio("reader", job.ID, 128); err != nil || len(wave) != 44+bufferBytes {
		t.Fatal("last playback buffer unavailable", err)
	}
	if usage := m.Usage()["elevenlabs"]; usage.Requests != 1 || usage.CacheHits != 0 {
		t.Fatal("playback buffers counted as provider requests")
	}
}

func TestIncompletePCMResponseIsNeverCached(t *testing.T) {
	var requests atomic.Int32
	m, _ := newCloudJobManager(t, func(*http.Request) (*http.Response, error) {
		requests.Add(1)
		return speechProviderReply("audio/pcm", strings.Repeat("\x00", 24001))
	})
	enableCloudReading(t, m)
	for range 2 {
		job, err := m.Start(t.Context(), "reader", Request{Provider: "elevenlabs", UseDefault: true, Answer: true, Text: "Incomplete."})
		if err != nil || job.Cached {
			t.Fatal("incomplete stream admitted as cached", err)
		}
		if _, err := m.WaitForAudio(t.Context(), "reader", job.ID); err == nil {
			t.Fatal("incomplete sample accepted")
		}
	}
	if requests.Load() != 2 {
		t.Fatal("provider error retried or incomplete stream cached")
	}
}
