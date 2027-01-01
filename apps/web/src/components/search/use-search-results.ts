import { useQuery } from "@tanstack/react-query";
import { getLibrary, libraryKey } from "@/api/chat-library";
import type { ChatWorkspace } from "@/hooks/workspace/use-chat-workspace";
import { type Filter, type Result, useHighlights, useRecordings, useStudioSearch } from "./search-sources";

export type SearchRow = Result & { modified?: number };

function useRecentLibrary(project: string, kind: "memory" | "canvas", enabled: boolean) {
  return useQuery({
    queryKey: [...libraryKey, project, kind],
    queryFn: ({ signal }) => getLibrary(project, kind, signal),
    enabled, retry: false, gcTime: 0, refetchOnWindowFocus: false,
  });
}

// An empty input browses recent items. Only searches use the ranked API.
// Both paths keep the active chat view and the current library scope.
export function useSearchResults(w: ChatWorkspace, project: string, filter: Filter, query: string) {
  const loading = w.connection === "loading" || w.isClearingChatData;
  const ready = w.connection === "ready" && !w.isClearingChatData;
  const highlights = useHighlights();
  const search = useStudioSearch({
    query, archived: w.showingArchived, project_id: project, source: filter === "saved" ? "chat" : filter,
  }, ready);
  const include = (kind: Result["kind"]) => filter === kind || filter === "all";
  const browse = (kind: Result["kind"]) => ready && !query && include(kind);
  const audio = useRecordings(browse("audio"));
  const memory = useRecentLibrary(project, "memory", browse("memory"));
  const canvas = useRecentLibrary(project, "canvas", browse("canvas"));
  const recent: SearchRow[] = [];
  if (ready && !query) {
    if (include("chat") || filter === "saved") {
      for (const item of w.conversations) {
        recent.push({
          kind: "chat", id: item.id, title: item.title, project_id: item.project_id,
          modified: Date.parse(item.updated_at),
        });
      }
    }
    for (const list of [memory, canvas]) {
      for (const item of list.data ?? []) {
        if (!include(item.kind) || item.paused || (item.project_id && item.project_id !== project)) continue;
        recent.push({
          kind: item.kind, id: item.id, title: item.title, project_id: item.project_id,
          modified: item.updated_at, revision: item.revision, excerpt: item.body?.slice(0, 220),
        });
      }
    }
    if (include("audio")) {
      for (const item of audio.data ?? []) recent.push({ ...item, kind: "audio", modified: item.created_at });
    }
    recent.sort((a, b) => (b.modified || 0) - (a.modified || 0));
  }
  const lists = [memory, canvas, audio].filter(list => list.isEnabled);
  const items: SearchRow[] = !ready ? [] : !query ? recent : !search.failed && !search.pending
    ? search.data?.hits ?? [] : [];
  // Both preview and Open chat must resolve the same turn for title-only hits.
  const rows = filter !== "saved" ? items : items.flatMap(item => {
    const saved = highlights.get(item.id);
    return saved && item.kind === "chat" ? [{ ...item, message_id: item.message_id ?? saved }] : [];
  });
  return {
    rows, highlights,
    pending: loading || (query ? search.pending : lists.some(list => list.isPending)),
    failed: !loading && (!ready || (query ? search.failed : lists.some(list => list.isError))),
    fallback: query && search.data?.ranking_unavailable,
  };
}
