package speech

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/tokenfunplus/cove/services/local-service/internal/credentials"
	"github.com/tokenfunplus/cove/services/local-service/internal/downloadnetwork"
	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
)

type CloudProfile = persistence.CloudSpeechProfile

type CloudProvider struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Models        []string `json:"models"`
	MinSpeed      float64  `json:"min_speed"`
	MaxSpeed      float64  `json:"max_speed"`
	VoiceRequired bool     `json:"voice_required"`
	Configured    bool     `json:"configured"`
}

var cloudCatalog = []CloudProvider{
	{ID: "elevenlabs", Name: "ElevenLabs", Models: []string{"eleven_flash_v2_5", "eleven_multilingual_v2", "eleven_v3", "eleven_v4", "eleven_v4_turbo"}, MinSpeed: 0.7, MaxSpeed: 1.2, VoiceRequired: true},
	{ID: "anytospeech", Name: "AnyToSpeech", Models: []string{"auto"}, MinSpeed: 0.5, MaxSpeed: 2, VoiceRequired: true},
	{ID: "fish-audio", Name: "Fish Audio", Models: []string{"s3-pro", "s3-pro-free", "s2.1-pro", "s2-pro", "drama-3"}, MinSpeed: 0.5, MaxSpeed: 2},
}

var (
	ErrCloudConfirmation = errors.New("Confirm the selected speech provider before sending text.")
	errSpeechKey         = errors.New("Check the key in Speech settings before using this provider.")
	errSpeechProvider    = errors.New("Choose a supported speech provider.")
)

type cloudSpeech struct {
	client  *http.Client
	secrets credentials.SecretStore
}

// SetCloudCredentials is called once at startup. Native workers and the
// download client never receive cloud credentials.
func (m *Manager) SetCloudCredentials(store credentials.SecretStore) {
	m.cloud = cloudSpeech{secrets: store, client: &http.Client{
		Transport:     downloadnetwork.SystemTransport(),
		Timeout:       60 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func cloudProvider(id string) (CloudProvider, error) {
	for _, p := range cloudCatalog {
		if p.ID == id {
			return p, nil
		}
	}
	return CloudProvider{}, errSpeechProvider
}

func speechAccount(id string) string { return "cove-speech/" + id }

func (c *cloudSpeech) hasKey(ctx context.Context, id string) (bool, error) {
	if c.secrets == nil {
		return false, nil
	}
	return c.secrets.Exists(ctx, speechAccount(id))
}

func (c *cloudSpeech) configured(ctx context.Context, id string) bool {
	ok, err := c.hasKey(ctx, id)
	return err == nil && ok
}

func (m *Manager) CloudProviders(ctx context.Context) []CloudProvider {
	if m.cloud.secrets == nil {
		return nil
	}
	out := slices.Clone(cloudCatalog)
	for i := range out {
		out[i].Configured = m.cloud.configured(ctx, out[i].ID)
	}
	return out
}

func validateCloudSettings(s *persistence.SpeechSettings) error {
	if s.Provider != "" {
		if _, ok := s.CloudProfiles[s.Provider]; !ok {
			return errors.New("Choose a voice and model before enabling cloud speech.")
		}
	}
	for id, profile := range s.CloudProfiles {
		if err := validateCloudProfile(id, profile); err != nil {
			return err
		}
	}
	return nil
}

// These voices use the original audio for export and change pace in the player.
func localPlaybackSpeed(provider, model string) bool {
	return provider == "anytospeech" || (provider == "elevenlabs" && model == "eleven_v3")
}

func validateCloudProfile(id string, profile CloudProfile) error {
	p, err := cloudProvider(id)
	if err != nil {
		return err
	}
	if !slices.Contains(p.Models, profile.ModelID) || math.IsNaN(profile.Speed) || profile.Speed < p.MinSpeed || profile.Speed > p.MaxSpeed {
		return errors.New("Choose a model and speed supported by this speech provider.")
	}
	if v := profile.ElevenLabs; v != nil {
		if id != "elevenlabs" || (profile.ModelID != "eleven_flash_v2_5" && profile.ModelID != "eleven_multilingual_v2") {
			return errors.New("Custom voice settings require ElevenLabs Flash v2.5 or Multilingual v2.")
		}
		for _, value := range []float64{v.Stability, v.SimilarityBoost, v.Style} {
			if math.IsNaN(value) || value < 0 || value > 1 {
				return errors.New("ElevenLabs voice settings must be between 0 and 1.")
			}
		}
	}
	if profile.Latency != "" && (id != "fish-audio" || !slices.Contains([]string{"normal", "balanced", "low"}, profile.Latency)) {
		return errors.New("Choose a supported Fish Audio latency setting.")
	}
	if profile.ModelID == "s3-pro-free" && (profile.Speed != 1 || profile.Latency == "low") {
		return errors.New("S3 Pro Free requires normal speed and balanced or normal latency.")
	}
	validVoice := func(v string) bool {
		if looksLikeSpeechKey(v) {
			return false
		}
		if id == "elevenlabs" || id == "fish-audio" {
			return speechVoiceID.MatchString(v)
		}
		return v != "" && len(v) <= 160 && strings.TrimSpace(v) == v && v != "." && v != ".." && !strings.ContainsAny(v, "/\\?#%") && !strings.ContainsFunc(v, unicode.IsControl)
	}
	if (profile.VoiceID != "" || p.VoiceRequired) && !validVoice(profile.VoiceID) {
		return errors.New("Choose a voice or enter a valid voice ID.")
	}
	for lang, voice := range profile.LanguageVoices {
		if (lang != "en" && lang != "zh" && lang != "ja") || !validVoice(voice) {
			return errors.New("Check the language voice overrides.")
		}
	}
	return nil
}

func (c *cloudSpeech) getKey(ctx context.Context, id string) (credentials.Secret, error) {
	if c.secrets == nil {
		return credentials.Secret{}, errSpeechKey
	}
	return c.secrets.Get(ctx, speechAccount(id))
}

// Connect validates a candidate against its own provider before replacing
// anything. Empty keys test the stored connection and refresh the voice list.
func (m *Manager) Connect(ctx context.Context, id, key string, save bool) ([]Voice, error) {
	if _, err := cloudProvider(id); err != nil {
		return nil, err
	}
	if m.cloud.secrets == nil || save && key == "" || len(key) > 4096 || strings.ContainsFunc(key, func(r rune) bool { return r < 33 || r > 126 }) {
		return nil, errSpeechKey
	}
	var previous credentials.Secret
	if key == "" || save {
		var err error
		previous, err = m.cloud.getKey(ctx, id)
		if err != nil && !(save && errors.Is(err, credentials.ErrSecretNotFound)) {
			return nil, errSpeechKey
		}
		if key == "" {
			key = previous.Value
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var voices []Voice
	var err error
	switch {
	case id == "anytospeech":
		voices, err = anyToSpeechVoices(ctx, m.cloud.client, key)
	case id == "fish-audio" && save:
		// Voice browsing is optional. A valid TTS key can be used with a
		// private reference ID even if the public catalog is unavailable.
		_, err = fishVoiceAccess(ctx, m.cloud.client, key)
	default:
		voices, err = providerVoices(ctx, m.cloud.client, id, key)
	}
	if err != nil {
		return nil, err
	}
	if save {
		m.operations.Lock()
		defer m.operations.Unlock()
		// Validation can overlap a removal and a fresh connection. A newly
		// created Keychain account can reuse the previous version number.
		current, readErr := m.cloud.getKey(ctx, id)
		if readErr != nil && !errors.Is(readErr, credentials.ErrSecretNotFound) {
			return nil, errSpeechKey
		}
		if current != previous {
			return nil, errors.New("The speech key changed during validation. Check Speech settings and try again.")
		}
		// A running job holds its key and provider session for all passages.
		// Stop it before switching accounts, preserving completed downloads.
		if previous.Value != key {
			if err = m.revokeApproval(ctx, id, previous.Value != ""); err != nil {
				return nil, err
			}
			defer m.purgeAudio(func(k cacheKey) bool { return k.provider == id })
			if err = m.cancelMatching(ctx, func(j *Job) bool {
				return j.Provider == id && (j.State == "preparing" || j.State == "generating")
			}); err != nil {
				return nil, errors.New("Could not stop the current reading.")
			}
			if err = m.cloud.secrets.ReplaceAfterValidation(ctx, speechAccount(id), previous.Version, credentials.Secret{Value: key}); err != nil {
				return nil, errors.New("Could not save the speech key. Check Keychain access and try again.")
			}
		}
	}
	if voices == nil {
		voices = []Voice{}
	}
	return voices, nil
}

func (m *Manager) RemoveKey(ctx context.Context, id string) error {
	if _, err := cloudProvider(id); err != nil {
		return err
	}
	if m.cloud.secrets == nil {
		return errSpeechKey
	}
	m.operations.Lock()
	defer m.operations.Unlock()
	if err := m.revokeApproval(ctx, id, true); err != nil {
		return err
	}
	defer m.purgeAudio(func(k cacheKey) bool { return k.provider == id })
	if err := m.cancelMatching(ctx, func(j *Job) bool { return j.Provider == id }); err != nil {
		return errors.New("Could not stop the current reading.")
	}
	if err := m.cloud.secrets.Delete(ctx, speechAccount(id)); err != nil && !errors.Is(err, credentials.ErrSecretNotFound) {
		return errors.New("Could not remove the speech key from Keychain.")
	}
	return nil
}

// Revoke before changing Keychain. If either write fails, a different
// account cannot inherit permission from a previous successful connection.
// The caller holds operations throughout both writes.
func (m *Manager) revokeApproval(ctx context.Context, id string, changed bool) error {
	failed := errors.New("Could not reset cloud speech approval. The speech key was not changed.")
	if m.store == nil {
		if changed {
			return failed
		}
		return nil
	}
	settings, err := m.Settings(ctx)
	if err != nil {
		return failed
	}
	profile, ok := settings.CloudProfiles[id]
	if !changed && !profile.SkipAnswerConfirmation && !profile.AutoReadApproved {
		return nil
	}
	if ok {
		profile.SkipAnswerConfirmation = false
		profile.AutoReadApproved = false
		settings.CloudProfiles[id] = profile
	}
	if settings.Provider == id {
		settings.AutoRead = "off"
	}
	// An older, open Settings form can still contain the previous grants.
	// Keep a random, non-secret revision independent of the key itself.
	var revision [16]byte
	if _, err := rand.Read(revision[:]); err != nil {
		return failed
	}
	if settings.ApprovalRevisions == nil {
		settings.ApprovalRevisions = make(map[string]string)
	}
	settings.ApprovalRevisions[id] = hex.EncodeToString(revision[:])
	if err := m.store.SaveSpeechSettings(ctx, settings); err != nil {
		return failed
	}
	return nil
}
