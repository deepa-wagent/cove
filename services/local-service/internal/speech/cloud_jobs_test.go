package speech

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tokenfunplus/cove/services/local-service/internal/credentials"
	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
)

func newCloudJobManager(t *testing.T, synthesize voiceTransport) (*Manager, *credentials.MemoryStore) {
	t.Helper()
	root := t.TempDir()
	store, err := persistence.OpenSQLite(filepath.Join(root, "speech.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	m := New(root, "", store)
	t.Cleanup(m.Close)
	secrets := credentials.NewMemoryStore()
	m.SetCloudCredentials(secrets)
	m.cloud.client.Transport = voiceTransport(func(r *http.Request) (*http.Response, error) {
		key := r.Header.Get("xi-api-key")
		if r.URL.Host != "api.elevenlabs.io" || (key != "speech-fixture" && key != "rotated-fixture" && key != "rejected-fixture") {
			t.Error("unexpected speech destination or credential")
			return nil, errors.New("unexpected request")
		}
		if key == "rejected-fixture" {
			resp, _ := speechProviderReply("application/json", "rejected-fixture")
			resp.StatusCode = http.StatusUnauthorized
			return resp, nil
		}
		if r.Method == http.MethodGet && r.URL.Path == "/v2/voices" {
			return speechProviderReply("application/json", `{"voices":[{"voice_id":"base","name":"Base"}]}`)
		}
		if r.Method != http.MethodPost || synthesize == nil {
			t.Error("unexpected speech request")
			return nil, errors.New("unexpected request")
		}
		return synthesize(r)
	})
	return m, secrets
}

func enableCloudReading(t *testing.T, m *Manager) {
	t.Helper()
	if _, err := m.Connect(t.Context(), "elevenlabs", "speech-fixture", true); err != nil {
		t.Fatal(err)
	}
	s := DefaultSettings()
	s.Provider = "elevenlabs"
	s.CloudProfiles = map[string]CloudProfile{"elevenlabs": {
		ModelID: "eleven_flash_v2_5", VoiceID: "base", Speed: 1,
		LanguageVoices: map[string]string{"zh": "chinese", "ja": "japanese"},
	}}
	if err := m.SaveSettings(t.Context(), s); err != nil {
		t.Fatal(err)
	}
}

func TestCloudAnswerApprovalIsOptionalScopedAndRevocable(t *testing.T) {
	ctx := t.Context()
	m, _ := newCloudJobManager(t, func(*http.Request) (*http.Response, error) {
		return speechProviderReply("audio/pcm", "\x10\x00\x20\x00")
	})
	enableCloudReading(t, m)
	needsConfirmation := func(input Request) {
		t.Helper()
		if _, err := m.Start(ctx, "owner", input); !errors.Is(err, ErrCloudConfirmation) {
			t.Fatal("expected a cloud confirmation request", err)
		}
	}
	read := func(input Request) {
		t.Helper()
		job, err := m.Start(ctx, "owner", input)
		if err != nil || job.Provider != "elevenlabs" {
			t.Fatal("unexpected reading destination", err)
		}
		if _, err = m.WaitForAudio(ctx, "owner", job.ID); err != nil {
			t.Fatal(err)
		}
	}

	answer := Request{UseDefault: true, Answer: true, Text: "An answer."}
	needsConfirmation(answer)
	once := answer
	once.Provider = "elevenlabs"
	read(once)
	needsConfirmation(answer)
	needsConfirmation(Request{UseDefault: true, Answer: true, RememberProvider: true, Text: "Unnamed"})
	needsConfirmation(Request{UseDefault: true, Provider: "elevenlabs", RememberProvider: true, Text: "Debate"})
	needsConfirmation(Request{Provider: "elevenlabs", CloudPreview: &CloudProfile{}, RememberProvider: true, Text: "Sample"})

	volume := 0.4
	remember := once
	remember.RememberProvider, remember.Volume, remember.Text = true, &volume, "\u4e2d\u6587"
	read(remember)
	saved, err := m.store.GetSpeechSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	profile := saved.CloudProfiles["elevenlabs"]
	if !profile.SkipAnswerConfirmation || profile.VoiceID != "base" || saved.Volume != DefaultSettings().Volume {
		t.Fatal("expected only the answer approval to change")
	}
	read(answer)
	read(Request{UseDefault: true, Answer: true, RenderedText: true, Text: "Selected text"})
	needsConfirmation(Request{UseDefault: true, Text: "Debate"})
	var required *ModelRequiredError
	if _, err := m.Start(ctx, "owner", Request{Answer: true, Text: "Local only"}); !errors.As(err, &required) {
		t.Fatal("a private answer inherited cloud approval", err)
	}

	saved.Provider = "fish-audio"
	saved.CloudProfiles["fish-audio"] = CloudProfile{ModelID: "s3-pro", Speed: 1}
	if err := m.store.SaveSpeechSettings(ctx, saved); err != nil {
		t.Fatal(err)
	}
	needsConfirmation(answer)
	if _, err := m.Start(ctx, "owner", remember); err == nil {
		t.Fatal("a stale confirmation changed providers")
	}
	needsConfirmation(answer)
	saved.Provider = "elevenlabs"
	profile.SkipAnswerConfirmation = false
	saved.CloudProfiles["elevenlabs"] = profile
	if err := m.SaveSettings(ctx, saved); err != nil {
		t.Fatal(err)
	}
	needsConfirmation(answer)
}

func TestCloudJobKeyValidationAndIsolation(t *testing.T) {
	ctx := t.Context()
	m, secrets := newCloudJobManager(t, nil)
	if err := secrets.ReplaceAfterValidation(ctx, "elevenlabs", 0, credentials.Secret{Value: "chat-fixture"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Connect(ctx, "elevenlabs", "", false); !errors.Is(err, errSpeechKey) {
		t.Fatal("speech accessed an unrelated chat credential")
	}
	if _, err := m.Connect(ctx, "elevenlabs", "speech-fixture", false); err != nil || m.cloud.configured(ctx, "elevenlabs") {
		t.Fatal("testing a key should not save it", err)
	}
	enableCloudReading(t, m)
	if _, err := m.Connect(ctx, "elevenlabs", "rejected-fixture", true); err == nil || strings.Contains(err.Error(), "rejected-fixture") {
		t.Fatal("invalid replacement accepted or disclosed")
	}
	voices, err := m.Connect(ctx, "elevenlabs", "", false)
	if err != nil || len(voices) != 1 || voices[0].ID != "base" {
		t.Fatal("the working key was lost after failed validation", err)
	}
	settings, err := m.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	public, err := json.Marshal([]any{settings, m.CloudProviders(ctx), voices})
	if err != nil || bytes.Contains(public, []byte("-fixture")) {
		t.Fatal("credential leaked in public settings")
	}
	if err = m.RemoveKey(ctx, "elevenlabs"); err != nil || m.cloud.configured(ctx, "elevenlabs") {
		t.Fatal("failed to remove speech credential", err)
	}
	if key, err := secrets.Get(ctx, "elevenlabs"); err != nil || key.Value != "chat-fixture" {
		t.Fatal("speech changed the chat credential")
	}
	if err = m.SaveSettings(ctx, settings); !errors.Is(err, errSpeechKey) {
		t.Fatal("enabled a cloud provider without a key", err)
	}
}

func TestCloudJobRequiresExplicitDestination(t *testing.T) {
	ctx := t.Context()
	m, _ := newCloudJobManager(t, nil)
	enableCloudReading(t, m)
	if _, err := m.Start(ctx, "owner", Request{UseDefault: true, Text: "sample"}); !errors.Is(err, ErrCloudConfirmation) {
		t.Fatal("missing provider confirmation", err)
	}
	for _, input := range []Request{
		{Provider: "fish-audio", UseDefault: true},
		{Provider: "elevenlabs"},
		{Provider: "elevenlabs", UseDefault: true, PreserveOtherReadings: true},
		{Provider: "elevenlabs", UseDefault: true, SystemJapanese: true},
	} {
		input.Text = "sample"
		if _, err := m.Start(ctx, "owner", input); err == nil {
			t.Fatal("unconfirmed, stale or local-only reading started")
		}
	}
	var required *ModelRequiredError
	if _, err := m.Start(ctx, "owner", Request{Text: "sample"}); !errors.As(err, &required) {
		t.Fatal("local request inherited cloud settings", err)
	}
}

func TestCloudJobPreviewLanguageAndExport(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	const samples = "\x10\x00\x20\x00"
	var requests atomic.Int32
	m, _ := newCloudJobManager(t, func(r *http.Request) (*http.Response, error) {
		var body struct {
			Text     string
			Model    string                  `json:"model_id"`
			Settings struct{ Speed float64 } `json:"voice_settings"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return nil, err
		}
		switch requests.Add(1) {
		case 1:
			if r.URL.Path != "/v1/text-to-speech/draft/stream" || body.Text != "Sample" || body.Model != "eleven_multilingual_v2" || body.Settings.Speed != 1.1 {
				t.Error("preview ignored draft controls or sent hidden text")
			}
		default:
			if r.URL.Path != "/v1/text-to-speech/chinese/stream" || body.Model != "eleven_flash_v2_5" || body.Settings.Speed != 1 {
				t.Error("reading did not use saved model and language voice")
			}
		}
		return speechProviderReply("audio/pcm", samples)
	})
	enableCloudReading(t, m)
	draft := CloudProfile{ModelID: "eleven_multilingual_v2", VoiceID: "draft", Speed: 1.1}
	volume := 0.4
	preview, err := m.Start(ctx, "owner", Request{Provider: "elevenlabs", CloudPreview: &draft, Volume: &volume, Text: "<think>private</think>Sample"})
	if err != nil || preview.Volume != volume || preview.PlaybackRate != 1 || preview.VoiceName != draft.VoiceID {
		t.Fatal("unexpected preview settings", err)
	}
	if _, err = m.WaitForAudio(ctx, "owner", preview.ID); err != nil {
		t.Fatal(err)
	}
	job, err := m.Start(ctx, "owner", Request{Provider: "elevenlabs", UseDefault: true, Text: strings.Repeat("\u4e2d", 610)})
	if err != nil || job.Language != "zh" || job.VoiceName != "chinese" || job.TotalChunks != 2 || job.Volume != DefaultSettings().Volume {
		t.Fatal("draft changed saved settings or language override was lost", err)
	}
	audio, err := m.WaitForAudio(ctx, "owner", job.ID)
	if err != nil || requests.Load() != 3 || !bytes.Equal(audio, pcm16Wave([]byte(samples+samples), 24000)) {
		t.Fatal("expected a single export containing both passages", err)
	}
	if _, err = m.Download("other", job.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("another owner could access the WAV export")
	}
	if _, err = m.Connect(ctx, "elevenlabs", "rotated-fixture", true); err != nil {
		t.Fatal(err)
	}
	if saved, err := m.Download("owner", job.ID); err != nil || !bytes.Equal(saved, audio) {
		t.Fatal("key rotation discarded a completed WAV export", err)
	}
}

func TestCloudJobFailureDoesNotRetryOrFallback(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var requests atomic.Int32
	m, _ := newCloudJobManager(t, func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		resp, _ := speechProviderReply("application/json", "private-passage speech-fixture")
		resp.StatusCode = http.StatusPaymentRequired
		return resp, nil
	})
	enableCloudReading(t, m)
	job, err := m.Start(ctx, "owner", Request{Provider: "elevenlabs", UseDefault: true, Text: strings.Repeat("private-passage ", 50)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.WaitForAudio(ctx, "owner", job.ID); err == nil || requests.Load() != 1 {
		t.Fatal("provider error should immediately end the job")
	}
	status, err := m.Status("owner", job.ID)
	if err != nil || status.State != "failed" || status.ReadyChunks != 0 || !strings.Contains(status.Error, "credits") ||
		strings.Contains(status.Error, "private-passage") || strings.Contains(status.Error, "speech-fixture") {
		t.Fatal("missing or unsafe speech failure")
	}
}

func TestCloudJobCancellationRevokesFurtherPassages(t *testing.T) {
	for _, reason := range []string{"rotate-key", "remove-key", "delete-conversation", "switch-to-local"} {
		t.Run(reason, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			started := make(chan struct{})
			m, secrets := newCloudJobManager(t, func(r *http.Request) (*http.Response, error) {
				close(started)
				<-r.Context().Done()
				return nil, r.Context().Err()
			})
			enableCloudReading(t, m)
			input := Request{Provider: "elevenlabs", UseDefault: true, ConversationID: "conversation", Text: strings.Repeat("a", 610)}
			job, err := m.Start(ctx, "owner", input)
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-started:
			case <-ctx.Done():
				t.Fatal("cloud request did not start")
			}
			switch reason {
			case "rotate-key":
				if _, err = m.Connect(ctx, "elevenlabs", "rejected-fixture", true); err == nil {
					t.Fatal("invalid replacement accepted")
				}
				if _, err = m.Connect(ctx, "elevenlabs", "speech-fixture", true); err != nil {
					t.Fatal(err)
				}
				if _, err = m.Status("owner", job.ID); err != nil {
					t.Fatal("unchanged credentials interrupted the reading", err)
				}
				if _, err = m.Connect(ctx, "elevenlabs", "rotated-fixture", true); err != nil {
					t.Fatal(err)
				}
				if secret, err := secrets.Get(ctx, speechAccount("elevenlabs")); err != nil || secret.Value != "rotated-fixture" {
					t.Fatal("new speech key was not saved")
				}
			case "remove-key":
				err = m.RemoveKey(ctx, "elevenlabs")
			case "delete-conversation":
				err = m.CancelConversation(ctx, "conversation")
			case "switch-to-local":
				err = m.SaveSettings(ctx, DefaultSettings())
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err = m.Status("owner", job.ID); !errors.Is(err, ErrNotFound) {
				t.Fatal("cancelled cloud job is still available")
			}
		})
	}
}

func TestLateKeyValidationCannotOverwriteReconnectedAccount(t *testing.T) {
	for _, tc := range []struct{ name, candidate string }{
		{"revalidate", "speech-fixture"},
		{"rotate", "rotated-fixture"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			m, secrets := newCloudJobManager(t, func(r *http.Request) (*http.Response, error) {
				return speechProviderReply("audio/pcm", "\x10\x00")
			})
			enableCloudReading(t, m)
			const id = "elevenlabs"
			previous, err := secrets.Get(ctx, speechAccount(id))
			if err != nil {
				t.Fatal(err)
			}
			started, resume := make(chan struct{}), make(chan struct{})
			var calls atomic.Int32
			transport := m.cloud.client.Transport
			m.cloud.client.Transport = voiceTransport(func(r *http.Request) (*http.Response, error) {
				if calls.Add(1) == 1 {
					close(started)
					select {
					case <-resume:
					case <-r.Context().Done():
						return nil, r.Context().Err()
					}
				}
				return transport.RoundTrip(r)
			})
			result := make(chan error, 1)
			go func() {
				_, err := m.Connect(ctx, id, tc.candidate, true)
				result <- err
			}()
			select {
			case <-started:
			case <-ctx.Done():
				t.Fatal("validation did not begin")
			}
			if err := m.RemoveKey(ctx, id); err != nil {
				t.Fatal(err)
			}
			if _, err := m.Connect(ctx, id, "rotated-fixture", true); err != nil {
				t.Fatal(err)
			}
			current, err := secrets.Get(ctx, speechAccount(id))
			if err != nil || current.Version != previous.Version || current.Value == previous.Value {
				t.Fatal("fixture must recreate the account at the same secret version")
			}
			settings, err := m.Settings(ctx)
			if err != nil {
				t.Fatal(err)
			}
			profile := settings.CloudProfiles[id]
			profile.SkipAnswerConfirmation, profile.AutoReadApproved = true, true
			settings.CloudProfiles[id] = profile
			settings.AutoRead = "completed"
			if err := m.SaveSettings(ctx, settings); err != nil {
				t.Fatal(err)
			}
			read := func(cached bool) {
				t.Helper()
				job, err := m.Start(ctx, "reader", Request{Answer: true, UseDefault: true, Text: "Sample.", ConversationID: "example"})
				if err != nil || job.Cached != cached {
					t.Fatal("reconnected account lost approval or audio cache", err)
				}
				if _, err := m.WaitForAudio(ctx, "reader", job.ID); err != nil {
					t.Fatal(err)
				}
			}
			read(false)
			close(resume)
			select {
			case err := <-result:
				if err == nil || strings.Contains(err.Error(), "-fixture") {
					t.Fatal("late validation was accepted or disclosed a credential")
				}
			case <-ctx.Done():
				t.Fatal("late validation did not finish")
			}
			if saved, err := secrets.Get(ctx, speechAccount(id)); err != nil || saved != current {
				t.Fatal("late validation changed the current key")
			}
			if saved, err := m.Settings(ctx); err != nil || !saved.CloudProfiles[id].AutoReadApproved || saved.AutoRead != "completed" {
				t.Fatal("late validation revoked the new account's approval")
			}
			read(true)
		})
	}
}

func TestElevenLabsTuningChangesCachedSpeech(t *testing.T) {
	ctx := t.Context()
	var calls atomic.Int32
	m, _ := newCloudJobManager(t, func(r *http.Request) (*http.Response, error) {
		var body struct {
			Voice map[string]any `json:"voice_settings"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return nil, err
		}
		n := calls.Add(1)
		if n == 1 && (len(body.Voice) != 1 || body.Voice["speed"] != 1.0) {
			t.Error("default settings overrode the provider voice")
		}
		if n == 2 && (len(body.Voice) != 5 || body.Voice["speed"] != 1.0 || body.Voice["stability"] != 0.0 ||
			body.Voice["similarity_boost"] != 0.75 || body.Voice["style"] != 0.25 || body.Voice["use_speaker_boost"] != false) {
			t.Error("incorrect voice settings")
		}
		return speechProviderReply("audio/pcm", "\x10\x00")
	})
	enableCloudReading(t, m)
	read := func(cached bool) {
		t.Helper()
		job, err := m.Start(ctx, "reader", Request{Provider: "elevenlabs", UseDefault: true, Text: "Test."})
		if err != nil || job.Cached != cached {
			t.Fatal("unexpected cache admission", err)
		}
		if _, err := m.WaitForAudio(ctx, "reader", job.ID); err != nil {
			t.Fatal(err)
		}
	}
	read(false)
	s, err := m.store.GetSpeechSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p := s.CloudProfiles["elevenlabs"]
	// Each row differs from the previous one in a single field. The last
	// row must also remain distinct from a voice with no overrides.
	for _, tc := range []struct {
		name   string
		tuning persistence.ElevenLabsVoiceSettings
	}{
		{"custom", persistence.ElevenLabsVoiceSettings{SimilarityBoost: .75, Style: .25}},
		{"stability", persistence.ElevenLabsVoiceSettings{Stability: .5, SimilarityBoost: .75, Style: .25}},
		{"speaker boost", persistence.ElevenLabsVoiceSettings{Stability: .5, SimilarityBoost: .75, Style: .25, UseSpeakerBoost: true}},
		{"zero stability", persistence.ElevenLabsVoiceSettings{SimilarityBoost: .75, Style: .25, UseSpeakerBoost: true}},
		{"zero similarity", persistence.ElevenLabsVoiceSettings{Style: .25, UseSpeakerBoost: true}},
		{"zero style", persistence.ElevenLabsVoiceSettings{UseSpeakerBoost: true}},
		{"boost off", persistence.ElevenLabsVoiceSettings{}},
	} {
		before := calls.Load()
		p.ElevenLabs = &tc.tuning
		s.CloudProfiles["elevenlabs"] = p
		if err := m.SaveSettings(ctx, s); err != nil {
			t.Fatal(tc.name, err)
		}
		read(false)
		read(true)
		if calls.Load() != before+1 {
			t.Fatalf("%s should synthesize exactly once", tc.name)
		}
	}
	p.ElevenLabs.Style = 1.01
	if validateCloudProfile("elevenlabs", p) == nil {
		t.Fatal("accepted out-of-range style")
	}
	p.ElevenLabs.Style = 0
	p.ModelID = "eleven_v3"
	if validateCloudProfile("elevenlabs", p) == nil {
		t.Fatal("accepted incompatible tuning")
	}
	p.ModelID = "auto"
	if validateCloudProfile("anytospeech", p) == nil {
		t.Fatal("accepted another provider's tuning")
	}
}

func TestAnyToSpeechPlaybackRateReusesOriginalAudio(t *testing.T) {
	ctx := t.Context()
	m, _ := newCloudJobManager(t, nil)
	var calls atomic.Int32
	m.cloud.client = atsFixture(t, atsToolList, func(name string, args map[string]string) string {
		calls.Add(1)
		if name != "speech_synthesize" || len(args) != 2 || args["voice_id"] != "Kore" || args["text"] != "Sample" {
			t.Error("unexpected synthesis parameters")
		}
		return `{"content":[{"type":"audio","data":"` + base64.StdEncoding.EncodeToString(fixtureWave()) + `"}]}`
	}, func(string) *http.Response {
		return atsReply(200, `{"voices":[{"id":"Kore","displayName":"Kore","language":"en"}]}`)
	})
	if _, err := m.Connect(ctx, "anytospeech", "fixture-key", true); err != nil {
		t.Fatal(err)
	}
	for i, speed := range []float64{.5, 2} {
		p := CloudProfile{ModelID: "auto", VoiceID: "Kore", Speed: speed}
		job, err := m.Start(ctx, "reader", Request{Provider: "anytospeech", CloudPreview: &p, Text: "Sample"})
		if err != nil || job.PlaybackRate != speed || job.Cached != (i > 0) {
			t.Fatal("unexpected playback rate or cache result", err)
		}
		if _, err := m.WaitForAudio(ctx, "reader", job.ID); err != nil {
			t.Fatal(err)
		}
	}
	if calls.Load() != 1 {
		t.Fatal("changing playback speed repeated synthesis")
	}
}

func TestElevenV3PlaybackRateSeparatesActiveJobsButReusesCachedAudio(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ready := make(chan struct{})
	var calls atomic.Int32
	m, _ := newCloudJobManager(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		select {
		case <-ready:
			return speechProviderReply("audio/pcm", "\x10\x00")
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	})
	enableCloudReading(t, m)
	preview := func(speed float64) JobStatus {
		t.Helper()
		p := CloudProfile{ModelID: "eleven_v3", VoiceID: "base", Speed: speed}
		job, err := m.Start(ctx, "reader", Request{Provider: "elevenlabs", CloudPreview: &p, Text: "Sample"})
		if err != nil {
			t.Fatal(err)
		}
		return job
	}
	first := preview(.8)
	if again := preview(.8); again.ID != first.ID {
		t.Fatal("identical preview did not join active synthesis")
	}
	second := preview(1.2)
	if first.ID == second.ID || first.PlaybackRate != .8 || second.PlaybackRate != 1.2 {
		t.Fatal("changing playback rate reused an active job")
	}
	if err := m.Stop(ctx, "reader", first.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("late stop found the old job", err)
	}
	close(ready)
	if _, err := m.WaitForAudio(ctx, "reader", second.ID); err != nil {
		t.Fatal(err)
	}
	before := calls.Load()
	cached := preview(1)
	if _, err := m.WaitForAudio(ctx, "reader", cached.ID); err != nil || !cached.Cached || cached.PlaybackRate != 1 || calls.Load() != before {
		t.Fatal("completed audio was not reused at the new rate", err)
	}
}
