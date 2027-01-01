// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import * as api from "@/api/chat-library";
import * as recordings from "@/api/studio-audio";
import * as projects from "@/api/projects";
import * as conversations from "@/api/conversations";
import { StudioContext, type SearchStart } from "@/components/studio/StudioContext";
import type { ChatWorkspace } from "@/hooks/workspace/use-chat-workspace";
import { setupControlTests } from "@/test/control-helpers";
import { SearchPage } from "./SearchPage";

setupControlTests();
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

function page(start: SearchStart = {}, narrow = false) {
  vi.stubGlobal("matchMedia", () => ({ matches: narrow, addEventListener() {}, removeEventListener() {} }));
  const cache = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const user = userEvent.setup();
  const close = vi.fn();
  const open = vi.fn();
  const select = vi.fn();
  const w = { connection: "ready", conversations: [], showingArchived: false, handleSelectConversation: select } as unknown as ChatWorkspace;
  vi.spyOn(projects, "getProjects").mockResolvedValue([]);
  vi.spyOn(recordings, "listRecordings").mockResolvedValue([{ id: "r", title: "Friday.wav", segment_count: 3, created_at: 25 }]);
  const audio = vi.spyOn(recordings, "getRecording").mockRejectedValue(new Error("no original"));
  vi.spyOn(api, "getLibrary").mockImplementation(async (_, kind) => kind === "canvas" ? [] : [
    { id: "m", project_id: "work", kind, paused: false, body: "First line", title: "Release note", updated_at: 50, revision: 3 },
    { id: "p", project_id: "work", kind, paused: true, body: "private", title: "Hidden", updated_at: 55, revision: 1 },
  ]);
  const search = vi.spyOn(api, "searchStudio").mockResolvedValue({ hits: [
    { id: "c", kind: "chat", title: "Launch review", excerpt: "Launch checklist", matched_by: "literal", message_id: "turn" },
  ] });
  vi.spyOn(conversations, "getConversation").mockResolvedValue({
    id: "c", title: "Launch review", created_at: "", updated_at: "",
    messages: [{ id: "turn", conversation_id: "c", created_at: "", role: "user", body: "Launch checklist" }],
  });
  const view = render(<QueryClientProvider client={cache}>
    <StudioContext.Provider value={{ open, project: "work" }}>
      <SearchPage w={w} start={start} close={close} />
    </StudioContext.Provider>
  </QueryClientProvider>);
  return { ...view, cache, user, open, select, close, audio, search };
}

test("recent items respect scope, load audio only on request and open the reviewed library item", async () => {
  const p = page();
  const results = within(screen.getByRole("region", { name: "Search results" }));
  const memory = await results.findByRole("button", { name: /Release note/ });
  expect(results.queryByText("Hidden")).toBeNull();
  expect(await results.findByText("Friday.wav")).toBeTruthy();
  expect(p.audio).not.toHaveBeenCalled();
  expect(p.search).not.toHaveBeenCalled();
  await p.user.click(memory);
  await p.user.click(await screen.findByRole("button", { name: "Open memory" }));
  expect(p.open).toHaveBeenCalledWith("memory", { itemId: "m" });
  expect(p.close).toHaveBeenCalledOnce();
});

test("expanding a query keeps the filter and opens the matching chat turn without putting text in the URL", async () => {
  const p = page({ source: "chat", query: "Launch" });
  const input = screen.getByRole("textbox", { name: "Search Cove" });
  expect(document.activeElement).toBe(input);
  const open = await screen.findByRole("button", { name: "Open chat" });
  expect(p.search).toHaveBeenCalledWith({ source: "chat", query: "Launch", archived: false, project_id: "work" }, expect.any(AbortSignal));
  expect(location.href).not.toContain("Launch");
  await p.user.click(open);
  expect(p.select).toHaveBeenCalledWith("c", "turn");
  p.unmount();
  await waitFor(() => expect(p.cache.getQueriesData({ queryKey: ["studio-search"] })).toEqual([]));
});

test("on narrow screens Enter previews and Back restores the focused row and query", async () => {
  const p = page({ source: "chat", query: "Launch" }, true);
  const item = await screen.findByRole("button", { name: /Launch review/ });
  expect(screen.queryByLabelText("Search preview")).toBeNull();
  await p.user.keyboard("{Enter}");
  await p.user.click(await screen.findByRole("button", { name: "Back to results" }));
  expect(screen.getByDisplayValue("Launch")).toBeTruthy();
  expect(screen.queryByLabelText("Search preview")).toBeNull();
  expect(item.getAttribute("aria-current")).toBe("true");
  expect(p.close).not.toHaveBeenCalled();
  await p.user.keyboard("{Control>}k{/Control}");
  expect(document.activeElement).toBe(screen.getByRole("textbox", { name: "Search Cove" }));
});
