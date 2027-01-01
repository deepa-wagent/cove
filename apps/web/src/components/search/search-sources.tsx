import { AudioLines, MessageCircle, NotebookPen, PanelsTopLeft } from "lucide-react";
import { useEffect, useMemo, useState } from "react";
import { type QueryClient, useQuery } from "@tanstack/react-query";
import type { StudioAudioSummary, StudioSearchHit, StudioSearchKind, StudioSearchRequest, StudioSearchResults } from "@cove/api-contract";
import { searchStudio } from "@/api/chat-library";
import { listRecordings } from "@/api/studio-audio";
import { highlightPrefix, readHighlights } from "@/lib/chat/answer-highlights";

export type Filter = "all" | StudioSearchKind | "saved";
export type Result = Omit<StudioSearchHit, "matched_by"> & { matched_by?: StudioSearchHit["matched_by"]; segment_count?: number };
export const sources = [["all", "All"], ["chat", "Chats"], ["memory", "Memory"], ["canvas", "Canvas"], ["audio", "Audio"]] as const;
export const kinds = { chat: "Chat", memory: "Memory", canvas: "Canvas", audio: "Audio" };
export const matches = { exact: "Exact match", literal: "Literal match", keyword: "Keyword match" };
export const icons = { chat: MessageCircle, memory: NotebookPen, canvas: PanelsTopLeft, audio: AudioLines };

export function useStudioSearch(input: StudioSearchRequest, ready: boolean) {
  const [debounced, setDebounced] = useState("");
  useEffect(() => {
    const timeout = window.setTimeout(() => setDebounced(input.query), 200);
    return () => window.clearTimeout(timeout);
  }, [input.query]);
  const search = useQuery({
    // Change keys immediately to detach the previous request during the debounce.
    queryKey: ["studio-search", input],
    queryFn: ({ signal }) => searchStudio(input, signal),
    enabled: ready && !!input.query && input.query === debounced,
    gcTime: 0,
    retry: false,
    refetchOnWindowFocus: false,
  });
  return {
    data: search.data,
    pending: ready && (input.query !== debounced || search.isPending),
    failed: !ready || search.isError,
  };
}

// Mark a literal occurrence only. Keyword matches can have different word boundaries.
export function highlight(text: string, literal?: RegExp) {
  const match = literal?.exec(text);
  if (!match) return text;
  return (
    <>
      {text.slice(0, match.index)}
      <mark className="rounded-sm bg-primary/15 font-medium text-foreground">{match[0]}</mark>
      {text.slice(match.index + match[0].length)}
    </>
  );
}

export function useHighlights() {
  return useMemo(() => {
    const result = new Map<string, string>();
    try {
      for (const key of Object.keys(localStorage)) {
        if (!key.startsWith(highlightPrefix)) continue;
        const first = readHighlights(key)?.[0];
        if (first) result.set(key.slice(highlightPrefix.length), first.id);
      }
    } catch {
      /* The library remains searchable if local references are unavailable. */
    }
    return result;
  }, []);
}

export function useRecordings(enabled: boolean) {
  return useQuery({
    queryKey: ["studio-audio", enabled],
    queryFn: ({ signal }) => listRecordings(signal),
    enabled,
    gcTime: 0,
    retry: false,
    refetchOnWindowFocus: false,
  });
}

// A deletion can finish after the user selects another recording. Remove
// just the deleted rows while refreshing so the new player stays mounted.
export async function forgetRecording(cache: QueryClient, id: string) {
  const audio = { queryKey: ["studio-audio"] };
  const search = { queryKey: ["studio-search"] };
  await Promise.all([cache.cancelQueries(audio), cache.cancelQueries(search)]);
  cache.setQueriesData<StudioAudioSummary[]>(audio, list => list?.filter(item => item.id !== id));
  cache.setQueriesData<StudioSearchResults>(search, result => result && ({
    ...result, hits: result.hits.filter(hit => hit.kind !== "audio" || hit.id !== id),
  }));
  await Promise.all([cache.invalidateQueries(audio), cache.invalidateQueries(search)]);
}

export function literalPattern(query: string) {
  return query ? new RegExp(query.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"), "iu") : undefined;
}
