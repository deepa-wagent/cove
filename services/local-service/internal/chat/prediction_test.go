package chat

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/tokenfunplus/cove/services/local-service/internal/documents"
	"github.com/tokenfunplus/cove/services/local-service/internal/interactive"
	"github.com/tokenfunplus/cove/services/local-service/internal/localmodels"
	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
	"github.com/tokenfunplus/cove/services/local-service/internal/provider"
)

func predictionStream(body string) provider.CompletionStream {
	return &fakeStream{events: []provider.Event{
		{Type: provider.EventDelta, Delta: body},
		{Type: provider.EventCompleted},
	}}
}

func predictionFixture(t *testing.T, streams ...provider.CompletionStream) (*Service, *persistence.SQLiteStore, *modelStreamsProvider, SendInput) {
	t.Helper()
	return predictionFixtureForProfile(t, testProfile(), streams...)
}

func predictionFixtureForProfile(t *testing.T, p provider.Profile, streams ...provider.CompletionStream) (*Service, *persistence.SQLiteStore, *modelStreamsProvider, SendInput) {
	t.Helper()
	store, err := persistence.OpenSQLite(filepath.Join(t.TempDir(), "chat.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	c, err := store.CreateConversation(t.Context(), "Chat")
	if err != nil {
		t.Fatal(err)
	}
	upstream := &modelStreamsProvider{streams: map[string][]provider.CompletionStream{p.Model: streams}}
	s := NewService(store, fakeProviderSource{profile: p}, upstream)
	return s, store, upstream, SendInput{ConversationID: c.ID, ClientRequestID: "start", ProviderID: p.ID, ModelID: p.Model, Body: "Compare the two approaches.", PredictFollowUp: true}
}

func TestFollowUpPredictionUsesSelectedHistoryOnlyOnce(t *testing.T) {
	ctx := WithApproval(t.Context(), "owner", "")
	s, store, upstream, in := predictionFixture(t, predictionStream("A or B."), predictionStream("B saves time."), predictionStream("Show the B timeline."))
	first, err := s.StartGenerationBatch(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	waitForBatch(t, store, first.Batch.ID, persistence.GenerationBatchCompleted)
	in.Body, in.ClientRequestID = "Which is faster?", "second"
	second, err := s.StartGenerationBatch(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	waitForBatch(t, store, second.Batch.ID, persistence.GenerationBatchCompleted)
	b := second.Batch
	r := PredictionRequest{ConversationID: in.ConversationID, GenerationID: b.Targets[0].Generation.ID}
	if p := s.PredictFollowUp(ctx, "another", b.ID, r); p != (Prediction{}) {
		t.Fatal("a different session consumed the prediction")
	}
	var wg sync.WaitGroup
	results := make(chan Prediction, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- s.PredictFollowUp(ctx, "owner", b.ID, r)
		}()
	}
	wg.Wait()
	if (<-results).Text+(<-results).Text != "Show the B timeline." {
		t.Fatal("expected exactly one prediction")
	}
	if _, err := s.StartGenerationBatch(ctx, in); err != nil {
		t.Fatal(err)
	}
	if s.PredictFollowUp(ctx, "owner", b.ID, r) != (Prediction{}) {
		t.Fatal("replay issued a prediction")
	}
	requests := upstream.messagesFor(in.ModelID)
	if len(requests) != 3 || len(requests[2]) != 6 {
		t.Fatalf("unexpected requests: %d", len(requests))
	}
	for i, body := range []string{"Compare the two approaches.", "A or B.", "Which is faster?", "B saves time.", predictionInstruction} {
		if requests[2][i+1].Content != body {
			t.Fatalf("wrong prediction context at %d", i)
		}
	}
	if limit := upstream.parametersFor(in.ModelID)[2].MaxTokens; limit == nil || *limit != 128 {
		t.Fatal("missing output cap")
	}
	view, err := store.LoadConversation(ctx, in.ConversationID)
	if err != nil || len(view.Messages) != 4 || len(view.GenerationBatches) != 2 {
		t.Fatal("prediction changed history")
	}
}

func TestFollowUpPredictionOnThisMac(t *testing.T) {
	profile := testProfile()
	profile.ID, profile.Kind, profile.Model = localmodels.ProviderID, provider.KindLocal, localmodels.Gemma3ID
	profile.Endpoint = "http://127.0.0.1"
	ctx := WithApproval(t.Context(), "owner", "")
	s, store, _, input := predictionFixtureForProfile(t, profile, predictionStream("A or B."), predictionStream("What is the trade-off?"))
	input.LocalOnly = true
	start, err := s.StartGenerationBatch(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	batch := start.Batch
	waitForBatch(t, store, batch.ID, persistence.GenerationBatchCompleted)
	got := s.PredictFollowUp(ctx, "owner", batch.ID, PredictionRequest{
		ConversationID: input.ConversationID, GenerationID: batch.Targets[0].Generation.ID, LocalOnly: true,
	})
	if got.Text != "What is the trade-off?" || got.Browser != nil {
		t.Fatal("expected a draft from the selected local chat model")
	}
}

func TestPredictionAdmission(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input SendInput
	}{
		{"plain", SendInput{}},
		{"no session", SendInput{}},
		{"comparison", SendInput{}},
		{"web search", SendInput{WebSearchEnabled: true}},
		{"web source", SendInput{WebSourceTokens: []string{"fixture"}}},
		{"attachment", SendInput{Attachments: []documents.Input{{}}}},
		{"card submission", SendInput{Card: &interactive.Submission{}}},
		{"mini app", SendInput{MiniApp: &persistence.MiniAppScope{}}},
		{"app link", SendInput{Body: "Open cove://open/example"}},
		{"phone", SendInput{phone: &PhoneThread{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &Service{}
			ctx := t.Context()
			if tc.name != "no session" {
				ctx = WithApproval(ctx, "owner", "")
			}
			tc.input.PredictFollowUp = true
			batch := persistence.GenerationBatch{ConversationID: "chat", Targets: []persistence.GenerationTarget{{}}}
			if tc.name == "comparison" {
				batch.Targets = append(batch.Targets, persistence.GenerationTarget{})
			}
			s.startMu.Lock()
			defer s.startMu.Unlock()
			s.offerPrediction(ctx, tc.input, batch, testProfile())
			if (s.predictions["chat"] != nil) != (tc.name == "plain") {
				t.Fatal("unexpected permission for a background request")
			}
		})
	}
}

type pausedPredictionStore struct {
	*persistence.SQLiteStore
	loaded chan struct{}
	resume chan struct{}
}

func (s *pausedPredictionStore) LoadPredictionTurns(ctx context.Context, batchID, generationID string) ([]persistence.ContextItem, error) {
	turns, err := s.SQLiteStore.LoadPredictionTurns(ctx, batchID, generationID)
	close(s.loaded)
	select {
	case <-s.resume:
	case <-ctx.Done():
	}
	return turns, err
}

func TestRetryRevokesPendingPrediction(t *testing.T) {
	ctx := WithApproval(t.Context(), "owner", "")
	s, store, upstream, in := predictionFixture(t, predictionStream("Original."), predictionStream("Retried."), predictionStream("Stale draft."))
	paused := &pausedPredictionStore{SQLiteStore: store, loaded: make(chan struct{}), resume: make(chan struct{})}
	s.store = paused
	start, err := s.StartGenerationBatch(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	batch := start.Batch
	waitForBatch(t, store, batch.ID, persistence.GenerationBatchCompleted)

	// Keep the first tab's prediction live while a second tab retries the answer.
	target := batch.Targets[0]
	result := make(chan Prediction, 1)
	go func() {
		result <- s.PredictFollowUp(ctx, "owner", batch.ID, PredictionRequest{
			ConversationID: in.ConversationID, GenerationID: target.Generation.ID,
		})
	}()
	select {
	case <-paused.loaded:
	case <-result:
		t.Fatal("prediction ended before reading the original answer")
	}
	_, err = s.RetryGenerationTarget(WithApproval(t.Context(), "other", ""), target.ID, "retry")
	if err != nil {
		close(paused.resume)
		t.Fatal(err)
	}
	waitForBatch(t, store, batch.ID, persistence.GenerationBatchCompleted)
	close(paused.resume)
	if draft := <-result; draft != (Prediction{}) {
		t.Error("prediction for the replaced answer returned a draft")
	}
	if got := len(upstream.messagesFor(in.ModelID)); got != 2 {
		t.Fatalf("expected only the original send and its retry, got %d requests", got)
	}
}

func TestFollowUpPredictionGuards(t *testing.T) {
	for _, tc := range []string{"off", "local only", "sensitive", "archived", "changed profile", "stopped", "superseded", "model changed"} {
		t.Run(tc, func(t *testing.T) {
			ctx := WithApproval(t.Context(), "owner", "")
			stream := predictionStream("Saved answer")
			if tc == "stopped" {
				stream = &fakeStream{events: []provider.Event{{Type: provider.EventStopped}}}
			}
			s, store, up, in := predictionFixture(t, stream, predictionStream("Unexpected"))
			in.PredictFollowUp = tc != "off"
			if tc == "sensitive" {
				in.Body = "Email me at fixture@example.com"
			}
			start, err := s.StartGenerationBatch(ctx, in)
			if err != nil {
				t.Fatal(err)
			}
			b := start.Batch
			state := persistence.GenerationBatchCompleted
			if tc == "stopped" {
				state = persistence.GenerationBatchStopped
			}
			waitForBatch(t, store, b.ID, state)
			switch tc {
			case "archived":
				if err := store.SetConversationArchived(ctx, in.ConversationID, true); err != nil {
					t.Fatal(err)
				}
			case "changed profile":
				p := testProfile()
				p.Endpoint = "https://different.example"
				s.profiles = fakeProviderSource{profile: p}
			case "superseded":
				in.ClientRequestID = "newer"
				next, err := s.StartGenerationBatch(ctx, in)
				if err != nil {
					t.Fatal(err)
				}
				waitForBatch(t, store, next.Batch.ID, persistence.GenerationBatchCompleted)
			case "model changed":
				s.settings = store
				if err := store.UpdateSettings(ctx, persistence.Settings{Theme: "system", Locale: "system", ActiveModelSet: []persistence.ActiveModelTarget{{ProviderID: in.ProviderID, ModelID: "different"}}}); err != nil {
					t.Fatal(err)
				}
			}
			r := PredictionRequest{ConversationID: in.ConversationID, GenerationID: b.Targets[0].Generation.ID, LocalOnly: tc == "local only"}
			if p := s.PredictFollowUp(ctx, "owner", b.ID, r); p != (Prediction{}) {
				t.Fatal("unexpected result")
			}
			count := 1
			if tc == "superseded" {
				count++
			}
			if len(up.messagesFor(in.ModelID)) != count {
				t.Fatal("unexpected provider request")
			}
		})
	}
}

func TestFollowUpPredictionNearAIUsesBrowser(t *testing.T) {
	for _, tc := range []struct {
		name, mode                     string
		gatewayReceipt, skip, wantPlan bool
	}{
		{"private", provider.PrivacyModePrivateTEE, false, false, true},
		{"incognito", provider.PrivacyModeIncognito, true, false, true},
		{"chutes", provider.PrivacyModeChutes, true, false, true},
		{"no private downgrade", provider.PrivacyModePrivateTEE, true, false, false},
		{"skipped gateway reply", provider.PrivacyModeIncognito, true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, store, c := secureWatchdogFixture(t)
			profiles := s.profiles.(classifiedProviderSource)
			profiles.metadata = provider.ModelMetadata{PrivacyMode: tc.mode, Verifiable: tc.mode == provider.PrivacyModePrivateTEE}
			s.profiles = profiles
			ctx := WithApproval(t.Context(), "owner", "")
			start, err := s.StartGenerationBatch(ctx, SendInput{ConversationID: c.ID, ClientRequestID: "paid", ProviderID: "nearai", ModelID: "model-a", PredictFollowUp: true, Body: "Help me choose."})
			if err != nil {
				t.Fatal(err)
			}
			batchID, id := start.Batch.ID, start.Batch.Targets[0].Generation.ID
			prepareSecureResponse(t, s, id)
			settlement := verifiedSettlement(id)
			if tc.gatewayReceipt {
				settlement.Verification.Status, settlement.Verification.SignatureKind = persistence.VerificationGateway, "gateway"
			}
			if _, err = s.SettleSecureGeneration(ctx, settlement); err != nil {
				t.Fatal(err)
			}
			if tc.skip {
				if err := s.SkipGenerationBatchContext(ctx, batchID); err != nil {
					t.Fatal(err)
				}
			}
			p := s.PredictFollowUp(ctx, "owner", batchID, PredictionRequest{ConversationID: c.ID, GenerationID: id})
			if (p.Browser != nil) != tc.wantPlan || p.Text != "" || s.provider.(*fakeProvider).streamCalls() != 0 {
				t.Fatal("unexpected verified inference route")
			}
			if plan := p.Browser; plan != nil && (plan.Snapshot.PrivacyMode != tc.mode || len(plan.Messages) != 4 || plan.Messages[2].Content != "Verified fixture answer") {
				t.Fatal("prediction changed verification mode or used the wrong turn")
			}
			b, err := store.GetGenerationBatch(ctx, batchID)
			if err != nil || b.ContextSkipped != tc.skip || (b.SelectedGenerationID != "") == tc.gatewayReceipt {
				t.Fatal("prediction changed the saved context selection")
			}
		})
	}
}

func TestPredictionExcerptsAreBounded(t *testing.T) {
	text := predictionExcerpt(strings.Repeat("\u8bed", 800), 600)
	if len([]rune(text)) != 605 || strings.ContainsRune(text, '\ufffd') {
		t.Fatal("invalid excerpt")
	}
}

func TestPredictionLimitsContextToFourRecentExchanges(t *testing.T) {
	ctx := WithApproval(t.Context(), "owner", "")
	s, store, up, in := predictionFixture(t,
		predictionStream("First answer"), predictionStream("Second answer"),
		predictionStream("Third answer"), predictionStream("Fourth answer"),
		predictionStream("Latest answer"), predictionStream("Make a table."))
	var batch persistence.GenerationBatch
	for _, prompt := range []string{"First", "Second", "Third", "Fourth", "Latest"} {
		in.ClientRequestID, in.Body = prompt, prompt
		start, err := s.StartGenerationBatch(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		batch = start.Batch
		waitForBatch(t, store, batch.ID, persistence.GenerationBatchCompleted)
	}
	s.PredictFollowUp(ctx, "owner", batch.ID, PredictionRequest{
		ConversationID: in.ConversationID, GenerationID: batch.Targets[0].Generation.ID,
	})
	requests := up.messagesFor(in.ModelID)
	if len(requests) != 6 || len(requests[5]) != 10 || requests[5][1].Content != "Second" || requests[5][8].Content != "Latest answer" {
		t.Fatal("prediction must use only the latest four exchanges in chronological order")
	}
}

func TestPredictionSkipsSensitiveAnswerWithoutCreatingAReview(t *testing.T) {
	ctx := WithApproval(t.Context(), "owner", "")
	s, store, up, in := predictionFixture(t, predictionStream("Contact fixture@example.com"), predictionStream("Unexpected"))
	policy, err := OpenPrivacy(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.SetPrivacy(policy)
	start, err := s.StartGenerationBatch(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	b := start.Batch
	waitForBatch(t, store, b.ID, persistence.GenerationBatchCompleted)
	s.PredictFollowUp(ctx, "owner", b.ID, PredictionRequest{
		ConversationID: in.ConversationID, GenerationID: b.Targets[0].Generation.ID,
	})
	policy.mu.Lock()
	defer policy.mu.Unlock()
	if len(up.messagesFor(in.ModelID)) != 1 || len(policy.pending) != 0 {
		t.Fatal("a background operation must skip any request requiring review")
	}
}

func TestPredictionChecksFullTextBeforeExcerpt(t *testing.T) {
	for _, field := range []string{"question", "answer"} {
		t.Run(field, func(t *testing.T) {
			limit := 600
			if field == "answer" {
				limit = 1400
			}
			const value = "EXAMPLE_VALUE"
			body := strings.Repeat("a", limit) + " password=" + value + " " + strings.Repeat("b", limit/2-len(value)-1)
			excerpt := predictionExcerpt(body, limit)
			if !sensitive.MatchString(body) || sensitive.MatchString(excerpt) || !strings.Contains(excerpt, value) {
				t.Fatal("invalid boundary fixture")
			}
			turn := persistence.ContextItem{UserBody: "First question", AssistantBody: "First answer"}
			if field == "question" {
				turn.UserBody = body
			} else {
				turn.AssistantBody = body
			}
			turns := []persistence.ContextItem{turn, {UserBody: "Latest question", AssistantBody: "Latest answer"}}
			if predictionMessages(turns, false) != nil {
				t.Fatal("review-required text in history was clipped before checking")
			}
		})
	}
}

func TestPredictionUsesOnlyVisibleProse(t *testing.T) {
	for _, prefix := range []string{"<think>hidden</think>", "<reasoning>hidden</reasoning>", "<ANALYSIS>hidden</ANALYSIS>", "<analysis>first</analysis>\n<Think>second</Think>"} {
		turn := persistence.ContextItem{UserBody: "Question", AssistantBody: prefix + " Visible answer"}
		got := predictionMessages([]persistence.ContextItem{turn}, false)
		if len(got) != 4 || got[2].Content != "Visible answer" {
			t.Fatal("prediction included reasoning or lost answer text")
		}
	}
	const card = `{"cove_ui":1,"title":"Choose","children":[{"type":"Choice","options":["First","Second"]}],"continue":"Next"}`
	for _, body := range []string{"<analysis>unfinished", "<reasoning>hidden</reasoning>", "<think>first</analysis>", card, "Body\n" + card + "\n" + card, "Body\n```json\n" + card, "```cove-card-v3\n{}", "```cove-ui\n{}"} {
		turn := persistence.ContextItem{UserBody: "Question", AssistantBody: body}
		if predictionMessages([]persistence.ContextItem{turn}, false) != nil {
			t.Fatal("prediction included incomplete reasoning or a UI payload")
		}
	}
}

func TestPredictionKeepsOnlyCardProse(t *testing.T) {
	const payload = "{\"cove_ui\":1,\"title\":\"Hidden card\",\"options\":[\"Do not send\"]}"
	for _, block := range []string{
		payload, "```cove-ui v1\n" + payload + "\n```",
		"```json\n" + payload + "\n```",
		"```cove-card-v3\n" + payload + "\n```",
		"```cove-ui\r\n" + payload + "\r\n```",
		"```cove-ui\n{\"cove_ui\":2,\"title\":\"Hidden visual\"}\n```",
	} {
		mixed := "<think>Hidden reasoning</think>Before\n" + block + "\nAfter"
		for _, local := range []bool{true, false} {
			got := predictionMessages([]persistence.ContextItem{
				{UserBody: "First", AssistantBody: mixed},
				{UserBody: "Card only", AssistantBody: block},
				{UserBody: "Last", AssistantBody: mixed},
			}, local)
			if len(got) != 6 || got[1].Content != "First" || got[3].Content != "Last" ||
				got[2].Content != "Before\n\nAfter" || got[4].Content != "Before\n\nAfter" {
				t.Fatal("expected only the surrounding prose in both exchanges")
			}
		}
	}
}

func TestPredictionOmitsUnusableHistoryButNeedsCurrentProse(t *testing.T) {
	visible := persistence.ContextItem{UserBody: "First", AssistantBody: "Visible"}
	for _, body := range []string{
		"Visible\n```cove-ui\n{\"title\":\"Truncated\"",
		"Visible\n```cove-ui\n{}\n```\n```cove-ui\n{}\n```",
		"```cove-ui\n{}\n```", "My input" + interactive.ReferenceMarker + "{}",
	} {
		omitted := persistence.ContextItem{UserBody: "Second", AssistantBody: body}
		if got := predictionMessages([]persistence.ContextItem{omitted, visible}, false); len(got) != 4 || got[2].Content != "Visible" {
			t.Fatal("an unusable earlier turn should be omitted")
		}
		if predictionMessages([]persistence.ContextItem{visible, omitted}, false) != nil {
			t.Fatal("do not predict against stale history")
		}
	}
}
