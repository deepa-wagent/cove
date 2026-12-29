package speech

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
)

// AnyToSpeech publishes its voice catalog in /openapi.json. Its MCP connector
// advertises the current synthesis arguments when the integration key connects.
// Never expose the general-purpose MCP tools to Chat or accept a server URL.
const atsOrigin = "https://anytospeech.com"

var (
	errATSResponse   = errors.New("AnyToSpeech returned an unsupported response.")
	errATSConnection = errors.New("Could not connect to AnyToSpeech. Check your network and try again.")
	errATSTools      = errors.New("AnyToSpeech did not offer compatible text-to-speech tools. Check your integration key permissions.")
	errATSAudio      = errors.New("AnyToSpeech did not return supported audio. Check the selected voice and available credits.")
)

type atsClient struct {
	http                            *http.Client
	key, session, version           string
	id                              int
	textField, voiceField, jobField string
}

// Use a fixed-origin, token-only transport. Public voice and audio downloads
// carry neither the token nor the MCP session identifier.
func (c *atsClient) send(req *http.Request) (*http.Response, error) {
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	client := *c.http
	client.Jar = nil
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		if req.Context().Err() != nil {
			return nil, req.Context().Err()
		}
		return nil, errATSConnection
	}
	if resp.StatusCode/100 != 2 {
		resp.Body.Close()
		switch resp.StatusCode {
		case 401, 403:
			return nil, errors.New("AnyToSpeech denied access. Check the integration key and its permissions.")
		case 429:
			return nil, errors.New("AnyToSpeech is rate limiting requests. Try again later.")
		}
		return nil, errATSResponse
	}
	return resp, nil
}

func (c *atsClient) get(ctx context.Context, location string, limit int64) ([]byte, error) {
	if len(location) > 8192 || strings.Contains(location, c.key) {
		return nil, errATSResponse
	}
	u, err := url.Parse(location)
	if err != nil || u.Scheme != "https" || u.Host != "anytospeech.com" || u.User != nil || u.Fragment != "" {
		return nil, errATSResponse
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, location, nil)
	if err != nil {
		return nil, errATSResponse
	}
	resp, err := c.send(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil || int64(len(data)) > limit {
		return nil, errATSResponse
	}
	return data, nil
}

func (c *atsClient) rpc(ctx context.Context, method string, params any, result any) error {
	msg := map[string]any{"jsonrpc": "2.0", "method": method, "params": params}
	if result != nil {
		c.id++
		msg["id"] = c.id
	}
	data, err := json.Marshal(msg)
	if err != nil {
		return errATSResponse
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, atsOrigin+"/api/mcp", bytes.NewReader(data))
	if err != nil {
		return errATSResponse
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if c.session != "" {
		req.Header.Set("Mcp-Session-Id", c.session)
	}
	if c.version != "" {
		req.Header.Set("Mcp-Protocol-Version", c.version)
	}
	resp, err := c.send(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if method == "initialize" {
		c.session = resp.Header.Get("Mcp-Session-Id")
	}
	if result == nil {
		return nil
	}
	err = readATSReply(resp, c.id, result)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

type atsRPCReply struct {
	Version string `json:"jsonrpc"`
	ID      int
	Result  json.RawMessage
	Error   json.RawMessage
}

func readATSReply(resp *http.Response, id int, result any) error {
	const limit = 12 << 20
	body := io.LimitReader(resp.Body, limit+1)
	var reply atsRPCReply
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		// A stream can carry notifications before our response and can remain
		// open after it. Consume only the reply matching this request.
		scanner := bufio.NewScanner(body)
		scanner.Buffer(nil, limit)
		var event bytes.Buffer
		for scanner.Scan() {
			line := scanner.Bytes()
			if value, ok := bytes.CutPrefix(line, []byte("data:")); ok {
				event.Write(bytes.TrimSpace(value))
				event.WriteByte('\n')
			}
			if len(line) != 0 || event.Len() == 0 {
				continue
			}
			var candidate atsRPCReply
			if json.Unmarshal(event.Bytes(), &candidate) == nil && candidate.ID == id {
				reply = candidate
				break
			}
			event.Reset()
		}
	} else {
		b, err := io.ReadAll(body)
		if err != nil || len(b) > limit || json.Unmarshal(b, &reply) != nil {
			return errATSResponse
		}
	}
	if reply.Version != "2.0" || reply.ID != id || reply.Error != nil || json.Unmarshal(reply.Result, result) != nil {
		return errATSResponse
	}
	return nil
}

type atsInput struct {
	Properties map[string]struct{ Type string }
	Required   []string
}

// Bind only known, advertised string arguments. An unfamiliar required field
// must fail discovery before any billable operation or reading is sent.
func (in atsInput) field(names ...string) string {
	for _, name := range names {
		if in.Properties[name].Type == "string" {
			return name
		}
	}
	return ""
}

func connectATS(ctx context.Context, client *http.Client, key string) (*atsClient, error) {
	if strings.TrimSpace(key) == "" {
		return nil, errSpeechKey
	}
	c := &atsClient{http: client, key: key}
	var init struct{ ProtocolVersion string }
	err := c.rpc(ctx, "initialize", map[string]any{
		"protocolVersion": "2025-11-25",
		"capabilities":    struct{}{},
		"clientInfo":      map[string]string{"name": "Cove", "version": "1"},
	}, &init)
	if err != nil {
		return nil, err
	}
	switch init.ProtocolVersion {
	case "2025-11-25", "2025-06-18", "2025-03-26":
		c.version = init.ProtocolVersion
	default:
		return nil, errATSTools
	}
	if err := c.rpc(ctx, "notifications/initialized", struct{}{}, nil); err != nil {
		return nil, err
	}
	params := map[string]string{}
	for page := 0; page < 5; page++ {
		var listed struct {
			Tools []struct {
				Name        string
				InputSchema json.RawMessage
			}
			NextCursor string
		}
		if err := c.rpc(ctx, "tools/list", params, &listed); err != nil {
			return nil, err
		}
		for _, tool := range listed.Tools {
			if tool.Name != "speech_synthesize" && tool.Name != "jobs_get" {
				continue
			}
			var schema atsInput
			if json.Unmarshal(tool.InputSchema, &schema) != nil {
				return nil, errATSTools
			}
			if tool.Name == "speech_synthesize" {
				c.textField = schema.field("text", "input")
				c.voiceField = schema.field("voice_id", "voiceId", "voice")
				for _, field := range schema.Required {
					if field != c.textField && field != c.voiceField {
						return nil, errATSTools
					}
				}
			} else {
				c.jobField = schema.field("job_id", "jobId", "id")
				for _, field := range schema.Required {
					if field != c.jobField {
						return nil, errATSTools
					}
				}
			}
		}
		if listed.NextCursor == "" || (c.textField != "" && c.voiceField != "" && c.jobField != "") {
			break
		}
		params["cursor"] = listed.NextCursor
	}
	if c.textField == "" || c.voiceField == "" || c.jobField == "" {
		return nil, errATSTools
	}
	return c, nil
}

func anyToSpeechVoices(ctx context.Context, client *http.Client, key string) ([]Voice, error) {
	// The public catalog alone cannot verify an integration key.
	c, err := connectATS(ctx, client, key)
	if err != nil {
		return nil, err
	}
	data, err := c.get(ctx, atsOrigin+"/api/mobile/voices", 2<<20)
	if err != nil {
		return nil, err
	}
	var body struct {
		Voices []struct{ ID, DisplayName, Language string }
	}
	if json.Unmarshal(data, &body) != nil {
		return nil, errATSResponse
	}
	var voices []Voice
	index := make(map[string]int)
	for _, v := range body.Voices {
		v.DisplayName = strings.Join(strings.Fields(v.DisplayName), " ")
		if v.DisplayName == "" || len(v.DisplayName) > 200 || len(v.Language) > 24 ||
			strings.ContainsFunc(v.DisplayName+v.Language, unicode.IsControl) ||
			strings.Contains(v.ID, key) || strings.Contains(v.DisplayName, key) || strings.Contains(v.Language, key) ||
			validateCloudProfile("anytospeech", CloudProfile{ModelID: "auto", VoiceID: v.ID, Speed: 1}) != nil {
			continue
		}
		// A multilingual voice can have a localized name for every language.
		if i, found := index[v.ID]; found {
			if voices[i].Language != v.Language {
				voices[i].Language = ""
			}
			continue
		}
		index[v.ID] = len(voices)
		voices = append(voices, Voice{ID: v.ID, Name: v.DisplayName, Language: v.Language})
	}
	if len(voices) == 0 {
		return nil, errATSResponse
	}
	return voices, nil
}

type atsResult struct {
	IsError           bool
	StructuredContent json.RawMessage
	Content           []struct {
		Type, Text, Data, URI string
		Resource              struct{ Blob, URI string }
	}
}

// The tool's structured result may also be serialized as an MCP text block.
// Never follow URLs in prose or treat the model's input as an audio link.
type atsArtifact struct {
	JobID       string `json:"job_id"`
	Status      string
	AudioURL    string `json:"audio_url"`
	DownloadURL string `json:"download_url"`
	URL         string
	Artifacts   []struct {
		URL         string
		DownloadURL string `json:"download_url"`
	}
}

func (r atsResult) artifact(pending string) (inline, location, job string, err error) {
	if r.IsError {
		return "", "", "", errATSAudio
	}
	// A reply can carry both metadata and media, in either order.
	raw := r.StructuredContent
	if len(raw) == 0 {
		for _, block := range r.Content {
			if block.Type == "text" && json.Valid([]byte(block.Text)) {
				raw = []byte(block.Text)
				break
			}
		}
	}
	var item atsArtifact
	if len(raw) > 0 && json.Unmarshal(raw, &item) != nil {
		return "", "", "", errATSAudio
	}
	if len(item.JobID) > 256 || (pending != "" && item.JobID != "" && item.JobID != pending) {
		return "", "", "", errATSAudio
	}
	switch strings.ToLower(item.Status) {
	case "failed", "error", "cancelled", "canceled":
		return "", "", "", errATSAudio
	case "queued", "pending", "running", "processing", "in_progress":
		// A status update may omit the ID already supplied to jobs_get.
		if item.JobID == "" {
			item.JobID = pending
		}
		return "", "", item.JobID, nil
	}
	for _, block := range r.Content {
		switch block.Type {
		case "audio":
			return block.Data, "", "", nil
		case "resource":
			return block.Resource.Blob, block.Resource.URI, "", nil
		case "resource_link":
			return "", block.URI, "", nil
		}
	}
	switch {
	case item.AudioURL != "":
		location = item.AudioURL
	case item.DownloadURL != "":
		location = item.DownloadURL
	case len(item.Artifacts) > 0:
		location = item.Artifacts[0].DownloadURL
		if location == "" {
			location = item.Artifacts[0].URL
		}
	case item.JobID == "":
		location = item.URL
	}
	return "", location, item.JobID, nil
}

func (c *atsClient) wave(ctx context.Context, profile CloudProfile, text string) ([]byte, error) {
	tool, args := "speech_synthesize", map[string]string{c.textField: text, c.voiceField: profile.VoiceID}
	var pending string
	for poll := 0; poll < 90; poll++ {
		var result atsResult
		if err := c.rpc(ctx, "tools/call", map[string]any{"name": tool, "arguments": args}, &result); err != nil {
			return nil, err
		}
		inline, location, job, err := result.artifact(pending)
		if err != nil {
			return nil, err
		}
		if inline != "" || location != "" {
			var data []byte
			if inline != "" {
				data, err = base64.StdEncoding.DecodeString(inline)
				if err != nil {
					return nil, errATSAudio
				}
			} else {
				data, err = c.get(ctx, location, 12<<20)
				if err != nil {
					return nil, err
				}
			}
			if bytes.HasPrefix(data, []byte("RIFF")) {
				wave, err := normalizeWave(data)
				if err != nil {
					return nil, errATSAudio
				}
				return wave, nil
			}
			return decodeSpeechMP3(ctx, data)
		}
		if job == "" {
			return nil, errATSAudio
		}
		pending = job
		// Only poll the original job. Retrying synthesis could spend credits twice.
		tool, args = "jobs_get", map[string]string{c.jobField: pending}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return nil, errATSAudio
}
