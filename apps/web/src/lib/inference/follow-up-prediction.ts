import type { FollowUpPrediction } from "@cove/api-contract";
import { splitReasoning } from "@/lib/chat/reasoning";

// The suggestion must be a single editable message, never an App invocation,
// markup, a control character or an invisible second line.
export function predictionText(raw: string | undefined): string | undefined {
  const text = raw && splitReasoning(raw).answer.trim();
  if (!text || Array.from(text).length > 120 ||
      /[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]|cove:\/\/|https?:\/\/|[<>`]|^(?:[@/#\[{]|assistant:|user:|suggestion:)/iu.test(text))
    return undefined;
  return text === "NONE" ? "" : text;
}

export async function verifiedPrediction(
  { snapshot, messages, max_tokens }: NonNullable<FollowUpPrediction["browser"]>,
  signal: AbortSignal,
) {
  const { runVerifiedBrowserTurn } = await import("./debate-browser-turn");
  if (signal.aborted) return;
  let result: string | undefined;
  await runVerifiedBrowserTurn({
    claim: async () => ({
      turn: {
        snapshot,
        configuration: {
          system_prompt: messages[0]!.content, temperature: null, top_p: null, max_tokens,
        },
      },
      messages,
    }),
    progress: async () => {},
    settle: async ({ body, verification }) => {
      const expected = snapshot.privacy_mode === "private_tee" ? "verified_model" : "verified_gateway";
      if (verification.status === expected) result = predictionText(body);
    },
  }, signal);
  return result;
}
