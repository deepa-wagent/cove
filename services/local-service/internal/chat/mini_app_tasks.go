package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/tokenfunplus/cove/services/local-service/internal/localmodels"
	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
	"github.com/tokenfunplus/cove/services/local-service/internal/provider"
)

// AppTaskInput belongs to the invoking instance. Its frozen input and candidate
// output are independent of conversation history and other app instances.
type AppTaskInput struct {
	// InstanceChanges protects the final grant check and worker registration
	// against instance revocation. Catalog discovery runs outside this lock.
	InstanceChanges sync.Locker
	// ViewLifetime, when supplied, also owns the admitted worker after the request returns.
	ViewLifetime                                                                 context.Context
	BrowserOwner                                                                 string
	CandidateSchema                                                              json.RawMessage
	Instance, ID, Fingerprint, Request, Prompt, ProviderID, ModelID, Destination string
	LocalOnly                                                                    bool
	ProposalTools                                                                []provider.Tool
	ValidateProposal                                                             func(string) (string, error)
}
type AppTaskStore interface {
	FindAppTask(context.Context, string, string) (persistence.AppTask, bool, error)
	BeginAppTask(context.Context, string, string, string, string) error
	FinishAppTask(context.Context, string, string, string, string, string) error
}

var ErrAppTaskBusy = errors.New("a model task is already running in this app")
var ErrAppTaskConflict = errors.New("the operation ID was used for a different model request")
var ErrAppBrowserModel = errors.New("this model requires a verified browser generation")
var ErrAppDestination = errors.New("the selected model destination has changed")

func (s *Service) StartAppTask(ctx context.Context, in AppTaskInput, authorize func() error) (persistence.AppTask, error) {
	store, ok := s.store.(AppTaskStore)
	if !ok || s.profiles == nil || s.provider == nil {
		return persistence.AppTask{}, errors.New("model tasks unavailable")
	}
	check := func(w *appTaskWorker) (persistence.AppTask, error) {
		if s.appTask.closed {
			return persistence.AppTask{}, context.Canceled
		}
		if in.ViewLifetime != nil {
			if err := in.ViewLifetime.Err(); err != nil {
				return persistence.AppTask{}, err
			}
		}
		if err := authorize(); err != nil {
			return persistence.AppTask{}, err
		}
		task, found, err := w.findProjectedAppTask(ctx, store, in.ID)
		if found && (task.Fingerprint != in.Fingerprint || task.State == "expired") {
			return persistence.AppTask{}, ErrAppTaskConflict
		}
		if found || err != nil {
			return task, err
		}
		if w.pending != nil {
			return persistence.AppTask{}, ErrAppTaskSavePending
		}
		if w.cancel != nil {
			return persistence.AppTask{}, ErrAppTaskBusy
		}
		return persistence.AppTask{}, nil
	}
	w, unlock := s.lockAppAdmission(in)
	existing, err := check(w)
	unlock()
	if err != nil || existing.ID != "" {
		return existing, err
	}
	if in.LocalOnly && (in.ProviderID != localmodels.ProviderID || !localmodels.IsChatModel(in.ModelID)) {
		return persistence.AppTask{}, ErrLocalOnly
	}

	c, resolveErr := s.resolveAppTarget(ctx, in)
	w, unlock = s.lockAppAdmission(in)
	defer unlock()
	if existing, err := check(w); err != nil || existing.ID != "" {
		return existing, err
	}
	if resolveErr != nil {
		return persistence.AppTask{}, resolveErr
	}
	if c.profile.Kind == provider.KindNearAIPreset && (!c.isSecure() || in.BrowserOwner == "" || in.ValidateProposal != nil || len(in.ProposalTools) > 0) {
		return persistence.AppTask{}, ErrAppBrowserModel
	}
	if in.LocalOnly && c.profile.Kind != provider.KindLocal {
		return persistence.AppTask{}, ErrLocalOnly
	}
	if c.profile.Endpoint != in.Destination {
		return persistence.AppTask{}, ErrAppDestination
	}
	if err := s.checkResolvedProfile(ctx, c.profile); err != nil {
		return persistence.AppTask{}, err
	}
	params := persistence.GenerationParameters{}
	if s.settings != nil {
		prefs, err := s.settings.GetSettings(ctx)
		if err != nil {
			return persistence.AppTask{}, err
		}
		params.MaxTokens = prefs.GenerationParameters.MaxTokens
	}
	params = effectiveGenerationParameters(params, c.profile.Kind)
	if c.isSecure() {
		return s.beginBrowserAppTask(ctx, w, in, snapshotFor(c.profile, c.metadata.PrivacyMode), params.MaxTokens)
	}
	if err := store.BeginAppTask(ctx, in.Instance, in.ID, in.Fingerprint, in.Request); err != nil {
		return persistence.AppTask{}, err
	}
	run, cancel := context.WithTimeout(in.lifetime(), s.timeout)
	localModel := ""
	if c.profile.Kind == provider.KindLocal {
		localModel = c.profile.Model
	}
	w.start(in.ID, localModel, cancel)
	go func() {
		input := provider.CompletionInput{Profile: c.profile, Secret: c.secret, Messages: []provider.ProviderMessage{{Role: "user", Content: in.Prompt}}, GenerationParameters: providerGenerationParameters(params)}
		// Cove-managed workers and llama.cpp endpoints support constrained JSON decoding.
		if len(in.CandidateSchema) > 0 && (c.profile.Kind == provider.KindLocal || c.metadata.Owner == "llamacpp" || c.metadata.Owner == "llama.cpp") {
			input.StructuredOutput = &provider.StructuredOutput{Type: "json_schema", JSONSchema: provider.NamedOutputSchema{Name: "app_candidates", Schema: in.CandidateSchema}}
		}
		if c.metadata.ForProvider(c.profile.Kind).Tools {
			input.Tools = in.ProposalTools
		}
		result, err := s.readAppCompletion(run, input)
		if err == nil && in.ValidateProposal != nil {
			result, err = in.ValidateProposal(result)
		}
		w := s.appTask.lock(in.Instance)
		defer w.unlock()
		state, detail := "completed", ""
		if run.Err() == context.Canceled {
			state, result = "cancelled", ""
		} else if err != nil || run.Err() != nil {
			state, result, detail = "failed", "", "The model task did not complete."
		}
		w.settleAppTaskLocked(store, appTaskSettlement{instance: in.Instance, id: in.ID, fingerprint: in.Fingerprint, state: state, result: result, detail: detail})
		w.release()
	}()
	return persistence.AppTask{ID: in.ID, State: "running"}, nil
}

func (in AppTaskInput) lifetime() context.Context {
	if in.ViewLifetime != nil {
		return in.ViewLifetime
	}
	return context.Background()
}

func (s *Service) lockAppAdmission(in AppTaskInput) (*appTaskWorker, func()) {
	// Wait for revocations and this instance's settlement before taking startMu.
	w := s.appTask.lockWithChanges(in.Instance, in.InstanceChanges)
	s.startMu.Lock()
	return w, func() {
		s.startMu.Unlock()
		w.unlock()
		if in.InstanceChanges != nil {
			in.InstanceChanges.Unlock()
		}
	}
}

func (s *Service) readAppCompletion(ctx context.Context, input provider.CompletionInput) (string, error) {
	stream, err := s.provider.Stream(ctx, input)
	if err != nil {
		return "", err
	}
	defer stream.Close()
	return readAppStream(ctx, stream, len(input.Tools) > 0)
}

func readAppStream(ctx context.Context, stream provider.CompletionStream, allowTools bool) (string, error) {
	var out strings.Builder
	var calls provider.ToolCallAccumulator
	for {
		e, err := stream.Recv(ctx)
		if err != nil {
			return "", err
		}
		switch e.Type {
		case provider.EventDelta:
			if len(e.ToolCalls) > 0 {
				if !allowTools {
					return "", errors.New("unexpected model tool call")
				}
				if err := calls.Add(e.ToolCalls); err != nil {
					return "", err
				}
			}
			if e.Reset {
				out.Reset()
			}
			if out.Len()+len(e.Delta) > 128<<10 {
				return "", fmt.Errorf("app output exceeds limit")
			}
			out.WriteString(e.Delta)
		case provider.EventCompleted:
			pending, err := calls.Calls()
			if err != nil {
				return "", err
			}
			if len(pending) > 0 {
				if len(pending) != 1 {
					return "", errors.New("choose one action per proposal")
				}
				call := pending[0].Function
				body, err := json.Marshal(struct {
					Action string          `json:"action"`
					Inputs json.RawMessage `json:"inputs"`
				}{call.Name, json.RawMessage(call.Arguments)})
				return string(body), err
			}
			if strings.TrimSpace(out.String()) == "" {
				return "", errors.New("empty model output")
			}
			return out.String(), nil
		case provider.EventFailed, provider.EventStopped:
			return "", errors.New("model stopped")
		}
	}
}
