// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import type { ComponentProps } from "react";
import type { ConversationView, LibraryItem } from "@cove/api-contract";
import * as client from "@/api/client";
import { ArenaContext, useArenaState } from "@/components/studio/ArenaState";
import * as clipboard from "@/lib/clipboard";
import { createWorkspaceFixture } from "@/test/workspace-fixture";
import { SearchPreview } from "./SearchPreview";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

type Item = ComponentProps<typeof SearchPreview>["item"];
const chat: Item = { kind: "chat", id: "chat", message_id: "answer", project_id: "other", title: "Thread" };
const body = "<a href='https://example.com'>C++</a>\n\u65e5\u672c\u8a9e c++";
const thread: ConversationView = {
  id: chat.id, title: chat.title, project_id: chat.project_id, created_at: "", updated_at: "",
  messages: [
    { id: "prompt", conversation_id: chat.id, role: "user", body: "Earlier C++", created_at: "" },
    { id: "answer", conversation_id: chat.id, role: "assistant", body, reasoning: "Hidden", created_at: "" },
    { id: "hidden", conversation_id: chat.id, role: "system", body: "Hidden", created_at: "" },
    { id: "foreign", conversation_id: "other", role: "user", body: "Hidden", created_at: "" },
  ],
};
const canvas: LibraryItem = {
  id: "page", title: "Notes", project_id: "garden", kind: "canvas", body: "", revision: 4, paused: false, updated_at: 8,
};
const memory: LibraryItem = { ...canvas, id: "rule", kind: "memory", project_id: "", body: "Keep this preference." };

function show(item: Item, query = "C++") {
  const cache = new QueryClient();
  const actions = { open: vi.fn(), back: vi.fn(), deleted: vi.fn() };
  const view = render(
    <QueryClientProvider client={cache}>
      <SearchPreview item={item} project="garden" archived={false} query={query} {...actions} />
    </QueryClientProvider>,
  );
  return { ...view, cache, ...actions };
}

test("shows a compact page around the matched message, scrolls to its literal text and copies only that answer", async () => {
  const request = vi.spyOn(client, "request").mockResolvedValue(thread);
  const copy = vi.spyOn(clipboard, "copyText").mockResolvedValue(true);
  const scroll = vi.fn();
  Object.defineProperty(HTMLElement.prototype, "scrollIntoView", { configurable: true, value: scroll });
  try {
    const p = show(chat);
    const open = await screen.findByRole("button", { name: "Open chat" });
    expect(request).toHaveBeenCalledWith("/api/conversations/chat?turns=3&compact=1&around=answer", { signal: expect.any(AbortSignal) });
    expect(p.container.querySelector("a")).toBeNull();
    const marks = p.container.querySelectorAll("mark");
    expect([...marks].map(m => m.textContent)).toEqual(["C++", "C++", "c++"]);
    expect(scroll.mock.contexts[0]).toBe(marks[1]);
    expect(JSON.stringify(p.cache.getQueriesData({ queryKey: ["search-preview"] }))).not.toContain("Hidden");
    fireEvent.click(screen.getByRole("button", { name: "Copy matched message" }));
    await screen.findByRole("status");
    expect(copy).toHaveBeenCalledWith(body);
    fireEvent.click(open);
    fireEvent.click(screen.getByRole("button", { name: "Back to results" }));
    expect(p.open).toHaveBeenCalledOnce();
    expect(p.back).toHaveBeenCalledOnce();
    p.unmount();
    await waitFor(() => expect(p.cache.getQueriesData({ queryKey: ["search-preview"] })).toEqual([]));
  } finally {
    Reflect.deleteProperty(HTMLElement.prototype, "scrollIntoView");
  }
});

test("keeps leading reasoning out of assistant previews and copies, preserving literal tags in prompts", async () => {
  const prompt = "<think>Example</think>";
  vi.spyOn(client, "request").mockResolvedValue({ ...thread, messages: [
    { ...thread.messages[0], body: prompt },
    { ...thread.messages[1], body: "<think>Hidden</think><analysis>Hidden</analysis>" + body },
  ] });
  const copy = vi.spyOn(clipboard, "copyText").mockResolvedValue(true);
  const p = show(chat);
  await screen.findByText(prompt);
  expect(JSON.stringify(p.cache.getQueriesData({}))).not.toContain("Hidden");
  fireEvent.click(screen.getByRole("button", { name: "Copy matched message" }));
  await screen.findByRole("status");
  expect(copy).toHaveBeenCalledWith(body);
});

test("a blind comparison hit does not expose the original order of its peers", async () => {
  const { completedView } = createWorkspaceFixture(2);
  vi.spyOn(client, "request").mockResolvedValue(completedView);
  const item = { ...chat, id: completedView.id, message_id: "answer-1", project_id: undefined };
  const cache = new QueryClient();
  function Fixture() {
    const arena = useArenaState();
    return <ArenaContext.Provider value={{ ...arena, blind: true, hidden: () => true }}>
      <SearchPreview item={item} project="" archived={false} query="" open={vi.fn()} back={vi.fn()} deleted={vi.fn()} />
    </ArenaContext.Provider>;
  }
  render(<QueryClientProvider client={cache}><Fixture /></QueryClientProvider>);
  await screen.findByText("Answer from model-two");
  expect(screen.getByText("A test prompt")).toBeTruthy();
  expect(JSON.stringify(cache.getQueriesData({}))).not.toContain("Answer from model-one");
});

test("requests recent turns for a chat title and cancels on unmount", () => {
  const request = vi.spyOn(client, "request").mockImplementation(() => new Promise(() => {}));
  const p = show({ ...chat, message_id: undefined });
  expect(request.mock.calls[0][0]).toBe("/api/conversations/chat?turns=3&compact=1");
  p.unmount();
  expect(request.mock.calls[0][1]?.signal?.aborted).toBe(true);
});

test.each([{ archived: true }, { id: "another" }, { project_id: "moved" }, { messages: thread.messages.slice(0, 1) }])(
  "rejects stale chat targets %#", async changed => {
    vi.spyOn(client, "request").mockResolvedValue({ ...thread, ...changed });
    const p = show(chat);
    await screen.findByRole("alert");
    expect(p.container.textContent).not.toContain("Earlier");
    expect(screen.queryByRole("button", { name: "Open chat" })).toBeNull();
  },
);

test("loads the current canvas version after checking the project listing and ignores previous draft text", async () => {
  const request = vi.spyOn(client, "request").mockResolvedValueOnce([canvas]).mockResolvedValueOnce([
    { revision: 4, body: "Current draft" }, { revision: 3, body: "Superseded" },
  ]);
  const p = show(canvas);
  await screen.findByText("Current draft");
  expect(request.mock.calls.map(call => call[0])).toEqual([
    "/api/chat-library?project_id=garden&kind=canvas", "/api/chat-library/page/versions",
  ]);
  const signal = request.mock.calls[0][1]?.signal;
  expect(signal).toBeInstanceOf(AbortSignal);
  expect(request.mock.calls[1][1]?.signal).toBe(signal);
  expect(JSON.stringify(p.cache.getQueriesData({ queryKey: ["search-preview"] }))).not.toContain("Superseded");
  fireEvent.click(screen.getByRole("button", { name: "Open canvas" }));
  expect(p.open).toHaveBeenCalledOnce();
});

test("refuses a canvas edited between listing and version retrieval", async () => {
  vi.spyOn(client, "request").mockResolvedValueOnce([canvas]).mockResolvedValueOnce([
    { revision: 5, body: "Edited" }, { revision: 4, body: "Old" },
  ]);
  show(canvas);
  await screen.findByRole("alert");
  expect(screen.queryByText(/^(Edited|Old)$/)).toBeNull();
});

test.each([{ paused: true }, { revision: 5 }, { project_id: "other" }, { kind: "canvas" }])(
  "hides paused, stale or out-of-scope memories %#", async changed => {
    vi.spyOn(client, "request").mockResolvedValue([{ ...memory, ...changed }]);
    show(memory);
    await screen.findByRole("alert");
    expect(screen.queryByText(memory.body)).toBeNull();
  },
);

test("personal memory text is available within a project", async () => {
  vi.spyOn(client, "request").mockResolvedValue([memory]);
  const copy = vi.spyOn(clipboard, "copyText").mockResolvedValue(false);
  const p = show(memory);
  await screen.findByText(memory.body);
  fireEvent.click(screen.getByRole("button", { name: "Copy text" }));
  await screen.findByRole("alert");
  expect(copy).toHaveBeenCalledWith(memory.body);
  fireEvent.click(screen.getByRole("button", { name: "Open memory" }));
  expect(p.open).toHaveBeenCalledOnce();
});

test("audio results delegate navigation and removal to the recording timeline", async () => {
  const request = vi.spyOn(client, "request").mockRejectedValueOnce(new Error("Unavailable")).mockResolvedValueOnce(undefined);
  const p = show({ kind: "audio", id: "recording", title: "Recording", segment_index: 3 });
  await screen.findByRole("alert");
  fireEvent.click(screen.getByRole("button", { name: "Back to results" }));
  expect(p.back).toHaveBeenCalledOnce();
  fireEvent.click(screen.getByRole("button", { name: "Delete recording" }));
  fireEvent.click(screen.getByRole("button", { name: "Delete" }));
  await waitFor(() => expect(p.deleted).toHaveBeenCalledOnce());
  expect(request.mock.calls[1][0]).toBe("/api/studio/audio/recording");
  expect(p.open).not.toHaveBeenCalled();
});
