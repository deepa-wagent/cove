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
	s.Provider = ""
	if err := m.SaveSettings(ctx, s); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartBrowserCloud(ctx, "chrome/test", "test", "sample", choice); !errors.Is(err, ErrBrowserSpeechChanged) {
		t.Fatal("The old panel outlived a destination change.", err)
	}
}

func TestBrowserSpeechRejectsInvalidAndStaleChoices(t *testing.T) {
	ctx := t.Context()
	m, _ := newCloudJobManager(t, nil)
	enableCloudReading(t, m)
	options, err := m.BrowserSpeechOptions(ctx)
	if err != nil || len(options.Providers) != 1 {
		t.Fatal("Missing speech provider.", err)
	}
	choice := BrowserChoice{Confirmed: true, Provider: "elevenlabs", Model: "eleven_v3", Voice: "valid", Speed: 1, Revision: options.Providers[0].Revision}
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
	options, err = m.BrowserSpeechOptions(ctx)
	if err != nil || options.Selected != "" || len(options.Providers) != 0 {
		t.Fatal("Removed providers should no longer be visible.", err)
	}
}

func TestBrowserSpeechCancellationAndOwnership(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	started := make(chan struct{})
	stopped := make(chan struct{})
	m, _ := newCloudJobManager(t, func(r *http.Request) (*http.Response, error) {
		close(started)
		<-r.Context().Done()
		close(stopped)
		return nil, r.Context().Err()
	})
	enableCloudReading(t, m)
	options, err := m.BrowserSpeechOptions(ctx)
	if err != nil || len(options.Providers) != 1 {
		t.Fatal("Missing speech provider.", err)
	}
	p := options.Providers[0]
	choice := BrowserChoice{Confirmed: true, Provider: p.ID, Model: "eleven_v3", Voice: p.Voice, Speed: 1.2, Revision: p.Revision}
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
