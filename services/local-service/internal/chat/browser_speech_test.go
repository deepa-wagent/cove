package chat

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/tokenfunplus/cove/services/local-service/internal/speech"
)

type browserSpeechRecorder struct {
	localSpeech
	cancel context.CancelFunc
	owner  string
	stops  int
}

func (r *browserSpeechRecorder) StartBrowserCloud(_ context.Context, owner, scope, text string, choice speech.BrowserChoice) (speech.JobStatus, error) {
	if scope != "paired" || !strings.HasPrefix(owner, "chrome/paired/") || owner == r.owner || !choice.Confirmed {
		return speech.JobStatus{}, errors.New("Unexpected browser scope or shared job owner.")
	}
	r.owner = owner
	return speech.JobStatus{ID: "reading", PlaybackRate: 1.2}, nil
}

func (r *browserSpeechRecorder) WaitForAudio(ctx context.Context, owner, id string) ([]byte, error) {
	if owner != r.owner || id != "reading" {
		return nil, speech.ErrNotFound
	}
	if r.cancel != nil {
		r.cancel()
		return nil, ctx.Err()
	}
	return []byte("audio"), nil
}

func (r *browserSpeechRecorder) Stop(ctx context.Context, owner, id string) error {
	if owner == r.owner && id == "reading" && ctx.Err() == nil {
		r.stops++
	}
	return nil
}

func TestBrowserSpeechBoundsAndCleanup(t *testing.T) {
	recorder := &browserSpeechRecorder{}
	service := &Service{speech: recorder}
	choice := speech.BrowserChoice{Confirmed: true, Provider: "elevenlabs", Voice: "fixture", Model: "eleven_v3", Speed: 1.2, Revision: "active"}
	for _, text := range []string{"", strings.Repeat("\u4e2d", 2401)} {
		if _, _, err := service.ReadBrowserCloud(t.Context(), "paired", text, choice); err == nil || recorder.owner != "" {
			t.Fatal("Unbounded or empty text reached the speech manager.")
		}
	}
	data, rate, err := service.ReadBrowserCloud(t.Context(), "paired", strings.Repeat("\u4e2d", 2400), choice)
	if err != nil || string(data) != "audio" || rate != 1.2 || recorder.stops != 1 {
		t.Fatal("Expected local playback controls and cleanup after download.", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	recorder.cancel = cancel
	_, _, err = service.ReadBrowserCloud(ctx, "paired", "Cancel this reading.", choice)
	if !errors.Is(err, context.Canceled) || recorder.stops != 2 {
		t.Fatal("Disconnecting a browser must still stop the owned reading.", err)
	}
}
