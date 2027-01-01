package chat

import (
	"context"
	"errors"
	"strings"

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
