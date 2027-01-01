package chat

import (
	"context"
	"errors"
	"strings"

	"github.com/tokenfunplus/cove/services/local-service/internal/provider"
)

// ShutdownTransient closes admission before draining work. Signal app workers
// and local exchanges before waiting, since they can share a model scheduler.
func (s *Service) ShutdownTransient() {
	s.startMu.Lock()
	s.transientAdmissionClosed = true
	wait := s.cancelAppTasksLocked("", "")
	s.startMu.Unlock()
	s.stopLocalExchanges()
	wait()
}

// The caller owns admission, cancellation and any persistence. Only callers
// that explicitly supply both tools and a handler can receive tool calls.
type transientOutput struct {
	emit  func(delta string, reset bool) error
	tools func([]provider.ToolCall) (string, error)
}

func (s *Service) transientCompletion(ctx context.Context, input provider.CompletionInput, output transientOutput) (string, error) {
	stream, err := s.provider.Stream(ctx, input)
	if err != nil {
		return "", err
	}
	defer stream.Close()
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
				if output.tools == nil || len(input.Tools) == 0 {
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
				return "", errors.New("model output exceeds limit")
			}
			out.WriteString(e.Delta)
			if output.emit != nil && (e.Reset || e.Delta != "") {
				if err := output.emit(e.Delta, e.Reset); err != nil {
					return "", err
				}
			}
		case provider.EventCompleted:
			pending, err := calls.Calls()
			if err != nil {
				return "", err
			}
			if len(pending) > 0 {
				return output.tools(pending)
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
