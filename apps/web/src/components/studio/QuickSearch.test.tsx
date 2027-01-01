// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import type { StudioSearchHit, StudioSearchResults } from "@cove/api-contract";
import * as library from "@/api/chat-library";
import * as client from "@/api/client";
import * as projects from "@/api/projects";
import type { ChatWorkspace } from "@/hooks/workspace/use-chat-workspace";
import { highlightPrefix, writeHighlights } from "@/lib/chat/answer-highlights";
import { setupControlTests } from "@/test/control-helpers";
import { StudioContext } from "./StudioContext";
import QuickSearch from "./QuickSearch";

setupControlTests();

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  localStorage.clear();
});

const chat: StudioSearchHit = {
  kind: "chat", id: "thread", title: "A conversation", excerpt: "Discuss COVE-128",
  project_id: "other", message_id: "message", matched_by: "exact",
};
const canvas: StudioSearchHit = {
  kind: "canvas", id: "page", title: "Task summary", revision: 3,
  project_id: "garden", excerpt: "Issue COVE-128", matched_by: "keyword",
};
const memory: StudioSearchHit = {
  kind: "memory", id: "preference", title: "Formatting preference",
  excerpt: "Prefix with COVE-128", matched_by: "literal",
};

function renderSearch() {
  vi.spyOn(projects, "getProjects").mockResolvedValue(["garden", "other"].map(id => ({
    id, name: id === "garden" ? "Garden" : "Other project", description: "", instructions: "",
    revision: 1, sources: [], background: "", historical_copies: 0, conversation_count: 0,
    membership_token: "", created_at: "", updated_at: "",
  })));
  const cache = new QueryClient();
  const close = vi.fn();
  const open = vi.fn();
  const appendDraft = vi.fn();
  const select = vi.fn();
  const openProject = vi.fn();
  const user = userEvent.setup();
  function view(project: string, archived: boolean) {
    const workspace = {
      showingArchived: archived, connection: "ready",
      conversations: [{ id: chat.id, title: "Recent chat" }],
      handleSelectConversation: select, handleOpenProject: openProject,
    };
    return (
      <QueryClientProvider client={cache}>
        <StudioContext.Provider value={{ project, open, appendDraft }}>
          <QuickSearch w={workspace as unknown as ChatWorkspace} close={close} inputRef={null} />
        </StudioContext.Provider>
      </QueryClientProvider>
    );
  }
  const { rerender, unmount } = render(view("garden", false));
  const input = screen.getByRole("textbox", { name: "Search Cove" });
  return {
    user, select, close, open, openProject, appendDraft, input, unmount, cache,
    scope: (project: string, archived = false) => rerender(view(project, archived)),
    filter: (name: string) => user.click(within(screen.getByRole("group", { name: "Search sources" }))
      .getByRole("button", { name })),
  };
}

test("Studio searches on the local service, keeps rank order and opens original items by ID", async () => {
  const request = vi.spyOn(client, "request").mockResolvedValue({ hits: [canvas, memory, chat] });
  const p = renderSearch();
  expect(screen.getByText("Recent chat")).toBeTruthy();
  expect(request).not.toHaveBeenCalled();
  await p.user.type(p.input, " cove-128 ");
  const first = await screen.findByRole("button", { name: /Task summary/ });
  expect(request).toHaveBeenCalledTimes(1);
  const [url, options] = request.mock.calls[0];
  expect(url).toBe("/api/studio/search");
  expect(options).toMatchObject({ method: "POST", signal: expect.any(AbortSignal) });
  expect(JSON.parse(String(options?.body))).toEqual({
    query: "cove-128", archived: false, project_id: "garden", source: "all",
  });
  expect(first.querySelector("mark")?.textContent).toBe("COVE-128");
  expect(first.textContent).toContain("Canvas v3 · Garden");
  expect(screen.getByText(/Memory · Personal/)).toBeTruthy();
  expect(screen.getByText(/Chat · Other project/)).toBeTruthy();
  await p.user.keyboard("{ArrowDown}");
  expect(document.activeElement).toBe(first);
  await p.user.keyboard("{ArrowUp}");
  expect(document.activeElement).toBe(p.input);
  fireEvent.keyDown(p.input, { key: "Enter", isComposing: true });
  expect(p.open).not.toHaveBeenCalled();
  await p.user.keyboard("{Enter}");
  await p.user.click(screen.getByRole("button", { name: /Formatting preference/ }));
  expect(p.open.mock.calls).toEqual([
    ["canvas", { itemId: canvas.id }], ["memory", { itemId: memory.id }],
  ]);
  expect(p.appendDraft).not.toHaveBeenCalled();
  expect(p.close).not.toHaveBeenCalled();
  await p.user.click(screen.getByRole("button", { name: /A conversation/ }));
  expect(p.close).toHaveBeenCalledTimes(1);
  expect(p.select).toHaveBeenCalledWith(chat.id, chat.message_id);
  p.unmount();
  await waitFor(() => expect(p.cache.getQueriesData({ queryKey: ["studio-search"] })).toEqual([]));
});

test("source and project changes cancel older results and keep archived chat scope explicit", async () => {
  let late!: (value: StudioSearchResults) => void;
  const search = vi.spyOn(library, "searchStudio")
    .mockImplementationOnce(() => new Promise(resolve => { late = resolve; }))
    .mockResolvedValueOnce({ hits: [canvas] })
    .mockResolvedValueOnce({ hits: [] })
    .mockResolvedValueOnce({ hits: [memory] })
    .mockResolvedValueOnce({ hits: [chat] });
  const p = renderSearch();
  const query = "\u5e74\u5ea6\u4e88\u7b97";
  await p.user.type(p.input, query);
  await waitFor(() => expect(search).toHaveBeenCalledTimes(1));
  await p.filter("Canvas");
  expect(search.mock.calls[0][1].aborted).toBe(true);
  expect(search.mock.calls[1][0].source).toBe("canvas");
  await screen.findByText(canvas.title);
  p.scope("", true);
  expect(screen.queryByText(canvas.title)).toBeNull();
  await screen.findByText("No matching items.");
  expect(search.mock.calls[2][0]).toEqual({ query, archived: true, project_id: "", source: "canvas" });
  await p.filter("Memory");
  await screen.findByText(memory.title);
  expect(search.mock.calls[3][0].source).toBe("memory");
  await p.filter("Chats");
  await screen.findByText(chat.title);
  expect(search.mock.calls[4][0]).toEqual({ query, archived: true, project_id: "", source: "chat" });
  await act(async () => late({ hits: [canvas] }));
  expect(screen.queryByText(canvas.title)).toBeNull();
});

test("Saved stays chat-only and uses a local highlight for a title-only hit", async () => {
  writeHighlights(highlightPrefix + chat.id, [
    { id: "answer-7", kind: "answer", from: 0, to: 50, length: 50 },
  ]);
  const search = vi.spyOn(library, "searchStudio").mockResolvedValue({
    hits: [{ ...chat, message_id: undefined }, { ...chat, title: "Another chat", id: "other" }],
  });
  const p = renderSearch();
  await p.user.click(screen.getByRole("button", { name: "Saved" }));
  await p.user.type(p.input, "Garden");
  await screen.findByText(chat.title);
  expect(search.mock.calls[0][0].source).toBe("chat");
  expect(screen.queryByText("Another chat")).toBeNull();
  expect(screen.queryByText("Projects")).toBeNull();
  await p.user.keyboard("{Enter}");
  expect(p.select).toHaveBeenCalledWith(chat.id, "answer-7");
});

test("typing cancels immediately, shows fallback safely and clears errors for empty input", async () => {
  const search = vi.spyOn(library, "searchStudio")
    .mockImplementationOnce(() => new Promise(() => {}))
    .mockResolvedValueOnce({ ranking_unavailable: true, hits: [{ ...memory, excerpt: "<b>[.*</b>" }] })
    .mockRejectedValueOnce(new Error("unavailable"));
  const p = renderSearch();
  await p.user.type(p.input, "a");
  await waitFor(() => expect(search).toHaveBeenCalledTimes(1));
  fireEvent.change(p.input, { target: { value: "[.*" } });
  expect(search.mock.calls[0][1].aborted).toBe(true);
  expect(search).toHaveBeenCalledTimes(1);
  const row = await screen.findByRole("button", { name: /Formatting preference/ });
  expect(row.textContent).toContain("<b>[.*</b>");
  expect(row.querySelector("b")).toBeNull();
  expect(row.querySelector("mark")?.textContent).toBe("[.*");
  expect(screen.getByRole("status").textContent).toMatch(/literal matches/);
  fireEvent.change(p.input, { target: { value: "next" } });
  expect(screen.queryByText(memory.title)).toBeNull();
  await screen.findByRole("alert");
  await p.user.clear(p.input);
  expect(screen.queryByRole("alert")).toBeNull();
  expect(screen.getByText("Recent chat")).toBeTruthy();
});

test("matching Studio actions and projects retain Enter priority in All", async () => {
  vi.spyOn(library, "searchStudio").mockResolvedValue({ hits: [chat] });
  const p = renderSearch();
  await p.user.type(p.input, "insights");
  await screen.findByText(chat.title);
  await p.user.keyboard("{Enter}");
  expect(p.open).toHaveBeenCalledWith("insights");
  await p.user.clear(p.input);
  await p.user.type(p.input, "Garden");
  await screen.findByText(chat.title);
  await p.user.keyboard("{Enter}");
  expect(p.openProject).toHaveBeenCalledWith("garden");
  expect(p.select).not.toHaveBeenCalled();
});

const summary = { id: "meeting", title: "Planning.wav", segment_count: 2 };
const recording = {
  ...summary,
  file: { name: summary.title, data: btoa("RIFF....WAVEfmt ") },
  segments: [
    { start: 1.25, end: 4, text: "Last month" },
    { start: 64.5, end: 68, text: "Next month" },
  ],
};

function mockAudio() {
  vi.stubGlobal("URL", class extends URL {
    static createObjectURL = vi.fn(() => "blob:recording");
    static revokeObjectURL = vi.fn();
  });
  return {
    play: vi.spyOn(HTMLMediaElement.prototype, "play").mockResolvedValue(),
    pause: vi.spyOn(HTMLMediaElement.prototype, "pause").mockImplementation(() => {}),
  };
}

test("audio results open the selected passage, follow playback and release media on a new query", async () => {
  const { play, pause } = mockAudio();
  const hits: StudioSearchHit[] = recording.segments.map(({ start, end, text }, segment_index) => ({
    kind: "audio", id: summary.id, title: summary.title, start, end, segment_index, excerpt: text, matched_by: "keyword",
  }));
  const request = vi.spyOn(client, "request").mockResolvedValueOnce({ hits }).mockResolvedValueOnce(recording);
  const p = renderSearch();
  await p.user.type(p.input, "month");
  await p.filter("Audio");
  const selected = await screen.findByRole("button", { name: /Next month/ });
  expect(selected.textContent).toContain("1:04");
  expect(screen.getByRole("button", { name: /Last month/ }).textContent).toContain("0:01");
  expect(JSON.parse(String(request.mock.calls[0][1]?.body))).toMatchObject({ source: "audio", query: "month" });
  await p.user.click(selected);
  const group = await screen.findByRole("group", { name: "Saved recording" });
  expect(request.mock.calls[1]).toMatchObject(["/api/studio/audio/meeting", { cache: "no-store", signal: expect.any(AbortSignal) }]);
  const audio = group.querySelector("audio")!;
  expect(audio.src).toBe("blob:recording");
  expect(JSON.stringify(p.cache.getQueriesData({}))).not.toContain(recording.file.data);
  Object.defineProperties(audio, { readyState: { value: 1 }, duration: { value: 70 } });
  fireEvent.loadedMetadata(audio);
  expect(audio.currentTime).toBe(64.5);
  const match = screen.getByRole("button", { name: /Next month Match/ });
  expect(match.getAttribute("aria-current")).toBe("time");
  const first = screen.getByRole("button", { name: /Last month/ });
  await p.user.click(first);
  expect(audio.currentTime).toBe(1.25);
  expect(first.getAttribute("aria-current")).toBe("time");
  expect(play).not.toHaveBeenCalled();
  await p.user.click(screen.getByRole("button", { name: "Play audio" }));
  expect(play).toHaveBeenCalledTimes(1);
  Object.defineProperty(audio, "paused", { value: false });
  fireEvent.timeUpdate(audio, { target: { currentTime: 7 } });
  expect(first.hasAttribute("aria-current")).toBe(false);
  fireEvent.timeUpdate(audio, { target: { currentTime: 65 } });
  expect(match.getAttribute("aria-current")).toBe("time");
  await p.user.type(p.input, "s");
  expect(pause).toHaveBeenCalled();
  expect(URL.revokeObjectURL).toHaveBeenCalledWith("blob:recording");
  expect(screen.queryByRole("group", { name: "Saved recording" })).toBeNull();
});

test("Audio lists personal recordings without a query and confirms deletion before refreshing the list", async () => {
  mockAudio();
  const request = vi.spyOn(client, "request")
    .mockResolvedValueOnce([summary])
    .mockResolvedValueOnce(recording)
    .mockResolvedValueOnce(undefined)
    .mockResolvedValueOnce([]);
  const p = renderSearch();
  await p.filter("Audio");
  const entry = await screen.findByRole("button", { name: /Planning.wav/ });
  expect(entry.textContent).toContain("2 passages");
  expect(request.mock.calls[0][0]).toBe("/api/studio/audio");
  expect(screen.queryByText("Recent chat")).toBeNull();
  await p.user.click(entry);
  await screen.findByRole("group", { name: "Saved recording" });
  await p.user.click(screen.getByRole("button", { name: "Delete recording" }));
  await p.user.click(screen.getByRole("button", { name: "Cancel" }));
  expect(request).toHaveBeenCalledTimes(2);
  await p.user.click(screen.getByRole("button", { name: "Delete recording" }));
  await p.user.click(screen.getByRole("button", { name: "Delete" }));
  expect(request.mock.calls[2]).toEqual(["/api/studio/audio/meeting", { method: "DELETE" }]);
  await screen.findByText(/No saved recordings/);
  expect(URL.revokeObjectURL).toHaveBeenCalledWith("blob:recording");
  p.unmount();
  await waitFor(() => expect(p.cache.getQueriesData({ queryKey: ["studio-audio"] })).toEqual([]));
});

test("leaving a recording aborts detail loading and discards late bytes", async () => {
  mockAudio();
  let finish!: (result: typeof recording) => void;
  const request = vi.spyOn(client, "request")
    .mockResolvedValueOnce([summary])
    .mockImplementationOnce(() => new Promise(resolve => { finish = resolve; }));
  const p = renderSearch();
  await p.filter("Audio");
  await p.user.click(await screen.findByRole("button", { name: /Planning.wav/ }));
  await p.user.click(screen.getByRole("button", { name: "Back to results" }));
  expect(request.mock.calls[1][1]?.signal?.aborted).toBe(true);
  await act(async () => finish(recording));
  expect(URL.createObjectURL).not.toHaveBeenCalled();
  expect(screen.getByRole("button", { name: /Planning.wav/ })).toBeTruthy();
});

test("All opens a match beyond the first transcript page and honors a seek before metadata arrives", async () => {
  mockAudio();
  const segments = Array.from({ length: 95 }, (_, i) => ({ start: i, end: i + 1, text: "Line " + i }));
  const request = vi.spyOn(client, "request")
    .mockResolvedValueOnce({ hits: [{
      id: summary.id, title: summary.title, kind: "audio", segment_index: 94, start: 94, end: 95,
      excerpt: "Line 94", matched_by: "literal",
    }] })
    .mockResolvedValueOnce({ ...recording, segments, segment_count: segments.length });
  const p = renderSearch();
  await p.user.type(p.input, "Line");
  await screen.findByRole("button", { name: /Line 94/ });
  await p.user.keyboard("{Enter}");
  const audio = (await screen.findByRole("group", { name: "Saved recording" })).querySelector("audio")!;
  expect(screen.getByRole("button", { name: /Line 94 Match/ }).getAttribute("aria-current")).toBe("time");
  await p.user.click(screen.getByRole("button", { name: "Previous" }));
  await p.user.click(screen.getByRole("button", { name: /Line 12$/ }));
  fireEvent.loadedMetadata(audio);
  expect(audio.currentTime).toBe(12);
  expect(request).toHaveBeenCalledTimes(2);
  p.unmount();
  expect(URL.revokeObjectURL).toHaveBeenCalledWith("blob:recording");
});

test("deletion remains available if media will not load, and a failed delete can be retried", async () => {
  mockAudio();
  vi.spyOn(client, "request")
    .mockResolvedValueOnce([summary])
    .mockRejectedValueOnce(new Error("unavailable"))
    .mockRejectedValueOnce(new Error("busy"))
    .mockResolvedValueOnce(undefined)
    .mockResolvedValueOnce([]);
  const p = renderSearch();
  await p.filter("Audio");
  await p.user.click(await screen.findByRole("button", { name: /Planning.wav/ }));
  await screen.findByText(/Could not open the recording/);
  await p.user.click(screen.getByRole("button", { name: "Delete recording" }));
  await p.user.click(screen.getByRole("button", { name: "Delete" }));
  await screen.findByText(/Could not delete the recording/);
  expect(screen.getByRole("heading", { name: summary.title })).toBeTruthy();
  await p.user.click(screen.getByRole("button", { name: "Delete" }));
  await screen.findByText(/No saved recordings/);
});
