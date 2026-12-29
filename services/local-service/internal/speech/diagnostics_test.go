package speech

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/tokenfunplus/cove/services/local-service/internal/credentials"
)

func TestSpeechDiagnosticProbesCapabilitiesWithoutSynthesizing(t *testing.T) {
	m, secrets := newCloudJobManager(t, nil)
	ctx := t.Context()
	const id = "fish-audio"
	if got, err := m.Diagnose(ctx, id); err != nil || got.Error == "" || got.Route != "Not connected" {
		t.Fatal("missing key diagnostic")
	}
	if err := secrets.ReplaceAfterValidation(ctx, speechAccount(id), 0, credentials.Secret{Value: "diagnostic-fixture"}); err != nil {
		t.Fatal(err)
	}
	var fail bool
	m.cloud.client.Transport = voiceTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodGet || req.URL.Path != "/apikey/self" || req.URL.Host != "api.fish.audio" {
			t.Fatal("unexpected request")
		}
		if fail {
			return nil, errors.New("private diagnostic-fixture")
		}
		return speechProviderReply("application/json", `{"effective_scopes":["tts:write"]}`)
	})
	result, err := m.Diagnose(ctx, id)
	if err != nil || result.Error != "" || !strings.Contains(result.Access, "models:read") {
		t.Fatal("scope check failed", err)
	}
	fail = true
	result, err = m.Diagnose(ctx, id)
	if err != nil || result.Error == "" || strings.Contains(result.Error, "diagnostic-fixture") {
		t.Fatal("unsafe network failure")
	}
	if m.Usage()[id] != (Usage{}) {
		t.Fatal("key checks counted as synthesis")
	}
	if _, err := m.Diagnose(context.Background(), "https://example.invalid"); err == nil {
		t.Fatal("arbitrary destination accepted")
	}
}
