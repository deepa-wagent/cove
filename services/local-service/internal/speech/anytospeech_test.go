package speech

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
)

type atsTransport func(*http.Request) *http.Response

func (f atsTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req), nil
}

const atsToolList = `{"tools":[
	{"name":"unrelated","inputSchema":{"type":"object"}},
	{"name":"speech_synthesize","inputSchema":{"type":"object","properties":{"text":{"type":"string"},"voice_id":{"type":"string"}},"required":["text"]}},
	{"name":"jobs_get","inputSchema":{"type":"object","properties":{"job_id":{"type":"string"}},"required":["job_id"]}}
]}`

func atsReply(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

// Test the authenticated MCP handshake over JSON and SSE without invoking a
// live provider. Deliberately interleave a notification before tools/list.
func atsFixture(t *testing.T, tools string, call func(string, map[string]string) string, get func(string) *http.Response) *http.Client {
	t.Helper()
	return &http.Client{Transport: atsTransport(func(req *http.Request) *http.Response {
		t.Helper()
		if req.URL.Scheme != "https" || req.URL.Host != "anytospeech.com" {
			t.Fatal("unexpected destination")
		}
		if req.Method == http.MethodGet {
			if get == nil || req.Header.Get("Authorization") != "" || req.Header.Get("Mcp-Session-Id") != "" {
				t.Fatal("unexpected or authenticated public download")
			}
			return get(req.URL.Path)
		}
		if req.Method != "POST" || req.URL.Path != "/api/mcp" || req.Header.Get("Authorization") != "Bearer fixture-key" {
			t.Fatal("incorrect authorization or RPC destination")
		}
		var msg struct {
			Method string
			ID     int
			Params struct {
				Name      string
				Arguments map[string]string
			}
		}
		if err := json.NewDecoder(req.Body).Decode(&msg); err != nil {
			t.Fatal(err)
		}
		if msg.Method != "initialize" && (req.Header.Get("Mcp-Session-Id") != "session" || req.Header.Get("Mcp-Protocol-Version") != "2025-06-18") {
			t.Fatal("lost MCP session or negotiated version")
		}
		switch msg.Method {
		case "initialize":
			resp := atsReply(200, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-06-18","capabilities":{"tools":{}}}}`)
			resp.Header.Set("Mcp-Session-Id", "session")
			return resp
		case "notifications/initialized":
			if msg.ID != 0 {
				t.Fatal("unexpected notification ID")
			}
			return atsReply(202, "")
		case "tools/list":
			resp := atsReply(200, "data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/tools/list_changed\"}\n\n"+
				"data: {\"jsonrpc\":\"2.0\",\"id\":2,\"result\":"+strings.ReplaceAll(tools, "\n", "\ndata: ")+"}\n\n")
			resp.Header.Set("Content-Type", "text/event-stream; charset=utf-8")
			return resp
		case "tools/call":
			if call == nil {
				t.Fatal("unexpected billable operation")
			}
			body := call(msg.Params.Name, msg.Params.Arguments)
			return atsReply(200, fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"result":%s}`, msg.ID, body))
		default:
			t.Fatal("unrecognized MCP method")
			return nil
		}
	})}
}

func testATSWave(ctx context.Context, client *http.Client, key string, profile CloudProfile, text string) ([]byte, error) {
	c, err := connectATS(ctx, client, key)
	if err != nil {
		return nil, err
	}
	return c.wave(ctx, profile, text)
}

func TestAnyToSpeechConnectionChecksAccessAndDeduplicatesVoices(t *testing.T) {
	client := atsFixture(t, atsToolList, nil, func(path string) *http.Response {
		if path != "/api/mobile/voices" {
			t.Fatal("unexpected voice catalog")
		}
		return atsReply(200, `{"voices":[
			{"id":"Kore","displayName":"Kore","language":"en"},
			{"id":"Kore","displayName":"Ana","language":"pt-BR"},
			{"id":"Jing","displayName":"Jing","language":"zh"},
			{"id":"../invalid","displayName":"Invalid"},
			{"id":"fixture-key","displayName":"Do not echo"}
		]}`)
	})
	voices, err := anyToSpeechVoices(t.Context(), client, "fixture-key")
	if err != nil || len(voices) != 2 || voices[0].ID != "Kore" || voices[0].Language != "" || voices[1].Language != "zh" {
		t.Fatal("unexpected catalog result", err)
	}
}

func TestAnyToSpeechInlineAndQueuedAudio(t *testing.T) {
	for _, mode := range []string{"inline", "queued"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var synth, polls int
				client := atsFixture(t, atsToolList, func(name string, args map[string]string) string {
					switch name {
					case "speech_synthesize":
						synth++
						if len(args) != 2 || args["text"] != "Fixture text" || args["voice_id"] != "Kore" {
							t.Fatal("wrong speech arguments")
						}
						if mode == "inline" {
							return fmt.Sprintf(`{"content":[{"type":"audio","mimeType":"audio/wav","data":"%s"}]}`, base64.StdEncoding.EncodeToString(fixtureWave()))
						}
						return `{"content":[{"type":"text","text":"{\"status\":\"queued\",\"job_id\":\"queued-job\"}"}]}`
					case "jobs_get":
						polls++
						if len(args) != 1 || args["job_id"] != "queued-job" {
							t.Fatal("wrong job identity")
						}
						if polls == 1 {
							return `{"structuredContent":{"status":"running"}}`
						}
						return `{"structuredContent":{"status":"completed","artifacts":[{"download_url":"https://anytospeech.com/media/reading.wav"}]}}`
					}
					t.Fatal("unexpected tool")
					return ""
				}, func(path string) *http.Response {
					if path != "/media/reading.wav" {
						t.Fatal("unexpected media resource")
					}
					return atsReply(200, string(fixtureWave()))
				})
				wave, err := testATSWave(t.Context(), client, "fixture-key", CloudProfile{VoiceID: "Kore"}, "Fixture text")
				want, _ := normalizeWave(fixtureWave())
				if err != nil || !bytes.Equal(wave, want) || synth != 1 || (mode == "queued") != (polls == 2) {
					t.Fatal("speech output", mode, err, synth, polls)
				}
			})
		})
	}
}

func TestAnyToSpeechDoesNotSendTextWithoutCompatibleTool(t *testing.T) {
	for _, schema := range []string{
		strings.ReplaceAll(atsToolList, "speech_synthesize", "voice_clone"),
		strings.ReplaceAll(atsToolList, `"required":["text"]`, `"required":["text","unknown"]`),
		strings.ReplaceAll(atsToolList, "voice_id", "speaker_file"),
	} {
		client := atsFixture(t, schema, nil, nil)
		if _, err := testATSWave(t.Context(), client, "fixture-key", CloudProfile{VoiceID: "Kore"}, "Private"); !errors.Is(err, errATSTools) {
			t.Fatal("accepted an unsupported tool", err)
		}
	}
}

func TestAnyToSpeechRejectsRedirectsAndExternalArtifacts(t *testing.T) {
	for _, uri := range []string{"https://example.com/audio.mp3", "http://anytospeech.com/test", "https://user@anytospeech.com/file", "https://anytospeech.com:9999/file", "https://anytospeech.com/media/redirect"} {
		client := atsFixture(t, atsToolList, func(name string, args map[string]string) string {
			return fmt.Sprintf(`{"content":[{"type":"resource_link","uri":"%s"}]}`, uri)
		}, func(path string) *http.Response {
			if path != "/media/redirect" {
				t.Fatal("unsafe audio location requested")
			}
			resp := atsReply(302, "")
			resp.Header.Set("Location", "https://example.com/audio.mp3")
			return resp
		})
		if _, err := testATSWave(t.Context(), client, "fixture-key", CloudProfile{VoiceID: "Kore"}, "Private"); !errors.Is(err, errATSResponse) {
			t.Fatal("accepted an unsafe media location", err)
		}
	}
}

func TestAnyToSpeechCancellationAndSanitizedFailures(t *testing.T) {
	client := &http.Client{Transport: atsTransport(func(req *http.Request) *http.Response {
		return atsReply(401, "fixture-key and private text")
	})}
	if _, err := anyToSpeechVoices(t.Context(), client, "fixture-key"); err == nil || strings.Contains(err.Error(), "fixture-key") || strings.Contains(err.Error(), "private") {
		t.Fatal("leaked an upstream error")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client = atsFixture(t, atsToolList, func(name string, args map[string]string) string {
		if name != "speech_synthesize" {
			t.Fatal("polled after cancellation")
		}
		cancel()
		return `{"structuredContent":{"job_id":"pending"}}`
	}, nil)
	if _, err := testATSWave(ctx, client, "fixture-key", CloudProfile{VoiceID: "Kore"}, "Private"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestAnyToSpeechValidatesJobBeforeUsingAudio(t *testing.T) {
	wave := base64.StdEncoding.EncodeToString(fixtureWave())
	for _, result := range []string{
		`{"structuredContent":{"job_id":"other","status":"completed","audio_url":"https://anytospeech.com/media/other.wav"}}`,
		`{"structuredContent":{"job_id":"other","status":"completed"},"content":[{"type":"resource_link","uri":"https://anytospeech.com/media/other.wav"}]}`,
		`{"structuredContent":{"job_id":"first","status":"failed"},"content":[{"type":"audio","data":"` + wave + `"}]}`,
		`{"content":[{"type":"resource","resource":{"blob":"` + wave + `"}},{"type":"text","text":"{\"status\":\"cancelled\"}"}]}`,
	} {
		synctest.Test(t, func(t *testing.T) {
			client := atsFixture(t, atsToolList, func(name string, args map[string]string) string {
				if name == "speech_synthesize" {
					return `{"structuredContent":{"job_id":"first","status":"queued"}}`
				}
				return result
			}, nil)
			if _, err := testATSWave(t.Context(), client, "fixture-key", CloudProfile{VoiceID: "Kore"}, "Private"); !errors.Is(err, errATSAudio) {
				t.Fatal("accepted audio from a failed or mismatched job", err)
			}
		})
	}
}

func TestAnyToSpeechLimitsAndCorrelatesReplies(t *testing.T) {
	for _, payload := range []string{
		`{"jsonrpc":"2.0","id":2,"result":{}}`,
		`{"jsonrpc":"2.0","id":1,"error":{"message":"fixture-key"}}`,
		`{"jsonrpc":"2.0","id":1,"result":{}}` + strings.Repeat(" ", 12<<20),
	} {
		resp := atsReply(200, payload)
		if err := readATSReply(resp, 1, new(struct{})); !errors.Is(err, errATSResponse) {
			t.Fatal("accepted an invalid response", err)
		}
	}
}
