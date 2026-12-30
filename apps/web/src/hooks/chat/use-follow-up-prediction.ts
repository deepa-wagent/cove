import { useEffect, useMemo, useRef, useState } from "react";
import type { GenerationBatch } from "@cove/api-contract";
import { requestFollowUpPrediction } from "@/api/generations";
import { predictionText, verifiedPrediction } from "@/lib/inference/follow-up-prediction";
import { useWorkspaceActive } from "@/lib/workspace-active";

type FollowUpSuggestion =
  | { source: "local"; text: string }
  | { source: "model"; text: string; providerId: string; modelId: string };

type FollowUpEntry = { generationId: string; text: string } | { dismissedReplyId: string };

// Keep only the latest result or dismissal per conversation in this workspace.
// Nothing here authorizes a new request or survives a page reload.
export class FollowUpMemory {
  private entries = new Map<string, FollowUpEntry>();

  save(conversationId: string, entry: FollowUpEntry) {
    this.entries.delete(conversationId);
    this.entries.set(conversationId, entry);
    if (this.entries.size > 100) this.entries.delete(this.entries.keys().next().value!);
  }

  prediction(batch?: GenerationBatch) {
    if (!batch) return;
    const entry = this.entries.get(batch.conversation_id);
    if (entry && "generationId" in entry && entry.generationId === batch.targets[0]?.generation.id)
      return entry.text;
  }

  dismissed(conversationId: string, replyId: string) {
    const entry = this.entries.get(conversationId);
    return entry && "dismissedReplyId" in entry && entry.dismissedReplyId === replyId;
  }

  forget(conversationId: string) { this.entries.delete(conversationId); }
  clear() { this.entries.clear(); }
}

export function useFollowUpPrediction(
  batch: GenerationBatch | undefined,
  localOnly: boolean,
  fallback?: string,
  memory?: FollowUpMemory,
  onUnavailable?: (generationId: string) => void,
): FollowUpSuggestion | undefined {
  const active = useWorkspaceActive();
  const batchId = batch?.id;
  const conversationId = batch?.conversation_id;
  const target = batch?.targets[0];
  const generationId = target?.generation.id;
  const saved = memory?.prediction(batch);
  const request = useMemo(() => active && saved === undefined && batchId && conversationId && generationId
    ? { batchId, conversationId, generationId, localOnly } : undefined,
    [active, saved, batchId, conversationId, generationId, localOnly]);
  const attempted = useRef<string | undefined>(undefined);
  const [result, setResult] = useState<{ request: typeof request; text?: string }>();

  useEffect(() => {
    if (!request) return;
    // Only a failed prediction releases the panel's local buttons. An
    // explicit NONE is a successful result and keeps both surfaces quiet.
    const settle = (text?: string) => {
      if (text === undefined) onUnavailable?.(request.generationId);
      else memory?.save(request.conversationId, { generationId: request.generationId, text });
      setResult({ request, text });
    };
    if (document.hidden || attempted.current === request.generationId) {
      settle();
      return;
    }
    const controller = new AbortController();
    const { signal } = controller;
    const stop = () => {
      if (signal.aborted) return;
      controller.abort();
      settle();
    };
    const hide = () => { if (document.hidden) stop(); };
    document.addEventListener("visibilitychange", hide);
    const timeout = window.setTimeout(stop, 12_000);
    // Coalesce the terminal event and history reconciliation. A keyboard edit
    // or unmount during this interval costs nothing, including in Strict Mode.
    const start = window.setTimeout(async () => {
      if (signal.aborted) return;
      attempted.current = request.generationId;
      let text: string | undefined;
      try {
        const reply = await requestFollowUpPrediction(
          request.batchId, request.conversationId, request.generationId, request.localOnly, signal,
        );
        if (signal.aborted) return;
        text = reply.browser ? await verifiedPrediction(reply.browser, signal) : predictionText(reply.text);
      } catch {
        // Predictions must never interrupt sending, trigger retries or show errors.
      } finally {
        window.clearTimeout(timeout);
        document.removeEventListener("visibilitychange", hide);
        if (!signal.aborted) settle(text);
      }
    }, 180);
    return () => {
      window.clearTimeout(start);
      window.clearTimeout(timeout);
      document.removeEventListener("visibilitychange", hide);
      controller.abort();
    };
  }, [request, memory, onUnavailable]);

  // Do not replace a visible template while the user is about to press Tab.
  if (request && result?.request !== request) return;
  const text = saved ?? (request ? result?.text : undefined);
  if (text === "") return; // The model explicitly declined to suggest a reply.
  if (text && target) {
    return { source: "model", text, providerId: target.provider_id, modelId: target.model_id };
  }
  return fallback ? { source: "local", text: fallback } : undefined;
}
