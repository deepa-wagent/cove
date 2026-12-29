package chat

import (
	"context"
	"errors"

	"github.com/tokenfunplus/cove/services/local-service/internal/persistence"
	"github.com/tokenfunplus/cove/services/local-service/internal/speech"
)

var errAutomaticSource = errors.New("This answer is unavailable for automatic reading.")

// readAutomatic accepts a generation and optional Unicode boundaries, never
// browser-supplied text. The caller holds startMu across resolution and admission.
func (s *Service) readAutomatic(ctx context.Context, owner string, in SpeechInput) (speech.JobStatus, error) {
	if in.ReadStart < 0 || in.ReadEnd < 0 || in.GenerationID == "" || in.Selection != "" || in.RememberProvider || in.StartSentence != 0 ||
		!in.Streaming && (in.ReadStart != 0 || in.ReadEnd != 0) {
		return speech.JobStatus{}, errAutomaticSource
	}
	gen, err := s.store.GetGeneration(ctx, in.GenerationID)
	if err != nil || gen.ConversationID != in.ConversationID || gen.GenerationBatchID == "" || gen.ConfigurationSnapshot.MiniApp != nil {
		return speech.JobStatus{}, errAutomaticSource
	}
	batch, err := s.store.GetGenerationBatch(ctx, gen.GenerationBatchID)
	if err != nil || batch.ConversationID != gen.ConversationID || len(batch.Targets) != 1 || batch.Targets[0].Generation.ID != gen.ID {
		return speech.JobStatus{}, errAutomaticSource
	}
	if in.Streaming && (gen.Snapshot.IsNearAI() || batch.WebSearch != nil || gen.ConfigurationSnapshot.WebSearch != nil) {
		return speech.JobStatus{}, errAutomaticSource
	}
	local, err := s.projectRequiresLocal(ctx, gen.ConversationID, batch.ProjectContext)
	if err != nil {
		return speech.JobStatus{}, err
	}
	local = local || batch.LocalOnly
	if local && in.Provider != "" {
		in.Provider, in.PresetID = "", ""
	}
	body := ""
	if gen.State == persistence.GenerationStreaming && in.Streaming && in.ReadEnd > 0 {
		s.activeMu.Lock()
		if active := s.active[gen.ID]; active != nil && active.conversationID == gen.ConversationID {
			body = active.speechBody
		}
		s.activeMu.Unlock()
	}
	if body == "" {
		// A generation can finish while its last spoken passage waits in the queue.
		if gen.State == persistence.GenerationStreaming {
			gen, err = s.store.GetGeneration(ctx, gen.ID)
		}
		if err != nil || gen.State != persistence.GenerationCompleted || gen.AssistantMessageID == "" {
			return speech.JobStatus{}, errAutomaticSource
		}
		view, err := s.store.LoadConversation(ctx, gen.ConversationID)
		if err != nil {
			return speech.JobStatus{}, err
		}
		for _, m := range view.Messages {
			if m.ID == gen.AssistantMessageID && m.Role == "assistant" {
				body = m.Body
				break
			}
		}
	}
	if body == "" {
		return speech.JobStatus{}, errAutomaticSource
	}
	return s.speech.Start(ctx, owner, speech.Request{
		Auto: true, Streaming: in.Streaming, Answer: true, UseDefault: !local, Provider: in.Provider,
		ApprovalRevision: in.ApprovalRevision,
		ConversationID:   gen.ConversationID, Text: body, ReadStart: in.ReadStart, ReadEnd: in.ReadEnd, PresetID: in.PresetID,
	})
}
