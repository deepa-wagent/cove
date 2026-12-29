package speech

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tokenfunplus/cove/services/local-service/internal/credentials"
)

type voiceTransport func(*http.Request) (*http.Response, error)

func (f voiceTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func speechProviderReply(mime, body string) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {mime}},
		Body: io.NopCloser(strings.NewReader(body)),
	}, nil
}

func providerWave(ctx context.Context, client *http.Client, id, key string, profile CloudProfile, text string) ([]byte, error) {
	var waves [][]byte
	err := providerStream(ctx, client, id, key, profile, text, func(wave []byte) error {
		waves = append(waves, wave)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return joinWaves(waves)
}

func TestSpeechProviderPCMContracts(t *testing.T) {
	for _, tc := range []struct {
		id, voice, model, endpoint, body string
	}{
		{"elevenlabs", "voice_1", "eleven_flash_v2_5", "https://api.elevenlabs.io/v1/text-to-speech/voice_1/stream?output_format=pcm_24000",
			`{"text":"sample","model_id":"eleven_flash_v2_5","voice_settings":{"speed":1.1}}`},
		{"elevenlabs", "voice_1", "eleven_v3", "https://api.elevenlabs.io/v1/text-to-speech/voice_1/stream?output_format=pcm_24000",
			`{"text":"sample","model_id":"eleven_v3"}`},
		{"fish-audio", "voice_2", "s3-pro", "https://api.fish.audio/v1/tts",
			`{"text":"sample","reference_id":"voice_2","format":"pcm","sample_rate":24000,"prosody":{"speed":1.1}}`},
		{"fish-audio", "", "s2.1-pro", "https://api.fish.audio/v1/tts",
			`{"text":"sample","format":"pcm","sample_rate":24000,"prosody":{"speed":1.1}}`},
	} {
		t.Run(tc.model, func(t *testing.T) {
			const samples = "\x01\x02\x03\x04"
			calls := 0
			client := &http.Client{Transport: voiceTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Method != http.MethodPost || r.URL.String() != tc.endpoint || r.Header.Get("Content-Type") != "application/json" {
					t.Fatal("unexpected destination or content type")
				}
				if tc.id == "elevenlabs" {
					if r.Header.Get("xi-api-key") != "fixture" || r.Header.Get("Authorization") != "" || r.Header.Get("model") != "" {
						t.Fatal("incorrect ElevenLabs headers")
					}
				} else if r.Header.Get("Authorization") != "Bearer fixture" || r.Header.Get("xi-api-key") != "" || r.Header.Get("model") != tc.model {
					t.Fatal("incorrect Fish Audio headers")
				}
				var got, want map[string]any
				if json.NewDecoder(r.Body).Decode(&got) != nil || json.Unmarshal([]byte(tc.body), &want) != nil || !reflect.DeepEqual(got, want) {
					t.Fatal("unexpected synthesis fields")
				}
				return speechProviderReply("audio/pcm; rate=24000", samples)
			})}
			profile := CloudProfile{ModelID: tc.model, VoiceID: tc.voice, Speed: 1.1}
			wave, err := providerWave(t.Context(), client, tc.id, "fixture", profile, "sample")
			if err != nil || calls != 1 {
				t.Fatal("unexpected synthesis result", calls, err)
			}
			normalized, err := normalizeWave(wave)
			if err != nil || !bytes.Equal(wave, normalized) || binary.LittleEndian.Uint32(wave[24:]) != 24000 || string(wave[44:]) != samples {
				t.Fatal("PCM samples did not round-trip through the WAV export", err)
			}
		})
	}
}

func TestSpeechProviderCatalogUsesOnlyBoundedVoiceFields(t *testing.T) {
	calls := 0
	client := &http.Client{Transport: voiceTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != http.MethodGet || r.Body != nil || r.URL.Scheme != "https" {
			t.Fatal("connection checks must not issue synthesis requests")
		}
		switch r.URL.Host {
		case "api.elevenlabs.io":
			if r.Header.Get("xi-api-key") != "fixture" || r.URL.Path != "/v2/voices" || r.URL.Query().Get("page_size") != "100" {
				t.Fatal("unexpected ElevenLabs catalog request")
			}
			return speechProviderReply("application/json", `{"voices":[
				{"voice_id":"a","name":"Anne","labels":{"language":"en"},"description":"unused"},
				{"voice_id":"a","name":"duplicate"},
				{"voice_id":"b","name":"fixture"},
				{"voice_id":"../invalid","name":"bad path"}
			]}`)
		case "api.fish.audio":
			if r.Header.Get("Authorization") != "Bearer fixture" {
				t.Fatal("missing Fish Audio authorization")
			}
			if r.URL.Path == "/apikey/self" {
				return speechProviderReply("application/json", `{"effective_scopes":["tts:write","models:read"]}`)
			}
			if r.URL.Path != "/model" || r.URL.Query().Get("page_size") != "100" {
				t.Fatal("unexpected Fish Audio catalog request")
			}
			return speechProviderReply("application/json", `{"items":[{"_id":"b","title":"Bert","languages":["en","zh"]}]}`)
		default:
			t.Fatal("non-provider catalog destination")
			return nil, nil
		}
	})}
	for providerID, want := range map[string]Voice{
		"elevenlabs": {ID: "a", Name: "Anne", Language: "en"},
		"fish-audio": {ID: "b", Name: "Bert", Language: "en, zh"},
	} {
		got, err := providerVoices(t.Context(), client, providerID, "fixture")
		if err != nil || len(got) != 1 || got[0] != want {
			t.Fatal("invalid provider voice projection", providerID, err)
		}
	}
	if calls != 3 {
		t.Fatal("incorrect number of catalog reads", calls)
	}
}

func TestFishAudioScopedKeysAllowManualVoiceWithoutListing(t *testing.T) {
	for _, scope := range []string{"tts:write", "models:read"} {
		client := &http.Client{Transport: voiceTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != "/apikey/self" {
				t.Fatal("unexpected request using a limited key")
			}
			return speechProviderReply("application/json", `{"effective_scopes":["`+scope+`"]}`)
		})}
		voices, err := providerVoices(t.Context(), client, "fish-audio", "fixture")
		if (err == nil) != (scope == "tts:write") || len(voices) != 0 {
			t.Fatal("wrong validation result for limited permissions", scope, err)
		}
	}
}

func TestSpeechProvidersRejectUnsafeResponsesWithoutDisclosingInputs(t *testing.T) {
	for _, outcome := range []string{"transport", "forbidden", "rejected", "overloaded", "json", "empty", "truncated", "oversized"} {
		t.Run(outcome, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: voiceTransport(func(*http.Request) (*http.Response, error) {
				calls++
				response, _ := speechProviderReply("application/octet-stream", "private-speech-key private-text")
				switch outcome {
				case "transport":
					return nil, errors.New("private-speech-key private-text")
				case "forbidden":
					response.StatusCode = http.StatusForbidden
				case "rejected":
					response.StatusCode = http.StatusUnprocessableEntity
				case "overloaded":
					response.StatusCode = http.StatusTooManyRequests
				case "json":
					return speechProviderReply("application/json", "{}")
				case "empty":
					return speechProviderReply("audio/pcm", "")
				case "truncated":
					return speechProviderReply("audio/pcm", "x")
				case "oversized":
					response.ContentLength = 13 << 20
				}
				return response, nil
			})}
			profile := CloudProfile{ModelID: "eleven_v3", VoiceID: "private-id", Speed: 1}
			wave, err := providerWave(t.Context(), client, "elevenlabs", "private-speech-key", profile, "private-text")
			if err == nil || len(wave) != 0 || strings.Contains(err.Error(), "private") || calls != 1 {
				t.Fatal("expected one failed request with a safe diagnostic")
			}
		})
	}
}

func TestSpeechProvidersCancelAndRejectUnsafeDestinations(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	calls := 0
	client := &http.Client{Transport: voiceTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		cancel()
		return nil, r.Context().Err()
	})}
	p := CloudProfile{ModelID: "eleven_v3", VoiceID: "../../invalid", Speed: 1}
	if _, err := providerWave(ctx, client, "elevenlabs", "fixture", p, "Sample"); err == nil || calls != 0 {
		t.Fatal("invalid voice ID reached the transport")
	}
	if _, err := providerVoices(ctx, client, "other", "fixture"); err == nil || calls != 0 {
		t.Fatal("unsupported provider reached the transport")
	}
	p.VoiceID = "valid-id"
	if _, err := providerWave(ctx, client, "elevenlabs", "fixture", p, "Sample"); !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatal("provider request did not stop on cancellation", err)
	}
}

func TestSpeechProvidersNeverForwardKeysOnRedirect(t *testing.T) {
	m := &Manager{}
	m.SetCloudCredentials(nil)
	defer m.cloud.client.CloseIdleConnections()
	calls := 0
	m.cloud.client.Transport = voiceTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "api.elevenlabs.io" {
			t.Fatal("redirect reached another host")
		}
		resp, _ := speechProviderReply("text/plain", "redirect")
		resp.StatusCode = http.StatusTemporaryRedirect
		resp.Header.Set("Location", "https://other.invalid/voice")
		return resp, nil
	})
	if _, err := providerVoices(t.Context(), m.cloud.client, "elevenlabs", "fixture"); err == nil || calls != 1 {
		t.Fatal("connection test accepted a redirect")
	}
}

func TestSpeechProviderCatalogRejectsMalformedAndOversizedResponses(t *testing.T) {
	for _, body := range []string{`{}`, `{"voices":null}`, `{"voices":[]}` + strings.Repeat(" ", 2<<20)} {
		client := &http.Client{Transport: voiceTransport(func(r *http.Request) (*http.Response, error) {
			return speechProviderReply("application/json", body)
		})}
		if _, err := providerVoices(t.Context(), client, "elevenlabs", "fixture"); err == nil {
			t.Fatal("invalid voice list passed connection validation")
		}
	}
}

func TestFishAudioSaveKeyDoesNotDependOnVoiceListing(t *testing.T) {
	var m Manager
	m.SetCloudCredentials(credentials.NewMemoryStore())
	var calls []string
	m.cloud.client.Transport = voiceTransport(func(req *http.Request) (*http.Response, error) {
		calls = append(calls, req.URL.Path)
		if req.Method != http.MethodGet || req.URL.Host != "api.fish.audio" {
			t.Fatal("unexpected network request")
		}
		if req.URL.Path == "/apikey/self" {
			return speechProviderReply("application/json", `{"effective_scopes":["tts:write","models:read"]}`)
		}
		return nil, errors.New("catalog offline")
	})
	if _, err := m.Connect(t.Context(), "fish-audio", "fixture", true); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(calls, []string{"/apikey/self"}) || !m.cloud.configured(t.Context(), "fish-audio") {
		t.Fatal("key save attempted synthesis or voice listing")
	}
	if _, err := m.Connect(t.Context(), "fish-audio", "", false); err == nil || !m.cloud.configured(t.Context(), "fish-audio") {
		t.Fatal("failed catalog load should preserve the saved key")
	}
}

func TestFishAudioModelVoiceSpeedAndLatency(t *testing.T) {
	profile := CloudProfile{ModelID: "s2.1-pro", VoiceID: "example-voice-id", Speed: 1.25, Latency: "low"}
	if err := validateCloudProfile("fish-audio", profile); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Transport: voiceTransport(func(req *http.Request) (*http.Response, error) {
		var body struct {
			Voice   string `json:"reference_id"`
			Latency string
			Prosody struct{ Speed float64 }
		}
		if json.NewDecoder(req.Body).Decode(&body) != nil || req.Header.Get("model") != profile.ModelID ||
			body.Voice != profile.VoiceID || body.Prosody.Speed != profile.Speed || body.Latency != profile.Latency {
			t.Fatal("Fish Audio options were not mapped correctly")
		}
		return speechProviderReply("audio/pcm", "\x00\x00")
	})}
	if _, err := providerWave(t.Context(), client, "fish-audio", "fixture", profile, "A sample."); err != nil {
		t.Fatal(err)
	}
	for _, p := range []CloudProfile{
		{ModelID: "s3-pro-free", Speed: 1.2}, {ModelID: "s3-pro-free", Speed: 1, Latency: "low"},
		{ModelID: "s3-pro", Speed: 1, Latency: "unknown"}, {ModelID: "s3-pro", VoiceID: "sk-fish-fixture", Speed: 1},
		{ModelID: "s3-pro", LanguageVoices: map[string]string{"zh": "ek-fish-fixture"}, Speed: 1},
	} {
		if validateCloudProfile("fish-audio", p) == nil {
			t.Fatal("invalid Fish Audio configuration accepted")
		}
	}
	if validateCloudProfile("fish-audio", CloudProfile{ModelID: "s3-pro-free", Speed: 1, Latency: "balanced"}) != nil {
		t.Fatal("valid S3 Pro Free settings rejected")
	}
	if validateCloudProfile("elevenlabs", CloudProfile{ModelID: "eleven_v3", Speed: 1, VoiceID: "demo", Latency: "normal"}) == nil {
		t.Fatal("Fish Audio latency options leaked into ElevenLabs")
	}
}
