import { expect, test, vi } from "vitest";
import { predictionText, verifiedPrediction } from "./follow-up-prediction";
import { createSecureInferenceTransport, type SecureInferenceTransport } from "./secure-inference";

vi.mock("./secure-inference", () => ({ createSecureInferenceTransport: vi.fn() }));

test("rejects commands, hidden lines, markup and oversized model output", () => {
  for (const text of ["  ", "x".repeat(121), "draft\nsecond", "a\u202eb", "<think>notes", "/send", "cove://open/tool", "@App"]) {
    expect(predictionText(text)).toBeUndefined();
  }
  expect(predictionText("  \u7ee7\u7eed\u3002 ")).toBe("\u7ee7\u7eed\u3002");
});

test("only the final draft can follow a complete reasoning block", () => {
  expect(predictionText("<think>internal</think>\nCompare the prices.")).toBe("Compare the prices.");
  expect(predictionText("<think>internal</think>")).toBeUndefined();
  expect(predictionText("<think>internal</think>\nNONE")).toBe("");
  expect(predictionText("<think>internal</think>\n@App")).toBeUndefined();
});

test("NearAI predictions require verification at the original privacy level", async () => {
  const generate = vi.fn<SecureInferenceTransport["generate"]>(async function* () {
    yield { type: "delta", delta: "Compare the timelines." };
    yield { type: "completed", verification: { status: "verified_gateway", signingKind: "gateway" } };
  });
  vi.mocked(createSecureInferenceTransport).mockReturnValue({ generate });
  const snapshot = {
    provider_id: "nearai", provider_kind: "nearai", provider_name: "NearAI",
    model_id: "fixture", runtime_location: "provider", destination: "example",
    transport_security: "tls", privacy_notice: "Fixture",
  } as const;
  for (const privacy_mode of ["private_tee", "incognito", "chutes"] as const) {
    const result = await verifiedPrediction({
      snapshot: { ...snapshot, privacy_mode }, max_tokens: 128,
      messages: [
        { role: "system", content: "Draft" }, { role: "user", content: "My question" },
        { role: "assistant", content: "Answer" }, { role: "user", content: "Predict" },
      ],
    }, new AbortController().signal);
    expect(result).toBe(privacy_mode === "private_tee" ? undefined : "Compare the timelines.");
    expect(generate.mock.calls.at(-1)?.[0]).toMatchObject({
      mode: privacy_mode, configuration: { systemPrompt: "Draft", maxTokens: 128 },
      context: [{ role: "user", content: "My question" }, { role: "assistant", content: "Answer" }],
      message: "Predict",
    });
  }
});
