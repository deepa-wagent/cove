package chat

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/tokenfunplus/cove/services/local-service/internal/localmodels"
	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
	"github.com/tokenfunplus/cove/services/local-service/internal/provider"
)

// Verify that workers reached the provider, even if another request is blocked
// in Recv. A successful database insert alone does not demonstrate parallelism.
type admissionProbe struct {
	provider.Provider
	starts chan string
}

func (p admissionProbe) Stream(ctx context.Context, in provider.CompletionInput) (provider.CompletionStream, error) {
	select {
	case p.starts <- in.Profile.ID:
		return &timeoutStream{}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (p admissionProbe) expect(t *testing.T, id string) {
	t.Helper()
	select {
	case got := <-p.starts:
		if got != id {
			t.Fatalf("started %q instead of %q", got, id)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("%q never reached the provider", id)
	}
}

func TestIndependentBatchAdmissionReplayRetryAndDeletion(t *testing.T) {
	ctx := t.Context()
	store, err := persistence.OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	upstream := admissionProbe{starts: make(chan string, 4)}
	s := NewService(store, fakeProviderProfiles("one", "two"), upstream)
	defer s.ClearChatData(ctx)
	start := func(id string) (SendInput, persistence.GenerationBatch) {
		t.Helper()
		c, err := store.CreateConversation(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		in := SendInput{ConversationID: c.ID, ClientRequestID: id, ProviderID: id, ModelID: "model", Body: "Question"}
		b, err := s.StartGenerationBatch(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		upstream.expect(t, id)
		return in, b.Batch
	}
	first, a := start("one")
	second, b := start("two")
	if err := s.DeleteConversation(ctx, ""); err == nil {
		t.Fatal("missing conversation identity must not cancel work")
	}
	if replay, err := s.StartGenerationBatch(ctx, first); err != nil || replay.Batch.ID != a.ID {
		t.Fatal("idempotent replay failed", err)
	}
	second.ClientRequestID = first.ClientRequestID
	if replay, err := s.StartGenerationBatch(ctx, second); !errors.Is(err, ErrGenerationRequestConflict) || replay.Batch.ID != "" {
		t.Fatal("replayed a batch from a different conversation", err)
	}
	second.ClientRequestID = "duplicate"
	if _, err := s.StartGenerationBatch(ctx, second); !errors.Is(err, ErrGenerationBatchInProgress) {
		t.Fatal("two overlapping turns in one conversation", err)
	}
	if _, err := s.CancelGenerationBatch(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RetryGenerationTarget(ctx, a.Targets[0].ID, "retry"); err != nil {
		t.Fatal(err)
	}
	upstream.expect(t, "one")
	if err := s.DeleteConversation(ctx, a.ConversationID); err != nil {
		t.Fatal(err)
	}
	other, err := s.GetGenerationBatch(ctx, b.ID)
	if err != nil || isTerminal(other.Targets[0].Generation.State) || !s.ActiveModelSetInUse() {
		t.Fatal("deleting the first conversation stopped the second", err)
	}
	if _, err := s.CancelGenerationBatch(ctx, b.ID); err != nil || s.HasActiveGenerationBatch() {
		t.Fatal("worker still active after cancellation", err)
	}
}

func TestBrowserGenerationAdmissionIsScopedToConversation(t *testing.T) {
	s, store, first := secureWatchdogFixture(t)
	ctx := t.Context()
	second, err := store.CreateConversation(ctx, "Other browser")
	if err != nil {
		t.Fatal(err)
	}
	startWatchdogBatch(t, s, first.ID, "first")
	b := startWatchdogBatch(t, s, second.ID, "second")
	if err := s.DeleteConversation(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartGenerationBatch(ctx, SendInput{ConversationID: second.ID, ClientRequestID: "next", Body: "Question"}); !errors.Is(err, ErrGenerationBatchInProgress) {
		t.Fatal("other browser no longer owns its conversation", err)
	}
	if _, err := s.CancelGenerationBatch(ctx, b.ID); err != nil || s.HasActiveGenerationBatch() {
		t.Fatal("watchdog still active", err)
	}
}

func TestPhoneAndTransientLocalWorkDoNotReserveDesktopSelection(t *testing.T) {
	ctx := t.Context()
	store, err := persistence.OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	profiles := fakeProviderProfiles("cloud")
	profiles.profiles[localmodels.ProviderID] = provider.Profile{ID: localmodels.ProviderID, Kind: provider.KindLocal, Model: localmodels.ChatID}
	upstream := admissionProbe{starts: make(chan string, 4)}
	s := NewService(store, profiles, upstream)
	defer s.ClearChatData(ctx)
	defer s.StopAppTask("", "")
	c, err := store.CreateConversation(ctx, "Desktop")
	if err != nil {
		t.Fatal(err)
	}
	desktop, err := s.StartGenerationBatch(ctx, SendInput{ConversationID: c.ID, ClientRequestID: "desktop", ProviderID: "cloud", ModelID: "model", Body: "Question"})
	if err != nil {
		t.Fatal(err)
	}
	upstream.expect(t, "cloud")
	thread, err := s.OpenPhoneThread(ctx, localmodels.ChatID, func() {})
	if err != nil {
		t.Fatal(err)
	}
	defer thread.Close()
	phone, err := thread.Send(ctx, "mobile", "Question")
	if err != nil {
		t.Fatal(err)
	}
	upstream.expect(t, localmodels.ProviderID)
	if _, err := s.CancelGenerationBatch(ctx, desktop.Batch.ID); err != nil || s.ActiveModelSetInUse() || !s.localModelInUse(localmodels.ChatID) {
		t.Fatal("phone activity was not isolated from desktop settings", err)
	}
	result := make(chan error, 1)
	go func() {
		_, err := s.TemporaryChat(ctx, localmodels.Gemma3ID, []string{"Question"})
		result <- err
	}()
	upstream.expect(t, localmodels.ProviderID)
	if !s.localModelInUse(localmodels.Gemma3ID) {
		t.Fatal("transient model was not protected")
	}
	s.StopAppTask("preview", "")
	if !s.localModelInUse(localmodels.Gemma3ID) {
		t.Fatal("stopping one app interrupted an unrelated exchange")
	}
	s.ShutdownTransient()
	if err := <-result; err == nil || s.localModelInUse(localmodels.Gemma3ID) || !s.localModelInUse(localmodels.ChatID) {
		t.Fatal("transient shutdown did not isolate phone work", err)
	}
	if _, err := s.BrowserTool(ctx, localmodels.ChatID, "Question"); !errors.Is(err, context.Canceled) {
		t.Fatal("admitted a new transient request after shutdown", err)
	}
	if err := s.StreamLocalText(ctx, localmodels.ChatID, "Question", nil); !errors.Is(err, context.Canceled) {
		t.Fatal("admitted desktop inference after shutdown", err)
	}
	if _, err := s.CancelGenerationBatch(ctx, phone.Batch.ID); err != nil || s.HasActiveGenerationBatch() {
		t.Fatal("phone work did not settle", err)
	}
}

type stalledSelection struct {
	profileProviderSource
	entered, resume chan struct{}
}

func (source stalledSelection) ValidateSelection(ctx context.Context, id, model string) error {
	if id == "slow" {
		close(source.entered)
		select {
		case <-source.resume:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return source.profileProviderSource.ValidateSelection(ctx, id, model)
}

func TestSingleGenerationRechecksOwnershipAfterSlowDiscovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	store, err := persistence.OpenSQLite(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	c, err := store.CreateConversation(ctx, "Concurrent submission")
	if err != nil {
		t.Fatal(err)
	}
	source := stalledSelection{fakeProviderProfiles("slow", "fast"), make(chan struct{}), make(chan struct{})}
	upstream := admissionProbe{starts: make(chan string, 2)}
	s := NewService(store, source, upstream)
	defer s.ClearChatData(t.Context())
	result := make(chan error, 1)
	go func() {
		_, err := s.StartGeneration(ctx, SendInput{ConversationID: c.ID, ClientRequestID: "first", ProviderID: "slow", ModelID: "model", Body: "Slow"})
		result <- err
	}()
	select {
	case <-source.entered:
	case <-ctx.Done():
		t.Fatal("provider discovery never started")
	}
	_, err = s.StartGenerationBatch(ctx, SendInput{ConversationID: c.ID, ClientRequestID: "second", ProviderID: "fast", ModelID: "model", Body: "Fast"})
	close(source.resume)
	if err != nil {
		t.Fatal("discovery blocked admission", err)
	}
	upstream.expect(t, "fast")
	if err := <-result; !errors.Is(err, ErrGenerationInProgress) {
		t.Fatal("stale discovery admitted an overlapping turn", err)
	}
}
