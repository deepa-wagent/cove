import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowLeft, AudioLines, Bookmark, FileText, FolderSearch, Layers, Monitor, PanelRight, Search, X,
} from "lucide-react";
import { getProjects, projectKeys } from "@/api/projects";
import { SearchPreview } from "@/components/search/SearchPreview";
import {
  type Filter, type Result, forgetRecording, highlight, icons, kinds, literalPattern, matches, sources,
} from "@/components/search/search-sources";
import { type SearchRow, useSearchResults } from "@/components/search/use-search-results";
import { LocalToolDialog } from "@/components/settings/LocalTools";
import { type SearchStart, useStudio } from "@/components/studio/StudioContext";
import { timeLabel } from "@/components/ui/audio-player";
import { Button } from "@/components/ui/button";
import { CoveMark } from "@/components/ui/CoveMark";
import { Input } from "@/components/ui/input";
import { lazyPanel } from "@/components/ui/lazy-panel";
import { useNarrowLayout } from "@/hooks/use-media-query";
import type { ChatWorkspace } from "@/hooks/workspace/use-chat-workspace";
import { cn } from "@/lib/utils";

const Documents = lazyPanel("document search", async () =>
  (await import("@/components/settings/LocalDocumentsDialog")).DocumentSearchPane, props => props.onClose());
const tabs = [...sources, ["saved", "Saved"], ["documents", "Documents"], ["project", "Project materials"]] as const;
const tabIcons = { ...icons, all: Layers, saved: Bookmark, documents: FileText, project: FolderSearch };
const date = new Intl.DateTimeFormat(undefined, { month: "short", day: "numeric" });

function rowKey(item: Result) {
  return [item.kind, item.id, item.message_id, item.segment_index, item.revision].join("/");
}

type Props = { w: ChatWorkspace; start?: SearchStart; close: () => void };

export function SearchPage({ w, start, close }: Props) {
  const { project } = useStudio()!;
  const [source, choose] = useState(start?.source ?? "all");
  const [query, change] = useState(start?.query?.slice(0, 256) ?? "");
  const [tool, setTool] = useState(false);
  const page = useRef<HTMLElement>(null);
  const cache = useQueryClient();
  const documents = source === "documents" || source === "project";
  const canAttach = w.conversationView && !w.projectPage && !w.conversationView.archived &&
    !w.conversationView.debate_id && !w.isSending && !w.isNavigating && !w.isLoadingConversation && !w.isClearingChatData;

  useEffect(() => {
    const root = page.current;
    const input = root?.querySelector<HTMLInputElement>('input[data-slot="input"]');
    input?.focus({ preventScroll: true });
    root?.querySelector('[aria-pressed="true"]')?.scrollIntoView?.({ block: "nearest", inline: "nearest" });
  }, [source]);
  useEffect(() => {
    function shortcut(event: globalThis.KeyboardEvent) {
      if (event.defaultPrevented || event.isComposing || event.altKey || event.shiftKey ||
          document.querySelector('[role="dialog"], [role="listbox"], [role="menu"]')) return;
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
        event.preventDefault();
        page.current?.querySelector<HTMLInputElement>('input[data-slot="input"]')?.focus();
      }
    }
    window.addEventListener("keydown", shortcut);
    return () => window.removeEventListener("keydown", shortcut);
  }, []);

  return (
    <main ref={page} aria-label="Cove Search" className="flex h-dvh min-w-0 flex-col overflow-hidden bg-background text-foreground"
      onKeyDown={event => {
        if (event.nativeEvent.isComposing || event.defaultPrevented) return;
        if (!documents && event.target === event.currentTarget.querySelector("input") &&
            (event.key === "ArrowDown" || event.key === "Enter")) {
          const first = event.currentTarget.querySelector<HTMLButtonElement>("[data-search-row]");
          if (first && !first.closest("[hidden]")) {
            event.preventDefault();
            if (event.key === "Enter") first.click();
            else first.focus();
          }
          return;
        }
        if (event.key === "Escape" &&
            event.currentTarget.contains(event.target as Node) && !document.querySelector('[role="dialog"], [role="listbox"]')) {
          event.preventDefault();
          close();
        }
      }}>
      <header className="flex shrink-0 items-center gap-2 border-b border-border px-2 py-2 sm:gap-4 sm:px-4">
        <Button variant="ghost" size="icon-sm" aria-label="Back to workspace" title="Back to workspace" onClick={close}>
          <ArrowLeft aria-hidden="true" />
        </Button>
        <h1 className={cn("flex shrink-0 items-center gap-2 text-base font-semibold tracking-tight", !documents && "max-sm:sr-only")}>
          <span className="size-6"><CoveMark /></span>Cove Search
        </h1>
        {!documents && (
          <div className="relative min-w-0 flex-1 sm:max-w-3xl">
            <Search className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
            <Input aria-label="Search Cove" placeholder="Search chats, memories, canvases and recordings" maxLength={256}
              value={query} onChange={e => change(e.target.value)}
              className="h-9 rounded-lg bg-muted/55 pr-9 pl-9 text-[13px] focus-visible:ring-2" />
            {query && <Button variant="ghost" size="icon-xs" aria-label="Clear query"
              className="absolute top-1.5 right-1.5" onClick={() => {
                change("");
                page.current?.querySelector("input")?.focus();
              }}><X aria-hidden="true" /></Button>}
          </div>
        )}
        <div className="ml-auto flex shrink-0 items-center gap-3">
          <span className="hidden items-center gap-1.5 text-xs text-muted-foreground lg:flex"><Monitor className="size-3.5" />On this Mac</span>
          <Button size="sm" variant="outline" aria-label="Find speech" title="Find speech" onClick={() => setTool(true)}
            className="max-sm:size-8 max-sm:p-0"><AudioLines aria-hidden="true" /><span className="max-sm:sr-only">Find speech</span></Button>
        </div>
      </header>
      <nav aria-label="Search sources" className="flex shrink-0 flex-wrap items-center gap-x-1 border-b border-border px-2 sm:px-4">
        {tabs.map(([id, label]) => {
          if (id === "project" && !project) return null;
          const Icon = tabIcons[id];
          return <Button key={id} size="sm" variant="ghost" aria-pressed={source === id}
            className={cn("h-8 rounded-none border-0 border-b-2 border-transparent px-2 text-xs font-medium text-muted-foreground hover:text-foreground aria-pressed:border-primary aria-pressed:text-primary sm:h-9 sm:px-2.5",
              id === "documents" && "sm:ml-2")}
            onClick={() => choose(id)}>
            <Icon aria-hidden="true" />{label}
          </Button>;
        })}
      </nav>
      {documents ? (
        source === "project" && !project ? <p role="status" className="p-4 text-sm">Open a project to search its materials.</p> :
        <Documents key={source === "project" ? "project/" + project : "documents"}
          projectId={source === "project" ? project : undefined} initialQuery={source === start?.source ? start.query : query}
          initialModel={start?.model} initialSelected={source === start?.source ? start.selected : undefined}
          initialMode={start?.mode} initialMinimum={start?.minimum} initialRerank={start?.rerank}
          onClose={close} onUseSources={canAttach ? w.attachmentDraft.addRetrievedSources : undefined} />
      ) : (
        <WorkspaceResults key={source + "/" + project + "/" + w.showingArchived}
          w={w} filter={source} query={query.trim()} close={close} />
      )}
      {tool && <LocalToolDialog initialMethod="local.segments" onClose={() => {
        setTool(false);
        void cache.invalidateQueries({ queryKey: ["studio-audio"] });
        void cache.invalidateQueries({ queryKey: ["studio-search"] });
      }} />}
    </main>
  );
}

function WorkspaceResults({ w, filter, query, close }: Pick<Props, "w" | "close"> & { filter: Filter; query: string }) {
  const studio = useStudio()!;
  const cache = useQueryClient();
  const narrow = useNarrowLayout("(width < 760px)");
  const [choice, select] = useState<string>();
  const [collapsed, collapse] = useState(false);
  const list = useRef<HTMLDivElement>(null);
  const { rows, highlights, pending, failed, fallback } = useSearchResults(w, studio.project, filter, query);
  const projects = useQuery({ queryKey: projectKeys, queryFn: getProjects, enabled: w.connection === "ready", retry: false });
  const names = new Map((projects.data ?? []).map(item => [item.id, item.name]));
  const literal = literalPattern(query);
  const selected = rows.find(item => rowKey(item) === choice);
  // Reading an original recording always takes an explicit action.
  const preview = collapsed ? undefined : selected ?? (!narrow && rows[0]?.kind !== "audio" ? rows[0] : undefined);
  const scope = [
    (filter === "all" || filter === "chat" || filter === "saved") && (w.showingArchived ? "Archived chats" : "Active chats"),
    (filter === "all" || filter === "canvas" || filter === "memory") &&
      (studio.project ? "Personal + " + (names.get(studio.project) ?? "current project") : "Personal library"),
    (filter === "all" || filter === "audio") && "Personal recordings",
  ].filter(Boolean).join(" · ");

  useEffect(() => {
    select(undefined);
    if (list.current) list.current.scrollTop = 0;
  }, [query]);
  // Restore focus as soon as the list is visible, before the next shortcut.
  useLayoutEffect(() => {
    if (collapsed) list.current?.querySelector<HTMLElement>('[aria-current="true"]')?.focus();
  }, [collapsed]);

  function show(item: Result) {
    select(rowKey(item));
    collapse(false);
  }
  function back() {
    if (preview) select(rowKey(preview));
    collapse(true);
  }
  function open(item: Result) {
    if (w.isNavigating || item.kind === "audio") return;
    close();
    if (item.kind === "chat") {
      void w.handleSelectConversation(item.id, item.message_id);
    } else studio.open(item.kind, { itemId: item.id });
  }
  function move(event: KeyboardEvent) {
    if (event.nativeEvent.isComposing || event.defaultPrevented) return;
    if (event.key === "Escape" && preview && (narrow || choice)) {
      event.preventDefault();
      back();
      return;
    }
    if (event.key !== "ArrowDown" && event.key !== "ArrowUp") return;
    const buttons = Array.from(list.current?.querySelectorAll<HTMLButtonElement>("[data-search-row]") ?? []);
    if (!buttons.length) return;
    event.preventDefault();
    const i = buttons.indexOf(document.activeElement as HTMLButtonElement);
    const next = i + (event.key === "ArrowDown" ? 1 : -1);
    if (next < 0) list.current?.closest("main")?.querySelector("input")?.focus();
    else if (next < buttons.length) {
      buttons[next].focus();
      if (!narrow && rows[next].kind !== "audio") show(rows[next]);
    }
  }

  return (
    <div className="flex min-h-0 min-w-0 flex-1">
      <section aria-label="Search results" onKeyDown={move} hidden={!!preview && narrow}
        className={cn("flex min-h-0 min-w-0 flex-col", preview && narrow ? "hidden" : preview ? "w-[46%] border-r border-border" : "flex-1")}>
        <div className="flex h-12 shrink-0 items-center gap-3 border-b border-border bg-muted/35 px-3.5">
          <h2 aria-live="polite" className="shrink-0 text-[13px] font-semibold tabular-nums">
            {pending ? "Loading…" : query ? rows.length + (rows.length === 1 ? " result" : " results") : "Recent · " + rows.length}
          </h2>
          <span title={scope} className="min-w-0 flex-1 truncate text-xs text-muted-foreground">{scope}</span>
          {!narrow && rows.length > 0 && (
            <Button variant="ghost" size="icon-sm" aria-label="Toggle preview" aria-pressed={!!preview}
              title={preview ? "Hide preview" : "Show preview"} onClick={() => preview ? back() : show(selected ?? rows[0])}>
              <PanelRight aria-hidden="true" />
            </Button>
          )}
        </div>
        {failed && <p role="alert" className="border-b border-border px-4 py-2 text-xs text-destructive">Some results could not be loaded.</p>}
        {fallback && <p role="status" className="border-b border-border px-4 py-2 text-xs text-muted-foreground">Keyword ranking unavailable. Showing literal matches.</p>}
        <div ref={list} className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
          {!pending && !failed && rows.length === 0 && (
            <p className="px-4 py-6 text-sm text-muted-foreground">{query ? "No matches. Try a different phrase or source."
              : filter === "audio" ? "No saved recordings. Choose Find speech to save a transcript."
              : filter === "saved" ? "No chats with highlights yet." : "No recent items here."}</p>
          )}
          {rows.map(item => (
            <ResultRow key={rowKey(item)} item={item} literal={literal} saved={item.kind === "chat" && highlights.has(item.id)}
              active={rowKey(item) === (preview ? rowKey(preview) : choice)}
              owner={item.project_id ? names.get(item.project_id) ?? "Project" : "Personal"}
              choose={() => show(item)} />
          ))}
        </div>
      </section>
      {preview && <div className="flex min-h-0 min-w-0 flex-1 flex-col bg-card"
        onKeyDown={event => {
          if (event.key === "Escape" && !event.defaultPrevented && !event.nativeEvent.isComposing) {
            event.preventDefault();
            back();
          }
        }}>
        <SearchPreview key={rowKey(preview)} item={preview} query={query} project={studio.project}
          archived={w.showingArchived} open={() => open(preview)} back={back} focusBack={narrow}
          deleted={() => {
            select(current => current === rowKey(preview) ? undefined : current);
            void forgetRecording(cache, preview.id);
          }} />
      </div>}
    </div>
  );
}

function ResultRow({ item, literal, active, owner, saved, choose }: {
  item: SearchRow; literal?: RegExp; active: boolean; owner: string; saved: boolean; choose: () => void;
}) {
  const Icon = saved ? Bookmark : icons[item.kind];
  return (
    <Button data-search-row variant="plain" size="none" aria-current={active ? "true" : undefined}
      className="flex w-full min-w-0 gap-2.5 rounded-none border-0 border-b border-l-[3px] border-border/60 border-l-transparent px-3 py-2 text-left hover:bg-muted/60 focus-visible:ring-inset aria-current:border-l-primary aria-current:bg-accent"
      onClick={choose}>
      <Icon aria-hidden="true" className={cn("size-4 self-start mt-0.5", active ? "text-primary" : "text-muted-foreground")} />
      <span className="min-w-0 flex-1">
        <span className="flex min-w-0 items-center gap-2">
          <span className="min-w-0 flex-1 truncate text-[13px] leading-5 font-semibold">{highlight(item.title || "Untitled", literal)}</span>
          <span className="shrink-0 text-[11px] text-muted-foreground tabular-nums">
            {item.matched_by ? matches[item.matched_by] : item.modified ? date.format(item.modified) : ""}
          </span>
        </span>
        <span className="flex min-w-0 items-center gap-2 text-xs leading-[18px] text-muted-foreground">
          <span className="shrink-0 font-medium text-foreground/80">
            {kinds[item.kind]}{item.kind === "canvas" && item.revision ? " v" + item.revision : ""}
          </span>
          {item.start !== undefined && <span className="shrink-0 font-semibold text-primary tabular-nums">{timeLabel(item.start)}</span>}
          {item.segment_count !== undefined && <span className="shrink-0">{item.segment_count} {item.segment_count === 1 ? "passage" : "passages"}</span>}
          <span className="max-w-[32%] truncate">{owner}</span>
          {item.excerpt && <span className="min-w-0 flex-1 truncate border-l border-border pl-2">{highlight(item.excerpt, literal)}</span>}
        </span>
      </span>
    </Button>
  );
}
