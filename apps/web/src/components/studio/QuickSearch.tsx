import {
  Maximize2, Bookmark, CornerDownLeft, Folder, GalleryVerticalEnd, MessageCircle, Search,
} from "lucide-react";
import { useState, type RefObject } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  highlight, icons, kinds, literalPattern, matches, sources, useHighlights, useRecordings, useStudioSearch,
  type Filter, type Result,
} from "@/components/search/search-sources";
import type { ChatWorkspace } from "@/hooks/workspace/use-chat-workspace";
import { getProjects, projectKeys } from "@/api/projects";
import { Button } from "@/components/ui/button";
import { timeLabel } from "@/components/ui/audio-player";
import { Input } from "@/components/ui/input";
import { AudioTimeline } from "./AudioTimeline";
import { useStudio, type StudioPane } from "./StudioContext";
import { panes } from "./studio-panes";

// Enter opens the first match. Keep the original action priority across navigation layouts.
const priority: Partial<Record<StudioPane, number>> = { insights: 0, branches: 1 };
const searchTools = panes
  .filter(([pane]) => pane !== "search")
  .sort(([a], [b]) => (priority[a] ?? 2) - (priority[b] ?? 2));

export default function QuickSearch({
  w, close, inputRef,
}: {
  w: ChatWorkspace;
  close: () => void;
  inputRef: RefObject<HTMLInputElement | null> | null;
}) {
  const [text, change] = useState("");
  const [filter, setFilter] = useState<Filter>("all");
  const [recording, setRecording] = useState<Result>();
  const cache = useQueryClient();
  const studio = useStudio()!;
  const query = text.trim();
  const saved = filter === "saved";
  const audio = filter === "audio";
  const browsingAudio = audio && !query;
  const recordings = useRecordings(browsingAudio && w.connection === "ready");
  const search = useStudioSearch({
    query,
    archived: w.showingArchived,
    project_id: studio.project,
    source: saved ? "chat" : filter,
  }, w.connection === "ready");
  const projects = useQuery({ queryKey: projectKeys, queryFn: getProjects, retry: false });
  const names = new Map((projects.data ?? []).map((p) => [p.id, p.name]));
  const highlights = useHighlights();
  const libraryOnly = filter === "memory" || filter === "canvas";
  const recent: Result[] = query || libraryOnly ? [] : browsingAudio
    ? (recordings.data ?? []).map(item => ({ ...item, kind: "audio" }))
    : (saved ? w.conversations : w.conversations.slice(0, 50))
        .map(({ id, title, project_id }) => ({ id, title, project_id, kind: "chat" }));
  const results: Result[] = (query ? search.data?.hits ?? [] : recent).filter(
    (item) => !saved || (item.kind === "chat" && highlights.has(item.id)),
  );
  const literal = literalPattern(query);
  const shortcutQuery = filter === "all" ? query.toLowerCase() : "";
  const matchingProjects = shortcutQuery
    ? projects.data?.filter((p) => p.name.toLowerCase().includes(shortcutQuery)) ?? []
    : [];
  const actions = [
    ...searchTools.map(([pane, title, icon]) => ({ title, icon, run: () => studio.open(pane) })),
    {
      title: "New chat",
      icon: MessageCircle,
      run: () => {
        close();
        void w.handleCreateConversation();
      },
    },
    {
      title: w.focusMode ? "Exit focus mode" : "Focus mode",
      icon: GalleryVerticalEnd,
      run: () => {
        close();
        if (w.focusMode) w.exitFocusMode();
        else w.enterFocusMode();
      },
    },
  ].filter((a) => shortcutQuery && a.title.toLowerCase().includes(shortcutQuery));
  const row =
    "flex w-full min-w-0 items-center gap-3 rounded-lg px-2.5 py-2.5 text-left text-[13px] hover:bg-muted focus-visible:bg-accent focus-visible:ring-inset [&>svg]:size-4 [&>svg]:text-muted-foreground";
  const heading = "px-2.5 pb-1 pt-3 text-[11px] font-semibold uppercase tracking-[0.065em] text-muted-foreground first:pt-1";
  const chatScope = w.showingArchived ? "Archived chats" : query ? "Active chats" : "Recent chats";
  const libraryScope = studio.project ? "Personal library + " + (names.get(studio.project) ?? "current project") : "Personal library";
  const scope = [
    !libraryOnly && !audio && chatScope + (saved ? " with highlights" : "") + " across projects",
    (libraryOnly || (query && filter === "all")) && libraryScope,
    (audio || (query && filter === "all")) && "Personal recordings",
  ].filter(Boolean).join(" · ");

  function open(item: Result) {
    if (item.kind === "audio") {
      setRecording(item);
      return;
    }
    if (item.kind !== "chat") {
      studio.open(item.kind, { itemId: item.id });
      return;
    }
    close();
    void w.handleSelectConversation(item.id, item.message_id ?? (saved ? highlights.get(item.id) : undefined));
  }

  function chooseSource(source: Filter) {
    setRecording(undefined);
    setFilter(source);
  }

  return (
    <div
      className="flex min-h-0 flex-1 flex-col gap-3"
      onKeyDown={(e) => {
        if (e.nativeEvent.isComposing || recording) return;
        const elements = Array.from(
          e.currentTarget.querySelectorAll<HTMLElement>("input,[data-result]:not(:disabled)"),
        );
        const index = elements.indexOf(document.activeElement as HTMLElement);
        if (e.key === "ArrowDown" || e.key === "ArrowUp") {
          e.preventDefault();
          const step = e.key === "ArrowDown" ? 1 : -1;
          elements[(Math.max(0, index) + step + elements.length) % elements.length]?.focus();
        }
        if (e.key === "Enter" && index === 0) {
          e.preventDefault();
          elements[1]?.click();
        }
      }}
    >
      <div className="relative flex gap-2 max-[360px]:[&_button]:px-2">
        <Search aria-hidden="true" className="pointer-events-none absolute left-3.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
        <Input
          ref={inputRef}
          className="h-10 bg-popover pl-10 text-[13px] focus-visible:ring-2"
          autoFocus
          aria-label="Search Cove"
          placeholder="Search Cove…"
          value={text}
          maxLength={256}
          onChange={(e) => { setRecording(undefined); change(e.target.value); }}
        />
        <Button
          variant={saved ? "secondary" : "outline"}
          aria-pressed={saved}
          title="Chats with highlights"
          onClick={() => chooseSource(saved ? "all" : "saved")}
        >
          <Bookmark aria-hidden="true" />
          Saved
        </Button>
        {studio.openSearchPage && (
          <Button variant="outline" size="icon" title="Open search page" aria-label="Open search page"
            onClick={() => studio.openSearchPage?.({ source: filter, query: text })}>
            <Maximize2 aria-hidden="true" />
          </Button>
        )}
      </div>
      <div role="group" aria-label="Search sources" className="flex flex-wrap items-center gap-1">
        {sources.map(([kind, label]) => (
          <Button
            key={kind}
            size="sm"
            variant="ghost"
            aria-pressed={filter === kind}
            className="px-2.5 text-xs font-medium text-muted-foreground aria-pressed:bg-accent aria-pressed:text-primary"
            onClick={() => chooseSource(kind)}
          >
            {label}
          </Button>
        ))}
      </div>
      {recording ? (
        <AudioTimeline
          key={recording.id}
          recording={recording}
          back={() => { setRecording(undefined); inputRef?.current?.focus(); }}
          deleted={() => {
            void cache.resetQueries({ queryKey: ["studio-search"] });
            void cache.resetQueries({ queryKey: ["studio-audio"] });
            setRecording(current => current?.id === recording.id ? undefined : current);
          }}
        />
      ) : (
        <>
          <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
            {actions.length > 0 && <p className={heading}>Actions</p>}
            {actions.map(({ title, icon: Icon, run }) => (
              <Button
                variant="plain"
                size="none"
                type="button"
                key={title}
                className={row}
                data-result
                onClick={run}
              >
                <Icon aria-hidden="true" />
                {title}
              </Button>
            ))}
            {matchingProjects.length > 0 && <p className={heading}>Projects</p>}
            {matchingProjects.map((p) => (
              <Button
                variant="plain"
                size="none"
                type="button"
                className={row}
                key={p.id}
                data-result
                onClick={() => {
                  close();
                  w.handleOpenProject(p.id);
                }}
              >
                <Folder aria-hidden="true" />
                <span className="truncate">{p.name}</span>
              </Button>
            ))}
            <p className="px-2.5 pb-1 pt-3 text-xs text-muted-foreground first:pt-1 [overflow-wrap:anywhere]">{scope}</p>
            {query && !search.failed && !search.pending && search.data?.ranking_unavailable && (
              <p role="status" className="px-2.5 py-1 text-xs text-muted-foreground">
                Keyword ranking unavailable. Showing literal matches.
              </p>
            )}
            {browsingAudio && (recordings.isError || w.connection !== "ready") ? (
              <p role="alert">Could not load recordings.</p>
            ) : browsingAudio && recordings.isPending ? (
              <p role="status" className="p-3 text-sm">Loading recordings…</p>
            ) : query && search.pending ? (
              <p role="status" className="p-3 text-sm">
                Searching…
              </p>
            ) : query && search.failed ? (
              <p role="alert">Search unavailable.</p>
            ) : !results.length ? (
              <p className="p-3 text-sm text-muted-foreground">
                {query
                  ? "No matching items."
                  : browsingAudio
                    ? "No saved recordings. Run Find speech with a transcript in Local tools, then save the recording."
                    : libraryOnly
                      ? "Type to search saved " + (filter === "memory" ? "memories." : "canvases.")
                      : saved ? "No chats with highlights yet." : "No chats here yet."}
              </p>
            ) : (
              results.map((item) => {
                const Icon = item.kind === "chat" && highlights.has(item.id) ? Bookmark : icons[item.kind];
                return (
                  <Button
                    variant="plain"
                    size="none"
                    type="button"
                    className={row}
                    key={item.kind + "/" + item.id + "/" + (item.segment_index ?? "")}
                    data-result
                    disabled={w.isNavigating}
                    onClick={() => open(item)}
                  >
                    <Icon aria-hidden="true" />
                    <span className="min-w-0 flex-1">
                      <span className="block truncate font-medium">{highlight(item.title, literal)}</span>
                      {item.excerpt && (
                        <span className="mt-0.5 line-clamp-2 text-xs leading-relaxed text-muted-foreground [overflow-wrap:anywhere]">
                          {highlight(item.excerpt, literal)}
                        </span>
                      )}
                      {(query || item.project_id || item.kind === "audio") && (
                        <span className="mt-1 block truncate text-xs text-muted-foreground">
                          {kinds[item.kind]}{item.kind === "canvas" && item.revision ? " v" + item.revision : ""}
                          {item.start !== undefined && " · " + timeLabel(item.start)}
                          {item.segment_count !== undefined && " · " + item.segment_count + (item.segment_count === 1 ? " passage" : " passages")}
                          {" · "}{item.project_id ? names.get(item.project_id) ?? "Project" : "Personal"}
                          {item.matched_by && " · " + matches[item.matched_by]}
                        </span>
                      )}
                    </span>
                  </Button>
                );
              })
            )}
          </div>
          <div className="hidden items-center gap-1.5 border-t border-border px-2 pt-3 text-xs text-muted-foreground sm:flex [@media(max-height:540px)]:hidden">
            <kbd>↑ ↓</kbd> Navigate <CornerDownLeft className="ml-3 size-3.5" aria-hidden="true" /> Open
            <kbd className="ml-auto">Esc</kbd> Close
          </div>
        </>
      )}
    </div>
  );
}
