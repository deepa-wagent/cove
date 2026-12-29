package speech

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

const (
	elevenAPI = "https://api.elevenlabs.io"
	fishAPI   = "https://api.fish.audio"
)

var (
	speechVoiceID        = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	errVoiceList         = errors.New("The speech provider returned an invalid voice list.")
	errSpeechData        = errors.New("The speech provider returned invalid audio.")
	errSpeechSize        = errors.New("The speech provider response exceeds the size limit.")
	errSpeechInterrupted = errors.New("The speech provider ended its response early. Try again.")
)

// Keep both providers on 24 kHz mono PCM16 so passages can share one WAV export.
func providerStream(ctx context.Context, client *http.Client, providerID, key string, profile CloudProfile, text string, receive func([]byte) error) error {
	var endpoint string
	body := map[string]any{"text": text}
	switch providerID {
	case "elevenlabs":
		if !speechVoiceID.MatchString(profile.VoiceID) {
			return errors.New("Choose an ElevenLabs voice or enter its ID.")
		}
		endpoint = elevenAPI + "/v1/text-to-speech/" + profile.VoiceID + "/stream?output_format=pcm_24000"
		body["model_id"] = profile.ModelID
		if !localPlaybackSpeed(providerID, profile.ModelID) {
			settings := map[string]any{"speed": profile.Speed}
			if v := profile.ElevenLabs; v != nil {
				settings["stability"] = v.Stability
				settings["similarity_boost"] = v.SimilarityBoost
				settings["style"] = v.Style
				settings["use_speaker_boost"] = v.UseSpeakerBoost
			}
			body["voice_settings"] = settings
		}
	case "fish-audio":
		endpoint = fishAPI + "/v1/tts"
		body["format"] = "pcm"
		body["sample_rate"] = 24000
		if profile.Latency != "" {
			body["latency"] = profile.Latency
		}
		body["prosody"] = map[string]float64{"speed": profile.Speed}
		if profile.VoiceID != "" {
			body["reference_id"] = profile.VoiceID
		}
	default:
		return errSpeechProvider
	}
	data, err := json.Marshal(body)
	if err != nil {
		return errors.New("Check the speech settings and try again.")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return errors.New("Could not prepare the speech request.")
	}
	req.Header.Set("Content-Type", "application/json")
	if providerID == "fish-audio" {
		req.Header.Set("model", profile.ModelID)
	}
	const limit = 12 << 20
	return speechResponse(client, req, key, limit, func(data io.Reader) error {
		// The network can split an individual sample at any byte. Keep the
		// unfinished tail until we have a complete playback buffer or EOF.
		const bytesPerSecond = 24000 * 2
		buffer := make([]byte, 2*bytesPerSecond)
		target, used, total := bytesPerSecond/2, 0, 0
		for {
			n, err := data.Read(buffer[used:target])
			if ctx.Err() != nil {
				return ctx.Err()
			}
			used += n
			total += n
			if total > limit {
				return errSpeechSize
			}
			if err != nil && err != io.EOF {
				return errSpeechInterrupted
			}
			if err == io.EOF && (total == 0 || total%2 != 0) {
				return errSpeechData
			}
			if used == target || (err == io.EOF && used > 0) {
				if err := receive(pcm16Wave(buffer[:used], 24000)); err != nil {
					return err
				}
				used, target = 0, len(buffer)
			}
			if err == io.EOF {
				return nil
			}
		}
	})
}

// fishVoiceAccess validates TTS access without synthesizing anything. The
// boolean indicates whether the same key can also browse the voice library.
func fishVoiceAccess(ctx context.Context, client *http.Client, key string) (bool, error) {
	var access struct {
		Scopes []string `json:"effective_scopes"`
	}
	if err := speechCatalog(ctx, client, fishAPI+"/apikey/self", key, &access); err != nil {
		return false, err
	}
	if !slices.Contains(access.Scopes, "tts:write") {
		return false, errors.New("Use a Fish Audio API key with tts:write permission.")
	}
	return slices.Contains(access.Scopes, "models:read"), nil
}

func providerVoices(ctx context.Context, client *http.Client, providerID, key string) ([]Voice, error) {
	voices := []Voice{}
	seen := make(map[string]bool)
	add := func(id, name, language string) {
		if len(voices) >= 100 {
			return
		}
		name = strings.Join(strings.Fields(name), " ")
		if !speechVoiceID.MatchString(id) || seen[id] || name == "" || len(name) > 256 ||
			strings.IndexFunc(name, unicode.IsControl) >= 0 || strings.Contains(id, key) || strings.Contains(name, key) {
			return
		}
		if len(language) > 32 || strings.IndexFunc(language, unicode.IsControl) >= 0 || strings.Contains(language, key) {
			language = ""
		}
		seen[id] = true
		voices = append(voices, Voice{ID: id, Name: name, Language: language})
	}

	switch providerID {
	case "elevenlabs":
		var list struct {
			Voices []struct {
				ID     string `json:"voice_id"`
				Name   string `json:"name"`
				Labels struct {
					Language string `json:"language"`
				} `json:"labels"`
			} `json:"voices"`
		}
		if err := speechCatalog(ctx, client, elevenAPI+"/v2/voices?page_size=100", key, &list); err != nil {
			return nil, err
		}
		if list.Voices == nil {
			return nil, errVoiceList
		}
		for _, v := range list.Voices {
			add(v.ID, v.Name, v.Labels.Language)
		}
	case "fish-audio":
		browse, err := fishVoiceAccess(ctx, client, key)
		if err != nil || !browse {
			return voices, err
		}
		var list struct {
			Items []struct {
				ID        string   `json:"_id"`
				Title     string   `json:"title"`
				Languages []string `json:"languages"`
			} `json:"items"`
		}
		if err := speechCatalog(ctx, client, fishAPI+"/model?sort_by=score&page_size=100", key, &list); err != nil {
			return nil, err
		}
		if list.Items == nil {
			return nil, errVoiceList
		}
		for _, v := range list.Items {
			add(v.ID, v.Title, strings.Join(v.Languages, ", "))
		}
	default:
		return nil, errSpeechProvider
	}
	return voices, nil
}

func speechCatalog(ctx context.Context, client *http.Client, endpoint, key string, target any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return errVoiceList
	}
	const limit = 2 << 20
	return speechResponse(client, req, key, limit, func(body io.Reader) error {
		data, err := io.ReadAll(body)
		if err != nil {
			return errSpeechInterrupted
		}
		if len(data) > limit {
			return errSpeechSize
		}
		if json.Unmarshal(data, target) != nil {
			return errVoiceList
		}
		return nil
	})
}

// The URL, transport errors and provider error bodies can contain private data.
// Only return local diagnostics to the job and the browser.
func speechResponse(client *http.Client, req *http.Request, key string, limit int64, consume func(io.Reader) error) error {
	if err := req.Context().Err(); err != nil {
		return err
	}
	if strings.TrimSpace(key) == "" {
		return errors.New("Enter a speech provider API key.")
	}
	if req.URL.Scheme != "https" || req.URL.User != nil {
		return errSpeechProvider
	}
	switch req.URL.Host {
	case "api.elevenlabs.io":
		req.Header.Set("xi-api-key", key)
	case "api.fish.audio":
		req.Header.Set("Authorization", "Bearer "+key)
	default:
		return errSpeechProvider
	}
	resp, err := client.Do(req)
	if err != nil {
		if req.Context().Err() != nil {
			return req.Context().Err()
		}
		var networkError net.Error
		if errors.As(err, &networkError) && networkError.Timeout() {
			return errors.New("The speech provider timed out. Check your connection and system proxy, then retry.")
		}
		return errors.New("Could not reach the speech provider. Check your connection and system proxy, then retry.")
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return errors.New("Check the speech provider API key and its permissions.")
	case http.StatusPaymentRequired:
		return errors.New("Check your speech provider credits or spending limit.")
	case http.StatusTooManyRequests:
		return errors.New("The speech provider reached a request limit. Try again later.")
	case http.StatusBadRequest, http.StatusNotFound, http.StatusUnprocessableEntity:
		return errors.New("The speech provider rejected the request. Check the model and voice settings.")
	default:
		return errors.New("The speech provider could not complete the request.")
	}
	if req.Method == http.MethodPost {
		contentType, _, _ := strings.Cut(resp.Header.Get("Content-Type"), ";")
		switch strings.ToLower(strings.TrimSpace(contentType)) {
		case "audio/pcm", "audio/x-pcm", "application/octet-stream":
		default:
			return errSpeechData
		}
	}
	if resp.ContentLength > limit {
		return errSpeechSize
	}
	err = consume(io.LimitReader(resp.Body, limit+1))
	if req.Context().Err() != nil {
		return req.Context().Err()
	}
	return err
}
