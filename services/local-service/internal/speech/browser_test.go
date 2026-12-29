package speech

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tokenfunplus/cove/services/local-service/internal/credentials"
	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
)

func TestBrowserSpeechOptionsAndFishReading(t *testing.T) {
	ctx := t.Context()
	m, secrets := newCloudJobManager(t, nil)
	const samples = "\x10\x00\x20\x00"
	var calls atomic.Int32
	m.cloud.client.Transport = voiceTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.Method != http.MethodPost || r.URL.String() != fishAPI+"/v1/tts" ||
			r.Header.Get("Authorization") != "Bearer fish-fixture" || r.Header.Get("model") != "s2.1-pro" {
			t.Error("Unexpected provider, credential, model or remote voice lookup.")
		}
		var got, want map[string]any
		expected := `{"text":"\u4e2d","reference_id":"panel","format":"pcm","sample_rate":24000,"latency":"low","prosody":{"speed":1.1}}`
		if json.NewDecoder(r.Body).Decode(&got) != nil || json.Unmarshal([]byte(expected), &want) != nil || !reflect.DeepEqual(got, want) {
			t.Error("Only the reviewed text and voice should reach Fish Audio.")
		}
		return speechProviderReply("audio/pcm", samples)
	})
	if err := secrets.ReplaceAfterValidation(ctx, speechAccount("fish-audio"), 0, credentials.Secret{Value: "fish-fixture"}); err != nil {
		t.Fatal(err)
	}
	s := DefaultSettings()
	s.Provider = "fish-audio"
	s.CloudProfiles = map[string]CloudProfile{
		"fish-audio": {
			ModelID: "s3-pro", VoiceID: "mac", Speed: 1.2, Latency: "low",
			LanguageVoices:         map[string]string{"zh": "chinese", "en": "mac"},
			SkipAnswerConfirmation: true, AutoReadApproved: true,
		},
		"anytospeech": {ModelID: "auto", VoiceID: "unconfigured", Speed: 1},
	}
	s.Presets = []persistence.SpeechPreset{{
		ID: "preset", Name: "Private label", Provider: "fish-audio", ModelID: "s2-pro",
		CloudProfile: &CloudProfile{ModelID: "s2-pro", VoiceID: "saved", Speed: 1},
	}}
	if err := m.SaveSettings(ctx, s); err != nil {
		t.Fatal(err)
	}
	options, err := m.BrowserSpeechOptions(ctx)
	if err != nil || options.Selected != "fish-audio" || len(options.Providers) != 1 {
		t.Fatal("Only connected providers should be listed.", err)
	}
	p := options.Providers[0]
	if p.ID != "fish-audio" || p.Revision == "" || p.Speed != 1.2 || p.Model != "s3-pro" || p.Voice != "mac" ||
		len(p.Voices) != 3 || p.Voices[1].ID != "chinese" || p.Voices[2].ID != "saved" || calls.Load() != 0 {
		t.Fatal("Incorrect or incomplete local voice projection.")
	}
	data, err := json.Marshal(options)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"fixture", "skip_answer", "auto_read", "Private label", "unconfigured"} {
		if bytes.Contains(data, []byte(private)) {
			t.Fatal("A private desktop field was exposed to the extension.")
		}
	}
	choice := BrowserChoice{Provider: p.ID, Model: "s2.1-pro", Voice: "panel", Speed: 1.1, Revision: p.Revision}
	if _, err := m.StartBrowserCloud(ctx, "chrome/test", "test", "sample", choice); !errors.Is(err, ErrCloudConfirmation) {
		t.Fatal("Desktop approvals cannot authorize browser text.", err)
	}
	choice.Confirmed = true
	job, err := m.StartBrowserCloud(ctx, "chrome/test", "test", "\u4e2d", choice)
	if err != nil || job.Cached || job.Provider != p.ID || job.PlaybackRate != 1 {
		t.Fatal("Browser job did not honor the reviewed destination.", err)
	}
	wav, err := m.WaitForAudio(ctx, "chrome/test", job.ID)
	if err != nil || !bytes.Equal(wav, pcm16Wave([]byte(samples), 24000)) || calls.Load() != 1 {
		t.Fatal("Expected one playable WAV from one provider call.", err)
	}
	if err := m.Stop(ctx, "chrome/test", job.ID); err != nil || len(m.cache) != 0 {
		t.Fatal("Browser audio must not enter the desktop cache.", err)
	}
	after, err := m.Settings(ctx)
	if err != nil || !reflect.DeepEqual(after, s) {
		t.Fatal("Browser voice changes affected desktop preferences.", err)
	}
	s.Presets[0].Name = "Renamed"
	if browserRevision(s, p.ID) != p.Revision {
		t.Fatal("A private preset label changed the browser options.")
	}
	s.Presets = nil
	if err := m.SaveSettings(ctx, s); err != nil {
		t.Fatal(err)
	}
	stale := choice
	stale.Voice = "saved"
	if _, err := m.StartBrowserCloud(ctx, "chrome/test", "test", "sample", stale); !errors.Is(err, ErrBrowserSpeechChanged) {
		t.Fatal("The panel kept a removed preset voice.", err)
	}
	choice.Revision = browserRevision(s, p.ID)
	s.Provider = ""
	if err := m.SaveSettings(ctx, s); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartBrowserCloud(ctx, "chrome/test", "test", "sample", choice); !errors.Is(err, ErrBrowserSpeechChanged) {
		t.Fatal("The old panel outlived a destination change.", err)
	}
}

type unavailableSpeechStore struct {
	credentials.SecretStore
	unavailable string
}

func (s unavailableSpeechStore) Exists(ctx context.Context, account string) (bool, error) {
	if account == s.unavailable {
		return false, errors.New("private store error")
	}
	return s.SecretStore.Exists(ctx, account)
}

func TestBrowserSpeechUnavailableKeychain(t *testing.T) {
	ctx := t.Context()
	m, secrets := newCloudJobManager(t, nil)
	enableCloudReading(t, m)
	if err := secrets.ReplaceAfterValidation(ctx, speechAccount("fish-audio"), 0, credentials.Secret{Value: "fish-fixture"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"elevenlabs", "fish-audio"} {
		m.cloud.secrets = unavailableSpeechStore{secrets, speechAccount(id)}
		options, err := m.BrowserSpeechOptions(ctx)
		if !errors.Is(err, errSpeechKey) || len(options.Providers) != 0 {
			t.Fatalf("A failed %s lookup returned a partial voice list or hid the error.", id)
		}
	}
	m.cloud.secrets = secrets
	options, err := m.BrowserSpeechOptions(ctx)
	if err != nil || options.Selected != "elevenlabs" || len(options.Providers) != 2 {
		t.Fatal("Expected only the two configured providers after Keychain recovery.", err)
	}
}

func confirmedBrowserChoice(t *testing.T, m *Manager) BrowserChoice {
	t.Helper()
	options, err := m.BrowserSpeechOptions(t.Context())
	if err != nil || len(options.Providers) != 1 {
		t.Fatal("Missing speech provider.", err)
	}
	p := options.Providers[0]
	return BrowserChoice{Confirmed: true, Provider: p.ID, Model: p.Model, Voice: p.Voice, Speed: p.Speed, Revision: p.Revision}
}

func TestBrowserSpeechSettingsWhileReading(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	started := make(chan struct{})
	m, _ := newCloudJobManager(t, func(r *http.Request) (*http.Response, error) {
		close(started)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	enableCloudReading(t, m)
	s, err := m.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s.Provider = ""
	if err := m.SaveSettings(ctx, s); err != nil {
		t.Fatal(err)
	}
	choice := confirmedBrowserChoice(t, m)
	job, err := m.StartBrowserCloud(ctx, "chrome/one", "test", "Sample.", choice)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("The provider did not start.")
	}
	for _, volume := range []float64{s.Volume, 0.5} {
		s.Volume = volume
		if err := m.SaveSettings(ctx, s); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Status("chrome/one", job.ID); err != nil {
			t.Fatal("Saving desktop preferences interrupted a panel override.", err)
		}
	}
	s.Provider = choice.Provider
	if err := m.SaveSettings(ctx, s); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Status("chrome/one", job.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("Changing the default destination did not revoke the old reading.")
	}
}

func TestBrowserSpeechBatchesCompletePassage(t *testing.T) {
	ctx := t.Context()
	text := "First sentence. " + strings.Repeat("word ", 40) + "end."
	var calls atomic.Int32
	m, _ := newCloudJobManager(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		var body struct{ Text string }
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.Text != text {
			t.Error("The provider did not receive the complete selection.")
		}
		return speechProviderReply("audio/pcm", "\x10\x00\x20\x00")
	})
	enableCloudReading(t, m)
	job, err := m.StartBrowserCloud(ctx, "chrome/one", "test", text, confirmedBrowserChoice(t, m))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.WaitForAudio(ctx, "chrome/one", job.ID); err != nil || calls.Load() != 1 {
		t.Fatal("Expected one request for a selection within the provider limit.", calls.Load(), err)
	}
}

func TestBrowserSpeechRejectsInvalidAndStaleChoices(t *testing.T) {
	ctx := t.Context()
	m, _ := newCloudJobManager(t, nil)
	enableCloudReading(t, m)
	choice := confirmedBrowserChoice(t, m)
	read := func(c BrowserChoice) error {
		_, err := m.StartBrowserCloud(ctx, "chrome/test", "test", "sample", c)
		return err
	}
	for _, change := range []func(*BrowserChoice){
		func(c *BrowserChoice) { c.Provider = "fish-audio" },
		func(c *BrowserChoice) { c.Revision = "" },
		func(c *BrowserChoice) { c.Model = "unknown" },
		func(c *BrowserChoice) { c.Voice = "" },
		func(c *BrowserChoice) { c.Voice = "sk-fixture" },
		func(c *BrowserChoice) { c.Speed = 1.3 },
	} {
		bad := choice
		change(&bad)
		if err := read(bad); err == nil {
			t.Fatal("An invalid browser choice started a paid job.")
		}
	}
	if _, err := m.Connect(ctx, "elevenlabs", "rotated-fixture", true); err != nil {
		t.Fatal(err)
	}
	if err := read(choice); !errors.Is(err, ErrBrowserSpeechChanged) {
		t.Fatal("The old panel outlived key rotation.", err)
	}
	if err := m.RemoveKey(ctx, "elevenlabs"); err != nil {
		t.Fatal(err)
	}
	options, err := m.BrowserSpeechOptions(ctx)
	if err != nil || options.Selected != "" || len(options.Providers) != 0 {
		t.Fatal("Removed providers should no longer be visible.", err)
	}
}

func TestBrowserSpeechCancellationAndOwnership(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	started := make(chan struct{})
	stopped := make(chan struct{})
	var calls atomic.Int32
	m, _ := newCloudJobManager(t, func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) != 1 {
			return nil, errors.New("Unexpected second speech request.")
		}
		close(started)
		<-r.Context().Done()
		close(stopped)
		return nil, r.Context().Err()
	})
	enableCloudReading(t, m)
	s, err := m.Settings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s.AutoRead = "completed"
	profile := s.CloudProfiles[s.Provider]
	profile.AutoReadApproved = true
	s.CloudProfiles[s.Provider] = profile
	if err := m.SaveSettings(ctx, s); err != nil {
		t.Fatal(err)
	}
	choice := confirmedBrowserChoice(t, m)
	choice.Model, choice.Speed = "eleven_v3", 1.2
	panel, disconnect := context.WithCancel(ctx)
	defer disconnect()
	job, err := m.StartBrowserCloud(panel, "chrome/one", "test", strings.Repeat("x", 650), choice)
	if err != nil || job.PlaybackRate != choice.Speed {
		t.Fatal("Eleven v3 must apply the selected speed in the player.", err)
	}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("The first passage did not start.")
	}
	if _, err := m.StartBrowserCloud(ctx, "chrome/two", "test", "Other window", choice); err == nil {
		t.Fatal("A second panel interrupted an active reading.")
	}
	if err := m.Stop(ctx, "chrome/two", job.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("A different window could stop the reading.")
	}
	auto := Request{UseDefault: true, Answer: true, Auto: true, Text: "New answer.", Provider: s.Provider, ApprovalRevision: s.ApprovalRevisions[s.Provider]}
	if _, err := m.Start(ctx, "desktop", auto); err == nil {
		t.Fatal("Automatic speech interrupted the active browser reading.")
	}
	disconnect()
	select {
	case <-stopped:
	case <-ctx.Done():
		t.Fatal("Panel disconnect did not reach the provider.")
	}
	if err := m.Stop(ctx, "chrome/one", job.ID); err != nil {
		t.Fatal(err)
	}
}

func TestBrowserSpeechStopWhileSettingsBusy(t *testing.T) {
	m, _ := newCloudJobManager(t, func(*http.Request) (*http.Response, error) {
		return speechProviderReply("audio/pcm", "\x10\x00\x20\x00")
	})
	enableCloudReading(t, m)
	ctx := t.Context()
	job, err := m.StartBrowserCloud(ctx, "chrome/one", "test", "Sample.", confirmedBrowserChoice(t, m))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.WaitForAudio(ctx, "chrome/one", job.ID); err != nil {
		t.Fatal(err)
	}
	m.operations.Lock()
	cleanup, cancel := context.WithTimeout(ctx, 25*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- m.Stop(cleanup, "chrome/one", job.ID) }()
	select {
	case err = <-done:
		m.operations.Unlock()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal("Stop did not honor its cleanup deadline.", err)
		}
	case <-time.After(time.Second):
		m.operations.Unlock()
		t.Fatal("Stop waited for unrelated speech settings after its deadline.")
	}
	if _, err := m.Status("chrome/one", job.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("Timed-out cleanup left browser audio accessible.")
	}
	if err := m.Stop(ctx, "chrome/one", job.ID); err != nil {
		t.Fatal("Could not retry cleanup.", err)
	}
}
