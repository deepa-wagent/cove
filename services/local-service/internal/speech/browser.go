package speech

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"

	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
)

// BrowserOptions contains only the voice controls needed by a paired panel.
// In particular, desktop approvals, credentials and usage stay on the Mac.
type BrowserOptions struct {
	Selected  string            `json:"selected"`
	Providers []BrowserProvider `json:"providers"`
}

type BrowserProvider struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Model         string         `json:"model"`
	Models        []string       `json:"models"`
	Voice         string         `json:"voice"`
	Voices        []BrowserVoice `json:"voices"`
	Speed         float64        `json:"speed"`
	MinSpeed      float64        `json:"minSpeed"`
	MaxSpeed      float64        `json:"maxSpeed"`
	VoiceRequired bool           `json:"voiceRequired"`
	Revision      string         `json:"revision"`
}

type BrowserVoice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type BrowserChoice struct {
	Provider  string  `json:"provider"`
	Model     string  `json:"model"`
	Voice     string  `json:"voice"`
	Speed     float64 `json:"speed"`
	Revision  string  `json:"revision"`
	Confirmed bool    `json:"confirmed"`
}

var ErrBrowserSpeechChanged = errors.New("Speech settings changed. Review your voice in Ask Cove and try again.")

// Bind the panel to its profile, visible presets, default destination and
// non-secret account revision. No credential is read or hashed.
func browserRevision(s persistence.SpeechSettings, id string) string {
	profile := s.CloudProfiles[id]
	profile.SkipAnswerConfirmation, profile.AutoReadApproved = false, false
	data, err := json.Marshal([]any{id, s.Provider, s.ApprovalRevisions[id], profile, browserVoices(s, id)})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Reading the options never initiates a remote voice lookup. Surface only IDs
// already in the user's settings, with generic labels for language choices.
func browserVoices(s persistence.SpeechSettings, id string) []BrowserVoice {
	voices := []BrowserVoice{}
	seen := map[string]bool{"": true}
	add := func(voice, name string) {
		if !seen[voice] {
			voices = append(voices, BrowserVoice{ID: voice, Name: name})
			seen[voice] = true
		}
	}
	addProfile := func(p CloudProfile) {
		add(p.VoiceID, p.VoiceID)
		add(p.LanguageVoices["en"], "English")
		add(p.LanguageVoices["zh"], "Chinese")
		add(p.LanguageVoices["ja"], "Japanese")
	}
	addProfile(s.CloudProfiles[id])
	for _, preset := range s.Presets {
		if preset.Provider == id && preset.CloudProfile != nil {
			addProfile(*preset.CloudProfile)
		}
	}
	return voices
}

func (m *Manager) BrowserSpeechOptions(ctx context.Context) (BrowserOptions, error) {
	if err := m.operations.LockContext(ctx); err != nil {
		return BrowserOptions{}, err
	}
	defer m.operations.Unlock()
	s, err := m.Settings(ctx)
	if err != nil {
		return BrowserOptions{}, err
	}
	out := BrowserOptions{Providers: []BrowserProvider{}}
	for _, p := range cloudCatalog {
		configured, err := m.cloud.hasKey(ctx, p.ID)
		if err != nil {
			// A partial list would discard the panel's selected voice, which
			// can belong to any configured provider.
			return BrowserOptions{}, errSpeechKey
		}
		if !configured {
			continue
		}
		profile, ok := s.CloudProfiles[p.ID]
		if !ok {
			profile = CloudProfile{ModelID: p.Models[0], Speed: 1}
		}
		if p.ID == s.Provider {
			out.Selected = p.ID
		}
		out.Providers = append(out.Providers, BrowserProvider{
			ID: p.ID, Name: p.Name, Model: profile.ModelID, Models: slices.Clone(p.Models),
			Voice: profile.VoiceID, Voices: browserVoices(s, p.ID), Speed: profile.Speed,
			MinSpeed: p.MinSpeed, MaxSpeed: p.MaxSpeed, VoiceRequired: p.VoiceRequired,
			Revision: browserRevision(s, p.ID),
		})
	}
	return out, nil
}

// This is the only entry point that permits cloud speech for a browser.
// A caller cannot opt into desktop answer permissions or reusable audio.
func (m *Manager) StartBrowserCloud(ctx context.Context, owner, scope, text string, choice BrowserChoice) (JobStatus, error) {
	return m.start(ctx, owner, Request{
		ConversationID: scope, Text: text, RenderedText: true, PreserveOtherReadings: true,
	}, &choice)
}

func (choice BrowserChoice) authorize(s persistence.SpeechSettings, input *Request) error {
	if !choice.Confirmed || choice.Provider == "" || choice.Revision == "" {
		return ErrCloudConfirmation
	}
	if choice.Revision != browserRevision(s, choice.Provider) {
		return ErrBrowserSpeechChanged
	}
	// Honor the exact voice approved in the panel for the entire reading.
	// Keep compatible quality settings without inheriting language overrides.
	saved := s.CloudProfiles[choice.Provider]
	profile := CloudProfile{ModelID: choice.Model, VoiceID: choice.Voice, Speed: choice.Speed, Latency: saved.Latency}
	if saved.ModelID == choice.Model && saved.VoiceID == choice.Voice {
		profile.ElevenLabs = saved.ElevenLabs
	}
	if choice.Model == "s3-pro-free" && profile.Latency == "low" {
		profile.Latency = "balanced"
	}
	if err := validateCloudProfile(choice.Provider, profile); err != nil {
		return err
	}
	input.Provider, input.CloudPreview = choice.Provider, &profile
	return nil
}
