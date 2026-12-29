package speech

import (
	"context"
	"errors"
	"time"

	"github.com/tokenfunplus/cove/services/local-service/internal/downloadnetwork"
)

type Diagnostic struct {
	LatencyMS int64  `json:"latency_ms"`
	Route     string `json:"route"`
	Access    string `json:"access"`
	Error     string `json:"error,omitempty"`
}

// Diagnose only probes the named provider's capabilities. A voice listing
// cannot establish the account's remaining synthesis quota.
func (m *Manager) Diagnose(ctx context.Context, id string) (Diagnostic, error) {
	if _, err := cloudProvider(id); err != nil {
		return Diagnostic{}, err
	}
	result := Diagnostic{Route: "Not connected", Access: "Not verified"}
	key, err := m.cloud.getKey(ctx, id)
	if err != nil {
		result.Error = errSpeechKey.Error()
		return result, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	ctx = downloadnetwork.WithRouteObserver(ctx, func(proxied bool) {
		result.Route = "Direct"
		if proxied {
			result.Route = "System proxy"
		}
	})
	start := time.Now()
	switch id {
	case "fish-audio":
		var browse bool
		browse, err = fishVoiceAccess(ctx, m.cloud.client, key.Value)
		if err == nil {
			result.Access = "Synthesis allowed. Voice browsing needs models:read."
			if browse {
				result.Access = "Synthesis and voice browsing allowed."
			}
		}
	case "elevenlabs":
		_, err = providerVoices(ctx, m.cloud.client, id, key.Value)
		if err == nil {
			result.Access = "Voice library available. Synthesis was not tested."
		}
	case "anytospeech":
		_, err = connectATS(ctx, m.cloud.client, key.Value)
		if err == nil {
			result.Access = "Synthesis tools available. No text was sent."
		}
	}
	result.LatencyMS = time.Since(start).Milliseconds()
	if errors.Is(err, context.DeadlineExceeded) {
		result.Error = "Connection timed out. Check the system proxy."
	} else if err != nil {
		result.Error = err.Error()
	}
	return result, nil
}
