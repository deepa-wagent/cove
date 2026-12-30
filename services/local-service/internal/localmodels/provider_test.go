package localmodels

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tokenfunplus/cove/services/local-service/internal/provider"
)

func TestInstalledChatModelsHaveIndependentCatalogEntries(t *testing.T) {
	if !platformSupported() {
		t.Skip("native inference is unsupported on this OS version")
	}
	root := t.TempDir()
	helper := filepath.Join(root, "helper")
	if err := os.WriteFile(helper, []byte("fixture helper"), 0700); err != nil {
		t.Fatal(err)
	}
	weights := []byte("synthetic chat weights")
	digest := sha256.Sum256(weights)
	original := Registry
	Registry = append([]Model(nil), Registry...)
	t.Cleanup(func() { Registry = original })
	for i := range Registry {
		Registry[i].SHA256 = hex.EncodeToString(digest[:])
		Registry[i].Bytes = int64(len(weights))
	}
	manager := New(root, helper)
	defer manager.Close()
	ctx := context.Background()
	install := func(id string) {
		model, _ := Lookup(id)
		if err := manager.files.Install(ctx, id, model.SHA256, model.Bytes, bytes.NewReader(weights), nil); err != nil {
			t.Fatal(err)
		}
	}
	install(Qwen3AbliteratedID)
	if !manager.Profile().Configured {
		t.Fatal("Qwen3 alone did not configure the managed Provider")
	}
	result, err := (RoutedProvider{Local: manager}).Validate(ctx, provider.ValidateInput{Profile: manager.Profile()})
	if err != nil || len(result.Models) != 1 || result.Models[0] != Qwen3AbliteratedID {
		t.Fatal("the catalog did not identify the installed Qwen3 target")
	}
	install(ChatID)
	if len(manager.Metadata()) != 2 {
		t.Fatal("installing a second chat model replaced the first")
	}
	additional := []string{
		Qwen3FourBAbliteratedID, Qwen3EightBAbliteratedID, HuihuiQwen35FourBAbliteratedID, HuihuiQwen35NineBAbliteratedID,
		Qwen15BID, QwenCoder15BID, Gemma3ID, Qwen35TwoBID, LFM2ID, Ministral3ID,
		Qwen35FourBID, Gemma3FourBID, Phi4MiniID, SmolLM3ID,
	}
	for _, id := range additional {
		install(id)
	}
	metadata := manager.Metadata()
	if len(metadata) != len(additional)+2 {
		t.Fatal("the catalog did not retain all installed chat targets")
	}
	owners := map[string]string{
		Qwen3AbliteratedID: "mlabonne / Qwen", Qwen3FourBAbliteratedID: "mlabonne / Qwen", Qwen3EightBAbliteratedID: "mlabonne / Qwen",
		HuihuiQwen35FourBAbliteratedID: "huihui-ai / Qwen", HuihuiQwen35NineBAbliteratedID: "huihui-ai / Qwen",
		Gemma3ID: "Google", Gemma3FourBID: "Google", Qwen35TwoBID: "Qwen", Qwen35FourBID: "Qwen",
		LFM2ID: "Liquid AI", Ministral3ID: "Mistral AI", Phi4MiniID: "Microsoft", SmolLM3ID: "Hugging Face",
	}
	for _, model := range metadata {
		if owner, ok := owners[model.ID]; ok {
			if model.Owner != owner || model.Description == "" || len(model.Capabilities) != 1 || model.Capabilities[0] != "text_input" {
				t.Fatalf("%s lost its publisher or text-only metadata", model.ID)
			}
			delete(owners, model.ID)
		}
	}
	if len(owners) != 0 {
		t.Fatalf("missing chat targets: %v", owners)
	}
	if err := manager.Remove(ctx, Qwen3AbliteratedID); err != nil {
		t.Fatal(err)
	}
	metadata = manager.Metadata()
	if !manager.Profile().Configured || len(metadata) != len(additional)+1 || metadata[0].ID != ChatID {
		t.Fatal("removing Qwen3 disabled the other installed chat model")
	}
	for _, id := range append(additional, ChatID) {
		if err := manager.Remove(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	if manager.Profile().Configured || len(manager.Metadata()) != 0 {
		t.Fatal("removing every chat target left the managed Provider configured")
	}
}

func TestCancelBeforeResponseHeadersStopsLocalWorker(t *testing.T) {
	for _, model := range Registry {
		if model.Role == "chat" && model.Projector == nil {
			t.Run(model.ID, func(t *testing.T) { testCancelBeforeResponseHeaders(t, model.ID) })
		}
	}
}

func testCancelBeforeResponseHeaders(t *testing.T, modelID string) {
	manager := New(t.TempDir(), "unused")
	defer manager.Close()
	command := exec.Command("/bin/sleep", "30")
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	w := &worker{command: command, done: make(chan struct{}), endpoint: "http://127.0.0.1:1", key: "synthetic-worker-key"}
	go func() { _ = command.Wait(); close(w.done) }()
	manager.workers[modelID] = w
	requested := make(chan struct{})
	w.client = &http.Client{Transport: downloadTransport(func(request *http.Request) (*http.Response, error) {
		close(requested)
		<-request.Context().Done()
		return nil, request.Context().Err()
	})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	activity := make(chan string, 3)
	result := make(chan error, 1)
	go func() {
		_, err := (RoutedProvider{Local: manager}).Stream(ctx, provider.CompletionInput{
			Activity: func(value string) { activity <- value },
			Profile:  provider.Profile{ID: ProviderID, Kind: provider.KindLocal, Name: "Local fixture", Model: modelID, AuthMethod: provider.AuthBearer},
			Messages: []provider.ProviderMessage{{Role: "user", Content: "Test input"}},
		})
		result <- err
	}()
	select {
	case <-requested:
	case err := <-result:
		t.Fatalf("local request failed before transport: %v", err)
	case <-time.After(time.Second):
		t.Fatal("local request never started")
	}
	for _, expected := range []string{"Waiting for local inference…", "Preparing local model…", "Generating on this Mac…"} {
		if got := <-activity; got != expected {
			t.Fatalf("unexpected processing state: %q", got)
		}
	}
	cancel()
	select {
	case err := <-result:
		if err == nil || !errors.Is(ctx.Err(), context.Canceled) {
			t.Fatal("canceled request did not fail")
		}
	case <-time.After(time.Second):
		t.Fatal("local request did not stop")
	}
	select {
	case <-w.done:
	case <-time.After(time.Second):
		t.Fatal("Stop left the local worker alive before response headers")
	}
}

type remoteProbe struct{ provider.Provider }

var errRemoteReached = errors.New("remote provider reached")

func (remoteProbe) Stream(context.Context, provider.CompletionInput) (provider.CompletionStream, error) {
	return nil, errRemoteReached
}

func TestRoutedCloudStreamBypassesBusyLocalInference(t *testing.T) {
	m := New(t.TempDir(), "unused")
	defer m.Close()
	router := RoutedProvider{Local: m, Remote: remoteProbe{}}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := m.acquire(ctx); err != nil {
		t.Fatal(err)
	}
	defer m.release()
	local, stop := context.WithCancel(ctx)
	defer stop()
	queued := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		_, err := router.Stream(local, provider.CompletionInput{
			Profile:  provider.Profile{ID: ProviderID, Kind: provider.KindLocal, Model: ChatID},
			Activity: func(string) { close(queued) },
		})
		result <- err
	}()
	select {
	case <-queued:
	case <-ctx.Done():
		t.Fatal("local request did not reach the scheduler")
	}
	if _, err := router.Stream(ctx, provider.CompletionInput{Profile: provider.Profile{Kind: provider.KindOpenAICompatible}}); !errors.Is(err, errRemoteReached) {
		t.Fatalf("cloud stream blocked behind local inference: %v", err)
	}
	stop()
	if err := <-result; !errors.Is(err, context.Canceled) || !m.InferenceBusy() {
		t.Fatal("cancelling a queued stream changed the owner's lease", err)
	}
}

func TestSpeculativeChatUsesEveryResidentChatModel(t *testing.T) {
	for _, model := range Registry {
		if model.Role != "chat" {
			continue
		}
		t.Run(model.ID, func(t *testing.T) {
			m := New(t.TempDir(), "unused")
			defer m.Close()
			calls := 0
			client := &http.Client{Transport: downloadTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				var payload map[string]any
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Fatal(err)
				}
				if payload["model"] != model.ID || payload["chat_template_kwargs"] != nil || payload["stream_options"] != nil {
					t.Fatal("wrong model or incompatible options on the local request")
				}
				body := "data: {\"choices\":[{\"delta\":{\"content\":\"Tell me more.\"}}]}\n\ndata: [DONE]\n\n"
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			// Simulate an already loaded model without downloading weights.
			m.workers[model.ID] = &worker{client: client, endpoint: "http://127.0.0.1:1", key: "fixture", done: make(chan struct{})}
			defer delete(m.workers, model.ID)
			router := RoutedProvider{Local: m}
			stream, err := router.Stream(t.Context(), provider.CompletionInput{
				Profile:     provider.Profile{ID: ProviderID, Kind: provider.KindLocal, Model: model.ID, AuthMethod: provider.AuthBearer},
				Messages:    []provider.ProviderMessage{{Role: "user", Content: "Predict a follow-up."}},
				Speculative: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer stream.Close()
			var draft string
			for {
				event, err := stream.Recv(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				draft += event.Delta
				if event.Type == provider.EventCompleted {
					break
				}
			}
			if calls != 1 || draft != "Tell me more." {
				t.Fatal("expected one local request and its draft")
			}
		})
	}
}

func TestSpeculativeChatSkipsColdAndBusyWorkers(t *testing.T) {
	m := New(t.TempDir(), "unused")
	defer m.Close()
	router := RoutedProvider{Local: m}
	input := provider.CompletionInput{Profile: provider.Profile{ID: ProviderID, Kind: provider.KindLocal, Model: ChatID}, Speculative: true}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, err := router.Stream(ctx, input); !errors.Is(err, provider.ErrModelUnavailable) || m.InferenceBusy() {
		t.Fatal("cold prediction started a worker or held its lease")
	}
	if err := m.acquire(ctx); err != nil {
		t.Fatal(err)
	}
	defer m.release()
	if _, err := router.Stream(ctx, input); !errors.Is(err, provider.ErrModelUnavailable) || !m.InferenceBusy() {
		t.Fatal("busy prediction waited for the lease or released another owner")
	}
}

func TestSpeculativeCancellationKeepsWarmWorker(t *testing.T) {
	for _, phase := range []string{"before headers", "during stream"} {
		t.Run(phase, func(t *testing.T) {
			m := New(t.TempDir(), "unused")
			defer m.Close()
			cmd := exec.Command("/bin/sleep", "30")
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			w := &worker{command: cmd, done: make(chan struct{}), endpoint: "http://127.0.0.1:1", key: "fixture"}
			go func() { _ = cmd.Wait(); close(w.done) }()
			m.workers[ChatID] = w
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calls := 0
			w.client = &http.Client{Transport: downloadTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if calls == 1 && phase == "before headers" {
					cancel()
					return nil, r.Context().Err()
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("data: [DONE]\n\n"))}, nil
			})}
			router := RoutedProvider{Local: m}
			input := provider.CompletionInput{Speculative: true, Profile: provider.Profile{
				ID: ProviderID, Kind: provider.KindLocal, Name: "Fixture", Model: ChatID, AuthMethod: provider.AuthBearer,
			}}
			stream, err := router.Stream(ctx, input)
			if phase == "before headers" {
				if err == nil || ctx.Err() == nil {
					t.Fatal("expected a canceled request")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				cancel()
				_ = stream.Close()
			}
			if m.workers[ChatID] != w || m.InferenceBusy() {
				t.Fatal("cancellation evicted the worker or held the lease")
			}
			input.Speculative = false
			next, err := router.Stream(t.Context(), input)
			if err != nil {
				t.Fatal(err)
			}
			_ = next.Close()
			if calls != 2 || m.workers[ChatID] != w {
				t.Fatal("foreground send did not reuse the resident worker")
			}
		})
	}
}
