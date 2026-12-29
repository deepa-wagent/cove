package chat

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/tokenfunplus/cove/services/local-service/internal/credentials"
	"github.com/tokenfunplus/cove/services/local-service/internal/localmodels"
	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
	"github.com/tokenfunplus/cove/services/local-service/internal/provider"
)

func appTaskStore(t *testing.T) *persistence.SQLiteStore {
	t.Helper()
	ctx := t.Context()
	store, err := persistence.OpenSQLite(filepath.Join(t.TempDir(), "cove.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	err = store.MiniAppTransaction(ctx, func(tx *persistence.MiniAppStore) error {
		if err := tx.AddRelease(persistence.AppRelease{ID: "release", Origin: "local", Digest: "hash", Manifest: json.RawMessage("{}")}); err != nil {
			return err
		}
		return tx.SaveInstance(persistence.AppInstance{ID: "book", Name: "Book", ReleaseID: "release", Revision: 1, Enabled: true, Grants: json.RawMessage("[]")})
	})
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func TestAppTaskAdmissionReplayAndCancellationAreIndependentOfChat(t *testing.T) {
	ctx := t.Context()
	store := appTaskStore(t)
	p := testProfile()
	upstream := &fakeProvider{stream: &timeoutStream{}}
	s := NewServiceWithTimeout(store, fakeProviderSource{profile: p}, upstream, time.Minute)
	defer s.StopAppTask("", "")
	in := AppTaskInput{Instance: "book", ID: "job", Fingerprint: "a", Request: "{}", Prompt: "sample", ProviderID: p.ID, ModelID: p.Model, Destination: p.Endpoint, LocalOnly: true}
	allow := func() error { return nil }
	if _, err := s.StartAppTask(ctx, in, allow); !errors.Is(err, ErrLocalOnly) {
		t.Fatal(err)
	}
	in.LocalOnly = false
	in.Destination = "https://other.example"
	if _, err := s.StartAppTask(ctx, in, allow); !errors.Is(err, ErrAppDestination) {
		t.Fatal(err)
	}
	in.Destination = p.Endpoint
	if task, err := s.StartAppTask(ctx, in, allow); err != nil || task.State != "running" {
		t.Fatal(task, err)
	}
	if _, err := s.StartAppTask(ctx, in, allow); err != nil {
		t.Fatal("idempotent replay", err)
	}
	if !s.HasActiveGenerationBatch() || s.appUsesLocalModel("") {
		t.Fatal("expected an active cloud app task")
	}
	other := in
	other.ID = "another"
	if _, err := s.StartAppTask(ctx, other, allow); !errors.Is(err, ErrAppTaskBusy) {
		t.Fatal("concurrent work admitted on the same instance", err)
	}
	s.StopAppTask("another-book", "job")
	if !s.HasActiveGenerationBatch() {
		t.Fatal("cancelled another instance's job")
	}
	s.StopAppTask("book", "job")
	task, err := store.AppTask(ctx, "book", "job")
	if err != nil || task.State != "cancelled" {
		t.Fatal(task, err)
	}
	if s.HasActiveGenerationBatch() {
		t.Fatal("cancelled task still active")
	}
	upstream.stream = &fakeStream{events: []provider.Event{{Type: provider.EventDelta, Delta: "candidate"}, {Type: provider.EventCompleted}}}
	in.ID = "next"
	if _, err := s.StartAppTask(ctx, in, allow); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for s.HasActiveGenerationBatch() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	task, err = store.AppTask(ctx, "book", "next")
	if err != nil || task.Result != "candidate" || task.State != "completed" {
		t.Fatal(task, err)
	}
	history, err := store.ListConversations(ctx)
	if err != nil || len(history) != 0 {
		t.Fatal("app job created a conversation", err)
	}
}

func addAppTaskInstance(t *testing.T, store *persistence.SQLiteStore, id string) {
	t.Helper()
	if err := store.MiniAppTransaction(t.Context(), func(tx *persistence.MiniAppStore) error {
		return tx.SaveInstance(persistence.AppInstance{ID: id, Name: id, ReleaseID: "release", Revision: 1, Enabled: true, Grants: json.RawMessage("[]")})
	}); err != nil {
		t.Fatal(err)
	}
}

func TestAppTasksRunAlongsideChatAndStopByInstance(t *testing.T) {
	ctx := t.Context()
	store := appTaskStore(t)
	addAppTaskInstance(t, store, "notes")
	p := testProfile()
	upstream := &fakeProvider{stream: &timeoutStream{}}
	s := NewServiceWithTimeout(store, fakeProviderSource{profile: p}, upstream, time.Minute)
	defer s.StopAppTask("", "")
	start := func(instance, id string) {
		t.Helper()
		in := AppTaskInput{Instance: instance, ID: id, Fingerprint: instance, Request: "{}", Prompt: instance,
			ProviderID: p.ID, ModelID: p.Model, Destination: p.Endpoint}
		if task, err := s.StartAppTask(ctx, in, func() error { return nil }); err != nil || task.State != "running" {
			t.Fatalf("starting %s task: %v %v", instance, task, err)
		}
	}
	assertState := func(instance, id, state string) {
		t.Helper()
		if task, err := store.AppTask(ctx, instance, id); err != nil || task.State != state {
			t.Fatalf("%s task state: got %v %v, want %s", instance, task, err, state)
		}
	}
	start("book", "shared-id")
	conv, err := store.CreateConversation(ctx, "Independent chat")
	if err != nil {
		t.Fatal(err)
	}
	batch, err := s.StartGenerationBatch(ctx, SendInput{ConversationID: conv.ID, ClientRequestID: "chat", Body: "Question", ProviderID: p.ID, ModelID: p.Model})
	if err != nil {
		t.Fatal("app task blocked chat", err)
	}
	defer s.CancelGenerationBatch(ctx, batch.Batch.ID)
	start("notes", "shared-id")
	deadline := time.Now().Add(5 * time.Second)
	for upstream.streamCalls() < 3 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if calls := upstream.streamCalls(); calls != 3 {
		t.Fatalf("wanted three independent calls, got %d", calls)
	}
	s.StopAppTask("book", "shared-id")
	assertState("book", "shared-id", "cancelled")
	assertState("notes", "shared-id", "running")
	if current, err := store.GetGenerationBatch(ctx, batch.Batch.ID); err != nil || isTerminalBatch(current.State) {
		t.Fatalf("stopping the app interrupted Chat: %v %v", current.State, err)
	}
	if _, err := s.CancelGenerationBatch(ctx, batch.Batch.ID); err != nil {
		t.Fatal(err)
	}
	assertState("notes", "shared-id", "running")
	start("book", "restart")
	s.StopAppTask("", "")
	assertState("notes", "shared-id", "cancelled")
	assertState("book", "restart", "cancelled")
	if s.appTaskBusy() {
		t.Fatal("shutdown left a task active")
	}
	late := AppTaskInput{Instance: "book", ID: "late", ProviderID: p.ID, ModelID: p.Model, Destination: p.Endpoint}
	if _, err := s.StartAppTask(ctx, late, func() error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatal("shutdown left app admission open", err)
	}
}

func TestAppTaskLocalModelUsageTracksOnlyItsTarget(t *testing.T) {
	p := testProfile()
	p.Kind, p.ID, p.Model = provider.KindLocal, localmodels.ProviderID, localmodels.ChatID
	s := NewServiceWithTimeout(appTaskStore(t), fakeProviderSource{profile: p}, &fakeProvider{stream: &timeoutStream{}}, time.Minute)
	defer s.StopAppTask("", "")
	in := AppTaskInput{Instance: "book", ID: "local", Fingerprint: "job", Request: "{}", Prompt: "sample",
		ProviderID: p.ID, ModelID: p.Model, Destination: p.Endpoint, LocalOnly: true}
	if _, err := s.StartAppTask(t.Context(), in, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if !s.appUsesLocalModel("") || !s.appUsesLocalModel(p.Model) || s.appUsesLocalModel("unrelated") {
		t.Fatal("incorrect model removal protection")
	}
	s.StopAppTask(in.Instance, in.ID)
	if s.appUsesLocalModel("") {
		t.Fatal("cancelled task still uses its model")
	}
}

func TestClosingAppViewCancelsAdmittedTask(t *testing.T) {
	ctx := t.Context()
	view, closeView := context.WithCancel(ctx)
	defer closeView()
	store := appTaskStore(t)
	profile := testProfile()
	s := NewServiceWithTimeout(store, fakeProviderSource{profile: profile}, &fakeProvider{stream: &timeoutStream{}}, time.Minute)
	defer s.StopAppTask("", "")
	in := AppTaskInput{ViewLifetime: view, Instance: "book", ID: "job", Fingerprint: "a", Request: "{}", Prompt: "sample",
		ProviderID: profile.ID, ModelID: profile.Model, Destination: profile.Endpoint}
	allow := func() error { return nil }
	if task, err := s.StartAppTask(ctx, in, allow); err != nil || task.State != "running" {
		t.Fatal(task, err)
	}
	closeView()
	deadline := time.Now().Add(5 * time.Second)
	for s.HasActiveGenerationBatch() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if s.HasActiveGenerationBatch() {
		t.Fatal("closing the view should stop its task")
	}
	task, err := store.AppTask(ctx, "book", "job")
	if err != nil || task.State != "cancelled" {
		t.Fatal(task, err)
	}
}

func TestNativeAppProposalProducesEditableInputs(t *testing.T) {
	delta := provider.ToolCallDelta{Index: 0}
	delta.ID = "tool_1"
	delta.Type = "function"
	delta.Function.Name = "choice_1"
	delta.Function.Arguments = `{"title":`
	rest := provider.ToolCallDelta{Index: 0}
	rest.Function.Arguments = `"An essay"}`
	upstream := &fakeProvider{stream: &fakeStream{events: []provider.Event{
		{Type: provider.EventDelta, ToolCalls: []provider.ToolCallDelta{delta}},
		{Type: provider.EventDelta, ToolCalls: []provider.ToolCallDelta{rest}},
		{Type: provider.EventCompleted},
	}}}
	s := &Service{provider: upstream}
	result, err := s.readAppCompletion(t.Context(), provider.CompletionInput{Tools: []provider.Tool{{Type: "function", Function: provider.ToolFunction{Name: "choice_1"}}}})
	if err != nil || result != `{"action":"choice_1","inputs":{"title":"An essay"}}` {
		t.Fatal(result, err)
	}
}

type stalledAppCatalog struct {
	fakeProviderSource
	entered chan struct{}
	release chan struct{}
}

func (catalog stalledAppCatalog) ResolveCatalogAt(ctx context.Context, id, destination string) (provider.Profile, credentials.Secret, []provider.ModelMetadata, error) {
	close(catalog.entered)
	select {
	case <-catalog.release:
		return catalog.profile, catalog.secret, []provider.ModelMetadata{{ID: catalog.profile.Model}}, nil
	case <-ctx.Done():
		return provider.Profile{}, credentials.Secret{}, nil, ctx.Err()
	}
}

func TestAppDiscoveryAllowsChatAndHonorsGrantChanges(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	store := appTaskStore(t)
	profile := testProfile()
	catalog := stalledAppCatalog{fakeProviderSource{profile: profile}, make(chan struct{}), make(chan struct{})}
	upstream := &fakeProvider{stream: &fakeStream{events: []provider.Event{{Type: provider.EventDelta, Delta: "Answer"}, {Type: provider.EventCompleted}}}}
	s := NewServiceWithTimeout(store, catalog, upstream, time.Minute)
	defer s.StopAppTask("", "")
	var grantChanges sync.Mutex
	allowed := true
	revoked := errors.New("grant revoked")
	in := AppTaskInput{Instance: "book", ID: "job", Fingerprint: "fixture", Prompt: "Material", Request: "{}",
		ProviderID: profile.ID, ModelID: profile.Model, Destination: profile.Endpoint, InstanceChanges: &grantChanges}
	result := make(chan error, 1)
	go func() {
		_, err := s.StartAppTask(ctx, in, func() error {
			if !allowed {
				return revoked
			}
			return nil
		})
		result <- err
	}()
	select {
	case <-catalog.entered:
	case err := <-result:
		t.Fatalf("catalog was never reached: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	conversation, err := store.CreateConversation(ctx, "Independent chat")
	if err != nil {
		t.Fatal(err)
	}
	start, err := s.StartGenerationBatch(ctx, SendInput{ConversationID: conversation.ID, ClientRequestID: "chat-send", Body: "Question", ProviderID: profile.ID, ModelID: profile.Model})
	if err != nil {
		t.Fatalf("independent chat during catalog discovery: %v", err)
	}
	waitForBatch(t, store, start.Batch.ID, persistence.GenerationBatchCompleted)
	if !grantChanges.TryLock() {
		t.Fatal("app discovery held the instance grant lock")
	}
	allowed = false
	grantChanges.Unlock()
	close(catalog.release)
	if err := <-result; !errors.Is(err, revoked) {
		t.Fatalf("task admitted after revocation: %v", err)
	}
	if upstream.streamCalls() != 1 {
		t.Fatalf("wanted only the Chat completion, got %d", upstream.streamCalls())
	}
	if _, found, err := store.FindAppTask(ctx, "book", "job"); found || err != nil {
		t.Fatalf("unexpected persisted job: found=%v error=%v", found, err)
	}
}

type observedGrantLock struct {
	sync.Mutex
	once    sync.Once
	entered chan struct{}
}

func (l *observedGrantLock) Lock() {
	l.Mutex.Lock()
	l.once.Do(func() { close(l.entered) })
}

func TestWaitingForAppSettlementReleasesSharedGrantLock(t *testing.T) {
	s := NewService(nil, nil, nil)
	changes := &observedGrantLock{entered: make(chan struct{})}
	saving := s.appTask.lock("saving")
	var release sync.Once
	defer release.Do(saving.unlock)
	admit := func(instance string) <-chan struct{} {
		done := make(chan struct{})
		go func() {
			_, unlock := s.lockAppAdmission(AppTaskInput{Instance: instance, InstanceChanges: changes})
			unlock()
			close(done)
		}()
		return done
	}
	waiting := admit("saving")
	<-changes.entered
	select {
	case <-admit("other"):
	case <-time.After(time.Second):
		t.Fatal("an unrelated instance was blocked by a pending save")
	}
	select {
	case <-waiting:
		t.Fatal("admitted work during settlement in the same instance")
	default:
	}
	release.Do(saving.unlock)
	<-waiting
}
