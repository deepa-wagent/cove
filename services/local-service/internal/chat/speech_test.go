package chat

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
	"github.com/tokenfunplus/cove/services/local-service/internal/speech"
)

type speechRecorder struct {
	localSpeech
	owner   string
	request speech.Request
	starts  int
}

func (s *speechRecorder) Start(_ context.Context, owner string, request speech.Request) (speech.JobStatus, error) {
	s.owner, s.request = owner, request
	s.starts++
	return speech.JobStatus{ID: "reading"}, nil
}

func TestSpeechDiscoveryDoesNotRequireChatInference(t *testing.T) {
	root := t.TempDir()
	store, err := persistence.OpenSQLite(filepath.Join(root, "cove.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	service := NewService(store, nil, nil)
	manager := speech.New(root, "", store)
	defer manager.Close()
	service.SetSpeech(manager)
	statuses, err := service.LocalModels()
	if err != nil || len(statuses) != len(speech.Registry) {
		t.Fatal("speech depends on chat inference", err)
	}
	for _, status := range statuses {
		if status.Role != "tts" {
			t.Fatal("speech exposed as a chat target")
		}
	}
}

func TestDebateReadingResolvesOnlySettledParticipantBodies(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := persistence.OpenSQLite(filepath.Join(root, "cove.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	service := NewService(store, nil, nil)
	manager := speech.New(root, "", store)
	defer manager.Close()
	service.SetSpeech(manager)
	input := debateInput()
	session, err := store.CreateDebate(ctx, persistence.DebateSession{ClientRequestID: "speech-debate", Topic: input.Topic, Seats: input.Seats, Rules: input.Rules, Status: "paused", Round: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"completed", "streaming", "failed", "stopped", "summary"} {
		turn := persistence.DebateTurn{DebateID: session.ID, State: state, Body: "A public English position.", Reasoning: "\u4e0d\u8981\u6717\u8bfb\u63a8\u7406"}
		if state == "summary" {
			turn.State = "completed"
			turn.Kind = "summary"
		}
		saved, err := store.BeginDebateTurn(ctx, turn)
		if err != nil {
			t.Fatal(err)
		}
		_, err = service.ReadDebateAloud(ctx, "owner", DebateSpeechInput{DebateID: session.ID, TurnID: saved.ID})
		var required *speech.ModelRequiredError
		if state == "completed" {
			if !errors.As(err, &required) || required.Language != "en" {
				t.Fatal("did not synthesize the public body only", err)
			}
		} else if err == nil || errors.As(err, &required) {
			t.Fatalf("read non-participant or unsettled %s: %v", state, err)
		}
		if _, err = service.ReadDebateAloud(ctx, "owner", DebateSpeechInput{DebateID: "another-debate", TurnID: saved.ID}); !errors.Is(err, sql.ErrNoRows) {
			t.Fatal("turn escaped its owning debate", err)
		}

		recorder := &speechRecorder{}
		service.speech = recorder
		_, err = service.ReadDebateAloud(ctx, "owner", DebateSpeechInput{DebateID: session.ID, TurnID: saved.ID, Provider: "elevenlabs"})
		service.SetSpeech(manager)
		if state != "completed" {
			if err == nil || recorder.starts != 0 {
				t.Fatal("unsettled turn or summary reached cloud speech")
			}
			continue
		}
		got := recorder.request
		if err != nil || recorder.starts != 1 || recorder.owner != "owner" || got.ConversationID != session.ID ||
			got.Provider != "elevenlabs" || !got.UseDefault || got.Answer || got.RememberProvider || got.Text != turn.Body {
			t.Fatal("cloud reading did not bind the saved public body to the confirmed provider", err)
		}
	}
}

func TestSpeechReadAloudHonorsSavedAndCurrentPrivacy(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	store, err := persistence.OpenSQLite(filepath.Join(root, "speech.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	privacy, err := OpenPrivacy(root)
	if err != nil {
		t.Fatal(err)
	}
	service := NewService(store, nil, nil)
	service.SetPrivacy(privacy)
	project, err := service.SaveProject(ctx, "", persistence.ProjectInput{Name: "Private"})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.SetProjectLocal(ctx, project.ID, true); err != nil {
		t.Fatal(err)
	}
	// Simulate another window having changed the default. No keys or local
	// models are installed, so neither path can start a synthesis job.
	manager := speech.New(root, "", store)
	defer manager.Close()
	settings := speech.DefaultSettings()
	settings.Provider = "elevenlabs"
	settings.CloudProfiles = map[string]speech.CloudProfile{"elevenlabs": {ModelID: "eleven_flash_v2_5", VoiceID: "fixture", Speed: 1}}
	if err := store.SaveSpeechSettings(ctx, settings); err != nil {
		t.Fatal(err)
	}
	const answer = "Saved **answer**."
	for _, tc := range []struct {
		name       string
		batchLocal bool
		from, to   string
	}{
		{name: "saved local batch", batchLocal: true},
		{name: "moved out of private project", from: project.ID},
		{name: "moved into private project", to: project.ID},
		{name: "ordinary answer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := store.CreateProjectConversation(ctx, "", tc.from, "")
			if err != nil {
				t.Fatal(err)
			}
			_, expected, err := store.PreviewProjectContext(ctx, c.ID)
			if err != nil {
				t.Fatal(err)
			}
			batch, err := store.BeginGenerationBatch(ctx, persistence.BeginGenerationBatchInput{
				ConversationID: c.ID, ClientRequestID: c.ID, Body: "Prompt", LocalOnly: tc.batchLocal, ExpectedProject: &expected,
				Targets: []persistence.GenerationTargetInput{{ProviderID: "fixture", ModelID: "model", Snapshot: persistence.ProviderSnapshot{ProviderID: "fixture", ModelID: "model"}}},
			})
			if err != nil {
				t.Fatal(err)
			}
			id := batch.Targets[0].Generation.ID
			if err := store.CompleteGeneration(ctx, persistence.CompleteGenerationInput{GenerationID: id, Body: answer, Reasoning: "Hidden reasoning"}); err != nil {
				t.Fatal(err)
			}
			generation, err := store.GetGeneration(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if tc.from != tc.to {
				if err := store.MoveConversation(ctx, c.ID, tc.to, expected.MembershipRevision); err != nil {
					t.Fatal(err)
				}
			}
			recorder := &speechRecorder{}
			service.speech = recorder
			in := SpeechInput{ConversationID: c.ID, MessageID: generation.AssistantMessageID, Provider: "elevenlabs", Selection: "answer", RememberProvider: true}
			_, err = service.ReadAloud(ctx, "owner", in)
			private := tc.batchLocal || tc.from != "" || tc.to != ""
			if private {
				if err == nil || recorder.starts != 0 {
					t.Fatal("explicit cloud selection bypassed local-only privacy")
				}
			} else if got := recorder.request; err != nil || recorder.starts != 1 || !got.UseDefault || got.Provider != in.Provider ||
				!got.Answer || !got.RememberProvider || got.Text != in.Selection || !got.RenderedText || got.ConversationID != c.ID || recorder.owner != "owner" {
				t.Fatal("selection or confirmed provider changed before synthesis", err)
			}
			in.Provider, in.Selection, in.RememberProvider = "", "", false
			if _, err := service.ReadAloud(ctx, "owner", in); err != nil {
				t.Fatal(err)
			}
			if got := recorder.request; got.Provider != "" || got.Text != answer || got.RenderedText || !got.Answer || got.UseDefault == private || got.RememberProvider {
				t.Fatal("saved reading used the wrong default or included hidden text")
			}
			service.SetSpeech(manager)
			_, err = service.ReadAloud(ctx, "owner", in)
			if private {
				var required *speech.ModelRequiredError
				if !errors.As(err, &required) {
					t.Fatal("private answer inherited the cloud default", err)
				}
				return
			}
			if !errors.Is(err, speech.ErrCloudConfirmation) {
				t.Fatal("read without confirming the changed provider", err)
			}
			service.speech = recorder
			before := recorder.starts
			in.Provider, in.Selection = "elevenlabs", strings.Repeat("\u4e2d", 6001)
			if _, err := service.ReadAloud(ctx, "owner", in); err == nil || recorder.starts != before {
				t.Fatal("oversized selection reached speech")
			}
			in.Selection, in.MessageID = "", generation.UserMessageID
			if _, err := service.ReadAloud(ctx, "owner", in); err == nil || recorder.starts != before {
				t.Fatal("user prompt reached speech")
			}
		})
	}
}

func TestSpeechPreviewRequiresMatchingCloudInput(t *testing.T) {
	service := NewService(nil, nil, nil)
	recorder := &speechRecorder{}
	service.speech = recorder
	profile := &speech.CloudProfile{ModelID: "auto", VoiceID: "voice", Speed: 1}
	for _, input := range []SpeechPreview{
		{Text: "Sample", Provider: "anytospeech"},
		{Text: "Sample", CloudProfile: profile},
		{Text: strings.Repeat("a", 401), Provider: "anytospeech", CloudProfile: profile},
	} {
		if _, err := service.PreviewSpeech(t.Context(), "owner", input); err == nil || recorder.starts != 0 {
			t.Fatal("invalid cloud preview reached synthesis")
		}
	}
	input := SpeechPreview{Text: "Sample", Provider: "anytospeech", CloudProfile: profile}
	if _, err := service.PreviewSpeech(t.Context(), "owner", input); err != nil {
		t.Fatal(err)
	}
	if got := recorder.request; got.UseDefault || got.Provider != input.Provider || got.CloudPreview != profile || got.Text != input.Text || !got.RenderedText {
		t.Fatal("preview lost its draft profile or used the saved default")
	}
}
