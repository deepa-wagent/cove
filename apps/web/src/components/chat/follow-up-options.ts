import { cardBlock, type GenerationBatch } from "@cove/api-contract";
import { inferenceModeForSnapshot, type ActiveModelSet } from "@/components/providers/model-selection";
import { splitReasoning } from "@/lib/chat/reasoning";
import { richCandidate } from "@/lib/chat/rich-candidate";
import { isLetterRequest, nextDraft } from "./reply-suggestions";

type FollowUpContent = {
  hasCard: boolean;
  canComplete: boolean;
  completion?: string;
};

// The service prepares the prediction context. Only inspect cards here to
// require visible prose and keep their JSON out of local template matching.
export function followUpContent(prompt: string, body: string, visualReplies: boolean): FollowUpContent {
  const { answer } = splitReasoning(body);
  const card = cardBlock(answer);
  if (prompt.includes("cove://open/")) return { hasCard: !!card, canComplete: false };
  if (card) return { hasCard: true, canComplete: card.complete && !!card.prose.trim() };
  if (visualReplies && (richCandidate(body, prompt) || isLetterRequest(prompt))) {
    return { hasCard: false, canComplete: false };
  }

  const shortPrompt = prompt.length <= 640 && Array.from(prompt).length <= 320;
  return {
    hasCard: false,
    canComplete: true,
    completion: shortPrompt ? nextDraft(prompt, answer) : undefined,
  };
}

type PredictionOptions = {
  batch: GenerationBatch;
  pendingContext?: GenerationBatch;
  activeModelSet: ActiveModelSet;
  localOnly: boolean;
  generationId?: string;
  cached: boolean;
  unavailableId?: string;
};

export function predictionBatch({
  batch, pendingContext, activeModelSet, localOnly, generationId, cached, unavailableId,
}: PredictionOptions): GenerationBatch | undefined {
  const [target] = batch.targets;
  const [active] = activeModelSet;
  if (!target || batch.targets.length !== 1 || !active || activeModelSet.length !== 1) return;
  if (active.providerId !== target.provider_id || active.modelId !== target.model_id) return;

  const { id, snapshot, verification } = target.generation;
  if (id === unavailableId || (id !== generationId && !cached)) return;
  if (localOnly && snapshot.provider_kind !== "local") return;

  // A gateway receipt permits a draft for this turn only. Sending still
  // requires the user to resolve the pending context choice.
  if (pendingContext) {
    if (pendingContext.id !== batch.id || verification?.status !== "verified_gateway") return;
    const mode = inferenceModeForSnapshot(snapshot);
    if (mode !== "incognito" && mode !== "chutes") return;
  }
  return batch;
}
