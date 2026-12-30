// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, expect, test, vi } from "vitest";
import type { GenerationBatch } from "@cove/api-contract";
import { createWorkspaceFixture } from "@/test/workspace-fixture";
import { setupControlTests } from "@/test/control-helpers";
import type { AppSuggestionInput } from "@/lib/chat/app-suggestions";
import { setAppSuggestionsPreference } from "@/hooks/chat/use-app-suggestions-preference";
import { ConversationPanel } from "./ConversationPanel";
import * as generationAPI from "@/api/generations";
import * as predictionTransport from "@/lib/inference/follow-up-prediction";
import { defaultChatAppearance, setChatAppearance } from "@/theme/chat-appearance";

setupControlTests();
afterEach(cleanup);
vi.mock("./SuggestedAppAction", () => ({
  SuggestedAppAction: ({ input }: { input: AppSuggestionInput }) => <button>{input.instruction}</button>,
}));

test("a suggestion uses the submitted batch prompt and the search policy for that turn", async () => {
  const { completedView, completedBatch } = createWorkspaceFixture();
  const cache = new QueryClient();
  const submitted = "Make a shopping list.";
  const batch = { ...completedBatch, submitted_prompt: submitted };
  const panel = (current: GenerationBatch) => (
    <QueryClientProvider client={cache}>
      <ConversationPanel
        view={completedView}
        generationBatches={[current]}
        webSearch={{ enabled: true, busy: false, toggle: vi.fn() }}
      />
    </QueryClientProvider>
  );
  const { rerender } = render(panel(batch));
  expect(await screen.findByRole("button", { name: submitted })).toBeTruthy();
  rerender(panel({ ...batch, submitted_prompt: undefined }));
  expect(screen.queryByRole("button", { name: submitted })).toBeNull();
  rerender(
    panel({
      ...batch,
      web_search: {
        provider: "tavily",
        max_searches: 3,
        max_pages: 5,
        max_rounds: 8,
        max_results: 5,
        timeout_seconds: 90,
        depth: "standard",
      },
    }),
  );
  expect(screen.queryByRole("button", { name: submitted })).toBeNull();
});

test("an interactive answer does not hide a standalone request", async () => {
  const { completedView, completedBatch } = createWorkspaceFixture();
  const submitted = "Plan 3 reading sessions.";
  const view = {
    ...completedView,
    messages: completedView.messages.map(message => message.role === "assistant"
      ? { ...message, body: 'Answer\n```cove-ui\n{"title":"Generated UI"}\n```' }
      : message),
  };
  render(
    <QueryClientProvider client={new QueryClient()}>
      <ConversationPanel
        view={view}
        generationBatches={[{ ...completedBatch, interactive: true, submitted_prompt: submitted }]}
      />
    </QueryClientProvider>,
  );
  expect(await screen.findByRole("button", { name: submitted })).toBeTruthy();
});

function renderFollowUp(
  prompt = "Compare trains and buses.",
  answer = "Trains are generally faster. Buses offer a wider choice of stops.",
) {
  const { completedView, completedBatch } = createWorkspaceFixture();
  const view = {
    ...completedView,
    messages: completedView.messages.map((message) =>
      message.role === "assistant"
        ? { ...message, body: answer }
        : message,
    ),
  };
  const batch = {
    ...completedBatch,
    selected_generation_id: completedBatch.targets[0].generation.id,
    submitted_prompt: prompt,
  };
  const change = vi.fn();
  const send = vi.fn();
  const cache = new QueryClient();
  const panel = (draft = "", sending = false) => (
    <QueryClientProvider client={cache}>
      <ConversationPanel
        view={view}
        generationBatches={[batch]}
        draft={draft}
        isSending={sending}
        onDraftChange={change}
        onSend={send}
      />
    </QueryClientProvider>
  );
  const { rerender } = render(panel());
  const input = document.querySelector<HTMLTextAreaElement>("#generation-input")!;
  return { change, send, input, update: (draft: string, sending = false) => rerender(panel(draft, sending)) };
}

test.each([
  '```cove-ui\n{"cove_ui":1,"title":"Story starter"}\n```',
  '```cove-card-v3\n{"title":"Story starter"}\n```',
  '```json\n{"cove_ui":2,"title":"Story starter"}\n```',
  '```cove-ui\n{"title":"unfinished',
  '{"cove_ui":1,"title":"Story starter"}',
])("a story card is not code or a local follow-up (%#)", (block) => {
  const { input } = renderFollowUp("Help me with a short story.", "Let's start with a character and a place.\n" + block);
  expect(input.placeholder).not.toBe("Add tests for the edge cases.");
  expect(screen.queryByLabelText("Insert suggested reply")).toBeNull();
  expect(screen.queryByLabelText("Suggested follow-ups")).toBeNull();
});

test("ordinary code can still suggest tests", () => {
  const { input } = renderFollowUp("Show me an example.", "Here is an example.\n```js\nfunction add(a,b){return a+b;}\n```");
  expect(input.placeholder).toBe("Add tests for the edge cases.");
});

test.each([
  "opted in", "old reply", "other model", "multi-model", "archived", "search", "skipped",
  "local only", "local Gemma", "verification pending", "quick panel", "focus", "draft", "interactive card",
  "card only", "unfinished card", "greeting",
])("prediction request eligibility for %s", async scenario => {
  vi.useFakeTimers();
  const { completedBatch: batch, completedView: view } = createWorkspaceFixture(scenario === "multi-model" ? 2 : 1);
  const target = batch.targets[0]!;
  batch.selected_generation_id = target.generation.id;
  batch.submitted_prompt = "Suggest a next step.";
  if (scenario === "skipped") batch.context_skipped = true;
  if (scenario === "archived") view.archived = true;
  if (scenario === "verification pending") target.generation.verification = { status: "pending" };
  if (scenario === "local Gemma") {
    target.provider_id = "cove-local";
    target.model_id = "gemma3-1b-chat";
    target.generation.snapshot = {
      ...target.generation.snapshot, provider_kind: "local",
      provider_id: target.provider_id, model_id: target.model_id,
    };
  }
  if (scenario === "greeting") {
    batch.submitted_prompt = "hello";
    view.messages.at(-1)!.body = "Hello! How can I help you today?";
  }
  if (scenario.includes("card")) {
    batch.interactive = true;
    const prose = scenario === "card only" ? "<think>Hidden</think>" : "Choose a direction.";
    const block = '\n```cove-ui\n{"cove_ui":1,"title":"Story"}';
    view.messages.at(-1)!.body = prose + block + (scenario === "unfinished card" ? "" : "\n```");
  }
  const request = vi.spyOn(generationAPI, "requestFollowUpPrediction").mockResolvedValue({ text: "Next step?" });
  try {
    setChatAppearance({ followUpSuggestions: true, modelPredictions: true });
    render(
      <QueryClientProvider client={new QueryClient()}>
        <ConversationPanel view={view} generationBatches={[batch]} onSend={vi.fn()} onDraftChange={vi.fn()}
          activeModelSet={batch.targets.map(t => ({
            providerId: t.provider_id, modelId: scenario === "other model" ? "another" : t.model_id,
          }))}
          predictionGenerationId={scenario === "old reply" ? undefined : target.generation.id}
          quickPanel={scenario === "quick panel"} focusMode={scenario === "focus"}
          draft={scenario === "draft" ? "Typing..." : ""}
          execution={{ localOnly: scenario === "local only" || scenario === "local Gemma", setLocalOnly: vi.fn(), openLocalModels: vi.fn() }}
          webSearch={{ enabled: scenario === "search", busy: false, toggle: vi.fn() }} />
      </QueryClientProvider>,
    );
    await act(() => vi.advanceTimersByTimeAsync(400));
    const eligible = ["opted in", "interactive card", "greeting", "local Gemma"].includes(scenario);
    expect(request).toHaveBeenCalledTimes(eligible ? 1 : 0);
    if (eligible) expect(screen.getByPlaceholderText("Next step?")).toBeTruthy();
    if (scenario === "local Gemma") {
      expect(request.mock.calls[0]![3]).toBe(true);
      expect(screen.getByPlaceholderText("Next step?").getAttribute("aria-description")).toContain("AI prediction · gemma3-1b-chat");
    }
  } finally {
    cleanup();
    request.mockRestore();
    setChatAppearance(defaultChatAppearance);
    vi.useRealTimers();
  }
});

test.each([
  ["local only", true],
  ["empty response", true],
  ["network error", true],
  ["invalid draft", true],
  ["timeout", true],
  ["model draft", false],
  ["explicit abstention", false],
] as const)("follow-up buttons after %s", async (scenario, expectButtons) => {
  vi.useFakeTimers();
  const { completedBatch: batch, completedView: view } = createWorkspaceFixture();
  const target = batch.targets[0]!;
  batch.selected_generation_id = target.generation.id;
  batch.submitted_prompt = "Tell me about black holes.";
  view.messages[0]!.body = batch.submitted_prompt;
  // A long, general answer offers buttons but has no local inline draft.
  view.messages.at(-1)!.body = "Light cannot escape from inside the event horizon of a black hole. ".repeat(9);
  const append = vi.fn();
  const predict = vi.spyOn(generationAPI, "requestFollowUpPrediction");
  if (scenario === "network error") predict.mockRejectedValue(new Error("Offline"));
  else if (scenario === "timeout") predict.mockImplementation(() => new Promise(() => {}));
  else if (scenario === "invalid draft") predict.mockResolvedValue({ text: "Two\nlines" });
  else if (scenario === "model draft") predict.mockResolvedValue({ text: "What is the event horizon?" });
  else if (scenario === "explicit abstention") predict.mockResolvedValue({ text: "NONE" });
  else predict.mockResolvedValue({});

  const enabled = scenario !== "local only";
  try {
    setChatAppearance({ followUpSuggestions: true, modelPredictions: enabled });
    render(
      <QueryClientProvider client={new QueryClient()}>
        <ConversationPanel view={view} generationBatches={[batch]} draft=""
          onAppendDraft={append} onSend={vi.fn()} onDraftChange={vi.fn()}
          activeModelSet={[{ providerId: target.provider_id, modelId: target.model_id }]}
          predictionGenerationId={enabled ? target.generation.id : undefined} />
      </QueryClientProvider>,
    );
    if (enabled) expect(screen.queryByLabelText("Suggested follow-ups")).toBeNull();
    await act(() => vi.advanceTimersByTimeAsync(12_500));
    expect(predict).toHaveBeenCalledTimes(enabled ? 1 : 0);
    expect(!!screen.queryByLabelText("Insert suggested reply")).toBe(scenario === "model draft");
    expect(!!screen.queryByLabelText("Suggested follow-ups")).toBe(expectButtons);
    if (expectButtons) {
      fireEvent.click(screen.getByRole("button", { name: "Key takeaways" }));
      expect(append).toHaveBeenCalledWith("Summarize the three things most worth remembering.");
    }
  } finally {
    cleanup();
    predict.mockRestore();
    setChatAppearance(defaultChatAppearance);
    vi.useRealTimers();
  }
});

test("a multiline upgrade question can use a local draft after a long answer", () => {
  const { input, change } = renderFollowUp(
    "M1 16GB\n\u503c\u5f97\u5347\u7ea7\u5230 M4 Pro \u5417\uff1f",
    "Memory pressure can slow down a busy development environment. ".repeat(10),
  );
  const suggestion = input.placeholder;
  expect(suggestion).toContain("\u6682\u65f6\u4e0d\u5347\u7ea7");
  expect(input.getAttribute("aria-description")).toContain("Local suggestion");
  fireEvent.keyDown(input, { key: "Tab" });
  expect(change).toHaveBeenCalledWith(suggestion);
});

test("Tab inserts only the visible local suggestion without submitting or overwriting a draft", () => {
  const { input, change, send, update } = renderFollowUp();
  const text = input.placeholder;
  expect(text).toBe("Which would you choose and why?");
  expect(input.value).toBe("");
  expect(fireEvent.keyDown(input, { key: "Tab", shiftKey: true })).toBe(true);
  expect(fireEvent.keyDown(input, { key: "Tab", ctrlKey: true })).toBe(true);
  expect(fireEvent.keyDown(input, { key: "Tab", keyCode: 229 })).toBe(true);
  expect(change).not.toHaveBeenCalled();
  expect(fireEvent.keyDown(input, { key: "Tab" })).toBe(false);
  expect(change).toHaveBeenCalledWith(text);
  update("My own question");
  expect(fireEvent.keyDown(input, { key: "Tab" })).toBe(true);
  expect(change).toHaveBeenCalledTimes(1);
  expect(send).not.toHaveBeenCalled();
});

test.each(["escape", "composition", "typing"])("hide a follow-up for the turn after %s", (method) => {
  const { input, change, send, update } = renderFollowUp(
    "\u5e2e\u6211\u6bd4\u8f83\u8fd9\u4e24\u4e2a\u65b9\u6848",
  );
  expect(input.placeholder).toBe("\u4f60\u66f4\u63a8\u8350\u54ea\u4e2a\uff1f\u4e3a\u4ec0\u4e48\uff1f");
  if (method === "escape") fireEvent.keyDown(input, { key: "Escape" });
  if (method === "composition") {
    fireEvent.compositionStart(input);
    expect(fireEvent.keyDown(input, { key: "Tab", isComposing: true })).toBe(true);
    fireEvent.compositionEnd(input);
  }
  if (method === "typing") fireEvent.change(input, { target: { value: "draft" } });
  update("");
  expect(screen.queryByLabelText("Insert suggested reply")).toBeNull();
  expect(fireEvent.keyDown(input, { key: "Tab" })).toBe(true);
  expect(change).not.toHaveBeenCalledWith(
    "\u4f60\u66f4\u63a8\u8350\u54ea\u4e2a\uff1f\u4e3a\u4ec0\u4e48\uff1f",
  );
  expect(send).not.toHaveBeenCalled();
});

test("no placeholder action in small talk, while writing or while a reply is pending", () => {
  const { input, update } = renderFollowUp("Hello");
  expect(fireEvent.keyDown(input, { key: "Tab" })).toBe(true);
  update("work in progress");
  expect(screen.queryByLabelText("Insert suggested reply")).toBeNull();
  update("", true);
  expect(screen.queryByLabelText("Insert suggested reply")).toBeNull();
});

test("local follow-ups do not depend on Mini App suggestions", () => {
  setAppSuggestionsPreference(false);
  try {
    const { input, change, send } = renderFollowUp();
    expect(input.placeholder).toBe("Which would you choose and why?");
    expect(input.getAttribute("aria-description")).toContain("Local suggestion");
    fireEvent.keyDown(input, { key: "Tab" });
    expect(change).toHaveBeenCalledWith("Which would you choose and why?");
    expect(send).not.toHaveBeenCalled();
  } finally {
    cleanup();
    setAppSuggestionsPreference(true);
  }
});

test.each(["incognito", "chutes"] as const)("a verified %s draft does not select the reply or enable Send", async (mode) => {
  const { completedBatch: batch, completedView } = createWorkspaceFixture();
  const target = batch.targets[0]!;
  const { generation } = target;
  generation.snapshot = { ...generation.snapshot, provider_kind: "nearai", privacy_mode: mode };
  generation.verification = { status: "verified_gateway", signature_kind: "gateway" };
  batch.submitted_prompt = "Compare two trains.";
  const change = vi.fn(), send = vi.fn(), skip = vi.fn(), select = vi.fn();
  const request = vi.spyOn(generationAPI, "requestFollowUpPrediction").mockResolvedValue({
    browser: { snapshot: generation.snapshot, messages: [], max_tokens: 128 },
  });
  const verify = vi.spyOn(predictionTransport, "verifiedPrediction").mockResolvedValue("How long does the train take?");
  const cache = new QueryClient();
  const panel = (draft: string) => (
    <QueryClientProvider client={cache}>
      <ConversationPanel view={completedView} generationBatches={[batch]}
        activeModelSet={[{ providerId: target.provider_id, modelId: target.model_id }]}
        draft={draft} onSend={send} onDraftChange={change} onSelectAnswer={select} onSkipContext={skip}
        predictionGenerationId={generation.id} />
    </QueryClientProvider>
  );
  try {
    setChatAppearance({ followUpSuggestions: true, modelPredictions: true });
    const { rerender } = render(panel(""));
    await screen.findByLabelText("Insert suggested reply");
    const input = document.querySelector<HTMLTextAreaElement>("#generation-input")!;
    expect(input.placeholder).toBe("How long does the train take?");
    expect(input.getAttribute("aria-description")).toContain("AI prediction · " + target.model_id);
    fireEvent.keyDown(input, { key: "Tab" });
    expect(change).toHaveBeenCalledWith("How long does the train take?");
    rerender(panel("How long does the train take?"));
    fireEvent.keyDown(input, { key: "Enter" });
    expect(send).not.toHaveBeenCalled();
    expect(skip).not.toHaveBeenCalled();
    expect(select).not.toHaveBeenCalled();
    expect(request).toHaveBeenCalledOnce();
    expect(verify).toHaveBeenCalledOnce();
  } finally {
    cleanup();
    request.mockRestore();
    verify.mockRestore();
    setChatAppearance(defaultChatAppearance);
  }
});
