package chat

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/tokenfunplus/cove/services/local-service/internal/localmodels"
	"github.com/tokenfunplus/cove/services/local-service/internal/provider"
)

// BrowserTool runs an isolated local request without opening a conversation.
func (s *Service) BrowserTool(ctx context.Context, model, body string) (string, error) {
	return s.localExchange(ctx, model, []provider.ProviderMessage{{Role: "user", Content: body}}, localExchangeOptions{workspacePrompt: true})
}

// TemporaryChat receives only the transcript in the current dialog. Exclude the workspace prompt.
func (s *Service) TemporaryChat(ctx context.Context, model string, turns []string) (string, error) {
	if len(turns) == 0 || len(turns) > 63 || len(turns)%2 == 0 {
		return "", ErrInvalidTemporaryChat
	}
	size := 0
	messages := make([]provider.ProviderMessage, 0, len(turns))
	for i, body := range turns {
		size += len(body)
		if size > 128<<10 || strings.TrimSpace(body) == "" {
			return "", ErrInvalidTemporaryChat
		}
		role := "user"
		if i%2 != 0 {
			role = "assistant"
		}
		messages = append(messages, provider.ProviderMessage{Role: role, Content: body})
	}
	return s.localExchange(ctx, model, messages, localExchangeOptions{})
}

var ErrInvalidTemporaryChat = errors.New("invalid temporary conversation")

type localExchangeOptions struct {
	workspacePrompt bool
	temperature     *float64
}

func (s *Service) localExchange(ctx context.Context, model string, turns []provider.ProviderMessage, options localExchangeOptions) (string, error) {
	if !localmodels.IsChatModel(model) || s.profiles == nil || s.provider == nil {
		return "", ErrLocalOnly
	}
	targets, prompt, params, err := s.activeModelSet(ctx, SendInput{
		LocalOnly: true, LocalModelID: model, ProviderID: localmodels.ProviderID, ModelID: model,
	})
	if err != nil {
		return "", err
	}
	connections, err := s.resolveTargets(ctx, targets)
	if err != nil {
		return "", err
	}
	c := connections[0]
	if c.profile.Kind != provider.KindLocal || c.profile.ID != localmodels.ProviderID {
		return "", ErrLocalOnly
	}
	s.startMu.Lock()
	if s.appTask.closed {
		s.startMu.Unlock()
		return "", context.Canceled
	}
	if err = s.checkResolvedProfile(ctx, c.profile); err != nil {
		s.startMu.Unlock()
		return "", err
	}
	run, cancel := context.WithTimeout(ctx, s.timeout)
	job := &localExchange{model: model, cancel: cancel, done: make(chan struct{})}
	s.exchanges.add(job)
	s.startMu.Unlock()
	defer s.exchanges.finish(job)
	messages := []provider.ProviderMessage{}
	if options.temperature != nil {
		params.Temperature = options.temperature
	}
	if options.workspacePrompt && strings.TrimSpace(prompt) != "" {
		messages = append(messages, provider.ProviderMessage{Role: "system", Content: prompt})
	}
	messages = append(messages, turns...)
	return s.readAppCompletion(run, provider.CompletionInput{
		Profile: c.profile, Secret: c.secret, Messages: messages,
		GenerationParameters: providerGenerationParameters(effectiveGenerationParameters(params, c.profile.Kind)),
	})
}

// Transient tools have request lifetimes, not Mini App instance ownership.
// Track each request separately so that shutdown can cancel and drain them all.
type localExchange struct {
	model  string
	cancel context.CancelFunc
	done   chan struct{}
}

type localExchanges struct {
	mu   sync.Mutex
	jobs map[*localExchange]struct{}
}

func (x *localExchanges) add(job *localExchange) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.jobs == nil {
		x.jobs = make(map[*localExchange]struct{})
	}
	x.jobs[job] = struct{}{}
}

func (x *localExchanges) finish(job *localExchange) {
	job.cancel()
	x.mu.Lock()
	defer x.mu.Unlock()
	delete(x.jobs, job)
	close(job.done)
}

func (x *localExchanges) uses(model string) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	for job := range x.jobs {
		if model == "" || job.model == model {
			return true
		}
	}
	return false
}

func (s *Service) stopLocalExchanges() {
	s.exchanges.mu.Lock()
	wait := make([]chan struct{}, 0, len(s.exchanges.jobs))
	for job := range s.exchanges.jobs {
		job.cancel()
		wait = append(wait, job.done)
	}
	s.exchanges.mu.Unlock()
	for _, done := range wait {
		<-done
	}
}
