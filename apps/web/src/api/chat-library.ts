import { request } from "./client";
import type {
  LibraryItem, CanvasVersion, UsageReport, BranchLink, RelatedMemories,
  StudioSearchRequest, StudioSearchResults,
} from "@cove/api-contract";

export const libraryKey = ["chat-library"] as const;

export function getLibrary(project: string, kind: LibraryItem["kind"], signal?: AbortSignal) {
  return request<LibraryItem[]>(
    "/api/chat-library?project_id=" + encodeURIComponent(project) + "&kind=" + kind,
    { signal },
  );
}
export function getCanvasVersions(id: string, signal?: AbortSignal) {
  return request<CanvasVersion[]>("/api/chat-library/" + encodeURIComponent(id) + "/versions", { signal });
}
export function saveItem(item: Omit<LibraryItem, "updated_at">) {
  return request<LibraryItem>("/api/chat-library", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(item),
  });
}
export function deleteItem({ id, revision }: LibraryItem) {
  return request("/api/chat-library/" + encodeURIComponent(id), {
    method: "DELETE",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ revision }),
  });
}
export function temporaryChat(model: string, turns: string[], signal: AbortSignal) {
  return request<{ answer: string }>("/api/temporary-chat", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ model, turns }),
    signal,
  });
}

export function getUsageReport() {
  return request<UsageReport>("/api/studio/insights");
}

export function getBranchLinks() {
  return request<BranchLink[]>("/api/studio/branches");
}

export function searchStudio(input: StudioSearchRequest, signal: AbortSignal) {
  return request<StudioSearchResults>("/api/studio/search", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
    signal,
  });
}

export function relatedMemories(project: string, query: string) {
  return request<RelatedMemories>("/api/chat-library/related", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ project, query }),
  });
}
