package chat

import (
	"path/filepath"
	"testing"
	"unicode/utf8"

	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
	"github.com/tokenfunplus/cove/services/local-service/internal/speech"
)

func TestAutomaticSpeechUsesGenerationBodyAndRechecksPrivacy(t *testing.T) {
	ctx := t.Context()
	for _, private := range []bool{false, true} {
		root := t.TempDir()
		store, err := persistence.OpenSQLite(filepath.Join(root, "reading.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { store.Close() })
		s := NewService(store, nil, nil)
		manager := speech.New(root, "", store)
		t.Cleanup(manager.Close)
		recorder := &speechRecorder{localSpeech: manager}
		s.speech = recorder
		c, err := store.CreateProjectConversation(ctx, "", "", "")
		if err != nil {
			t.Fatal(err)
		}
		batch, err := store.BeginGenerationBatch(ctx, persistence.BeginGenerationBatchInput{
			ConversationID: c.ID, ClientRequestID: c.ID, Body: "Question", LocalOnly: private,
			Targets: []persistence.GenerationTargetInput{{ProviderID: "fixture", ModelID: "fixture", Snapshot: persistence.ProviderSnapshot{ProviderID: "fixture", ModelID: "fixture"}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		g := batch.Targets[0].Generation
		if err := store.MarkGenerationStreaming(ctx, g.ID); err != nil {
			t.Fatal(err)
		}
		const first = "<think>Hidden.</think>First \U0001f310."
		const whole = first + " Second **answer**."
		s.active[g.ID] = &activeGeneration{conversationID: c.ID, speechBody: whole}
		in := SpeechInput{ConversationID: c.ID, GenerationID: g.ID, Automatic: true, Streaming: true, ReadEnd: utf8.RuneCountInString(first), Provider: "fish-audio"}
		if _, err = s.ReadAloud(ctx, "owner", in); err != nil {
			t.Fatal(err)
		}
		r := recorder.request
		if !r.Auto || !r.Streaming || r.Text != whole || r.ReadEnd != utf8.RuneCountInString(first) || r.RenderedText || r.UseDefault == private || (r.Provider == "") != private {
			t.Fatal("invalid live reading")
		}
		for _, mutate := range []func(*SpeechInput){
			func(v *SpeechInput) { v.ReadEnd = -1 },
			func(v *SpeechInput) { v.ReadStart = -1 },
			func(v *SpeechInput) { v.ConversationID = "other" },
			func(v *SpeechInput) { v.Selection = "untrusted" },
			func(v *SpeechInput) { v.RememberProvider = true },
			func(v *SpeechInput) { v.Streaming = false },
			func(v *SpeechInput) { v.Automatic = false },
		} {
			bad := in
			mutate(&bad)
			if _, err = s.ReadAloud(ctx, "owner", bad); err == nil || recorder.starts != 1 {
				t.Fatal("unsafe automatic reading")
			}
		}
		delete(s.active, g.ID)
		if err := store.CompleteGeneration(ctx, persistence.CompleteGenerationInput{GenerationID: g.ID, Body: whole, Reasoning: "Do not read."}); err != nil {
			t.Fatal(err)
		}
		in.ReadStart, in.ReadEnd = in.ReadEnd, 0
		if _, err = s.ReadAloud(ctx, "owner", in); err != nil || recorder.request.Text != whole || recorder.request.ReadStart != utf8.RuneCountInString(first) || recorder.request.ReadEnd != 0 {
			t.Fatal("final passage repeated or lost text", err)
		}
		in.Streaming, in.ReadStart = false, 0
		if _, err = s.ReadAloud(ctx, "owner", in); err != nil || recorder.request.Text != whole || recorder.request.RenderedText {
			t.Fatal("completion did not use saved answer", err)
		}
	}
}
