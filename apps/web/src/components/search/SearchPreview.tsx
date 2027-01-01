import { useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { ArrowUpRight, Check, ChevronLeft, Copy } from "lucide-react";
import { getCanvasVersions, getLibrary } from "@/api/chat-library";
import { getConversation } from "@/api/conversations";
import { ArenaContext } from "@/components/studio/ArenaState";
import { AudioTimeline } from "@/components/studio/AudioTimeline";
import { Button } from "@/components/ui/button";
import { splitReasoning } from "@/lib/chat/reasoning";
import { copyText } from "@/lib/clipboard";
import { highlight, literalPattern, type Result } from "./search-sources";

type Props = {
  item: Result;
  project: string;
  archived: boolean;
  query: string;
  focusBack?: boolean;
  open: () => void;
  back: () => void;
  deleted: () => void;
};
type Block = { id: string; text: string; speaker?: string };
type Preview = { title: string; blocks: Block[] };

// Return only text eligible for display. Keep other library entries, canvas
// history, attachments and reasoning out of the preview cache.
async function readPreview(
  item: Result, project: string, archived: boolean, signal: AbortSignal,
  blind?: (requestId: string) => boolean,
): Promise<Preview | null> {
  const scope = item.project_id ?? "";
  if (item.kind === "chat") {
    const page = item.message_id ? { turns: 3, cursor: { around: item.message_id } } : { turns: 3 };
    const chat = await getConversation(item.id, page, signal);
    // Chat search spans projects. A moved chat no longer belongs to this hit.
    if (chat.id !== item.id || !!chat.archived !== archived || (chat.project_id ?? "") !== scope) return null;
    // Keep an explicitly matched answer without revealing the order of its
    // peers. Older retries may only identify their originating batch.
    const masked = chat.generation_batches?.filter(batch => batch.targets.length > 1 && !batch.context_frozen &&
      !batch.selected_generation_id && !batch.context_skipped && blind?.(batch.client_request_id)) ?? [];
    const blocks: Block[] = [];
    for (const m of chat.messages) {
      if (m.conversation_id !== chat.id) continue;
      if (m.role === "user") blocks.push({ id: m.id, text: m.body, speaker: "You" });
      if (m.role !== "assistant") continue;
      if (m.id !== item.message_id && masked.some(batch => batch.id === m.generation_batch_id ||
        batch.targets.some(target => target.generation.assistant_message_id === m.id))) continue;
      const text = splitReasoning(m.body).answer;
      if (text) blocks.push({ id: m.id, text, speaker: "Assistant" });
    }
    if (item.message_id && !blocks.some(block => block.id === item.message_id)) return null;
    return { title: chat.title || "Untitled chat", blocks };
  }
  if (item.kind === "audio" || (scope && scope !== project)) return null;
  const list = await getLibrary(project, item.kind, signal);
  const current = list.find(entry => entry.id === item.id && entry.kind === item.kind);
  if (!current || current.paused || current.project_id !== scope ||
      (item.revision !== undefined && current.revision !== item.revision)) return null;
  let text = current.body;
  if (current.kind === "canvas") {
    // Listings omit canvas text. Never fall back to a previous version.
    signal.throwIfAborted();
    const [latest] = await getCanvasVersions(current.id, signal);
    if (latest?.revision !== current.revision) return null;
    text = latest.body;
  }
  return { title: current.title, blocks: [{ id: current.id, text }] };
}

function highlightAll(text: string, literal?: RegExp) {
  if (!literal) return text;
  const parts: ReactNode[] = [];
  let start = 0;
  for (const match of text.matchAll(literal)) {
    parts.push(text.slice(start, match.index),
      <mark key={match.index} className="rounded-sm bg-primary/15 text-foreground">{match[0]}</mark>);
    start = match.index + match[0].length;
    // Bound the markup for common single-character queries, preserving all text.
    if (parts.length >= 200) break;
  }
  return <>{parts}{text.slice(start)}</>;
}

function CopyText({ blocks, message }: { blocks: Block[]; message?: string }) {
  const [status, setStatus] = useState<"idle" | "copied" | "failed">("idle");
  useEffect(() => {
    if (status === "idle") return;
    const timer = window.setTimeout(() => setStatus("idle"), 2000);
    return () => window.clearTimeout(timer);
  }, [status]);
  const label = message ? "Copy matched message" : "Copy text";
  async function copy() {
    const visible = message ? blocks.filter(block => block.id === message) : blocks;
    setStatus(await copyText(visible.map(block => block.text).join("\n\n")) ? "copied" : "failed");
  }
  return <>
    {status === "failed" && <span role="alert" className="text-xs text-destructive">Copy failed</span>}
    {status === "copied" && <span role="status" className="sr-only">Copied</span>}
    <Button type="button" size="icon-sm" variant="ghost" aria-label={label} title={label} onClick={copy}>
      {status === "copied" ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}
    </Button>
  </>;
}

function TextPreview({ item, project, archived, query, open, back, focusBack }: Props) {
  const arena = useContext(ArenaContext);
  const preview = useQuery({
    queryKey: ["search-preview", project, archived, item.kind, item.id, item.project_id, item.message_id, item.revision, arena?.blind],
    queryFn: ({ signal }) => readPreview(item, project, archived, signal, arena?.hidden),
    gcTime: 0,
    retry: false,
  });
  const data = preview.isError ? null : preview.data;
  const content = useRef<HTMLDivElement>(null);
  const term = query.trim();
  const literal = literalPattern(term);
  const all = literal && new RegExp(literal, "giu");
  useEffect(() => {
    const body = content.current;
    if (!body || !data) return;
    const message = body.querySelector("[data-match]");
    const target = (message ?? body).querySelector("mark") ?? message;
    if (target) target.scrollIntoView?.({ block: "center" });
    else body.scrollTop = 0;
  }, [data, item.message_id, term]);

  return (
    <section aria-label="Search preview" className="flex min-h-0 min-w-0 flex-1 flex-col">
      <header className="flex h-12 shrink-0 items-center gap-1 border-b border-border px-2.5">
        <Button type="button" size="icon-sm" variant="ghost" aria-label="Back to results" autoFocus={focusBack} onClick={back}>
          <ChevronLeft aria-hidden="true" />
        </Button>
        <h3 className="min-w-0 flex-1 truncate pr-1 text-[13px] font-semibold" title={data?.title}>
          {data ? highlight(data.title, literal) : "Preview"}
        </h3>
        {data && <>
          {data.blocks.length > 0 && <CopyText blocks={data.blocks} message={item.message_id} />}
          <Button type="button" size="sm" variant="outline" className="px-2.5 text-xs" onClick={open}>
            Open {item.kind} <ArrowUpRight aria-hidden="true" />
          </Button>
        </>}
      </header>
      <div ref={content} className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-4 text-sm sm:px-5">
        {preview.isPending ? (
          <p role="status" className="py-4 text-muted-foreground">Loading preview…</p>
        ) : !data ? (
          <p role="alert" className="py-4 text-muted-foreground">This result changed or is unavailable. Search again.</p>
        ) : !data.blocks.length ? (
          <p className="py-4 text-muted-foreground">No messages yet.</p>
        ) : data.blocks.map(block => (
          <article key={block.id} data-match={block.id === item.message_id || undefined}
            className="border-b border-border/60 py-4 last:border-0">
            {block.speaker && (
              <div className="mb-1 flex items-center gap-2 text-xs font-medium text-muted-foreground">
                {block.speaker}
                {block.id === item.message_id && <span className="text-primary">Match</span>}
              </div>
            )}
            <p dir="auto" className="select-text whitespace-pre-wrap leading-6 [overflow-wrap:anywhere]">
              {highlightAll(block.text, all)}
            </p>
          </article>
        ))}
      </div>
    </section>
  );
}

export function SearchPreview(props: Props) {
  if (props.item.kind !== "audio") return <TextPreview {...props} />;
  return (
    <div className="flex min-h-0 min-w-0 flex-1 flex-col p-3">
      <AudioTimeline recording={props.item} back={props.back} deleted={props.deleted} />
    </div>
  );
}
