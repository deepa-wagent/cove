import { useEffect, useRef, useState } from "react";
import { ChevronLeft, Trash2 } from "lucide-react";
import type { AttachmentInput, StudioAudioSegment, StudioSearchHit } from "@cove/api-contract";
import { deleteRecording, getRecording } from "@/api/studio-audio";
import { AudioPlayer, timeLabel } from "@/components/ui/audio-player";
import { Button } from "@/components/ui/button";
import { audioTypes } from "@/lib/studio-audio";

type Playback = { url: string; segments: StudioAudioSegment[] };

function recordingURL({ name, data }: AttachmentInput) {
  const type = audioTypes.get(name.split(".").pop()?.toLowerCase() ?? "");
  if (!type) throw new Error("Unsupported audio format.");
  const binary = atob(data);
  const bytes = new Uint8Array(binary.length);
  for (let i = 0; i < binary.length; i++) bytes[i] = binary.charCodeAt(i);
  return URL.createObjectURL(new Blob([bytes], { type }));
}

export function AudioTimeline({ recording, back, deleted }: {
  recording: Pick<StudioSearchHit, "id" | "title" | "segment_index">;
  back: () => void;
  deleted: () => void;
}) {
  const [playback, setPlayback] = useState<Playback>();
  const [failed, setFailed] = useState(false);
  const [removal, setRemoval] = useState<"idle" | "confirm" | "deleting" | "failed">("idle");
  const { id, title, segment_index: match } = recording;

  // Only the open timeline owns the media. Keep bytes out of the query cache.
  useEffect(() => {
    const job = new AbortController();
    let url: string | undefined;
    void getRecording(id, job.signal).then(({ file, segments }) => {
      if (job.signal.aborted) return;
      if (!segments[match ?? 0]) throw new Error("Missing transcript segment.");
      url = recordingURL(file);
      setPlayback({ url, segments });
    }).catch(() => {
      if (!job.signal.aborted) setFailed(true);
    });
    return () => {
      job.abort();
      if (url) URL.revokeObjectURL(url);
    };
  }, [id, match]);

  async function remove() {
    setRemoval("deleting");
    try {
      await deleteRecording(id);
      deleted();
    } catch {
      setRemoval("failed");
    }
  }

  return (
    <section aria-label="Recording timeline" className="flex min-h-0 flex-1 flex-col gap-2 overflow-y-auto text-sm">
      <div className="flex items-center gap-2">
        <Button variant="ghost" size="sm" aria-label="Back to results" onClick={back} autoFocus>
          <ChevronLeft aria-hidden="true" /> Back
        </Button>
        <h3 className="min-w-0 flex-1 truncate font-semibold" title={title}>{title}</h3>
        {removal === "idle" && (
          <Button variant="ghost" size="icon-sm" aria-label="Delete recording" onClick={() => setRemoval("confirm")}>
            <Trash2 aria-hidden="true" />
          </Button>
        )}
      </div>
      {removal !== "idle" && (
        <div className="flex flex-wrap items-center gap-2 rounded-lg border border-border p-2">
          <p className="flex-1">Permanently delete this recording and its transcript?</p>
          <Button variant="outline" size="sm" disabled={removal === "deleting"} onClick={() => setRemoval("idle")}>
            Cancel
          </Button>
          <Button variant="destructive" size="sm" disabled={removal === "deleting"} onClick={remove}>
            {removal === "deleting" ? "Deleting…" : "Delete"}
          </Button>
          {removal === "failed" && <p role="alert" className="w-full">Could not delete the recording.</p>}
        </div>
      )}
      {failed ? <p role="alert">Could not open the recording. Try searching again.</p>
        : playback ? <Transcript {...playback} match={match} />
        : <p role="status">Loading recording…</p>}
    </section>
  );
}

const pageSize = 60;

function Transcript({ segments, url, match }: Playback & { match?: number }) {
  const player = useRef<HTMLAudioElement>(null);
  const current = useRef<HTMLButtonElement>(null);
  const [active, setActive] = useState(match ?? -1);
  const [page, setPage] = useState(Math.floor((match ?? 0) / pageSize));
  const start = page * pageSize;
  const pending = useRef(match);

  useEffect(() => {
    const audio = player.current!;
    function ready() {
      if (pending.current !== undefined) {
        audio.currentTime = segments[pending.current].start;
        pending.current = undefined;
      }
    }
    function update() {
      const time = audio.currentTime;
      setActive(segments.findIndex(segment => segment.start <= time && time < segment.end));
    }
    if (audio.readyState >= 1) ready();
    else audio.addEventListener("loadedmetadata", ready, { once: true });
    audio.addEventListener("timeupdate", update);
    return () => {
      audio.removeEventListener("loadedmetadata", ready);
      audio.removeEventListener("timeupdate", update);
      if (!audio.paused) audio.pause();
    };
  }, [segments]);

  useEffect(() => {
    if (active >= 0) setPage(Math.floor(active / pageSize));
  }, [active]);

  useEffect(() => {
    current.current?.scrollIntoView?.({ block: "nearest" });
  }, [active, page]);

  function seek(index: number) {
    const audio = player.current!;
    if (audio.readyState >= 1) audio.currentTime = segments[index].start;
    else pending.current = index;
    setActive(index);
  }

  return <>
    <AudioPlayer label="Saved recording" src={url} audioRef={player} volume={1} playbackRate={1} preview />
    {segments.length > pageSize && (
      <div className="flex items-center justify-between gap-2 text-xs text-muted-foreground">
        <Button size="sm" variant="ghost" disabled={!page} onClick={() => setPage(page - 1)}>Previous</Button>
        {start + 1}–{Math.min(start + pageSize, segments.length)} of {segments.length}
        <Button size="sm" variant="ghost" disabled={start + pageSize >= segments.length} onClick={() => setPage(page + 1)}>Next</Button>
      </div>
    )}
    <div key={page} role="group" aria-label="Seek in transcript" className="min-h-20 flex-1 overflow-y-auto overscroll-contain">
      {segments.slice(start, start + pageSize).map((segment, offset) => {
        const index = start + offset;
        return (
          <Button
            key={index}
            ref={index === active ? current : undefined}
            variant="plain"
            size="none"
            className="flex w-full items-baseline gap-3 rounded-lg p-2 text-left text-[13px] hover:bg-muted focus-visible:ring-inset aria-[current=time]:bg-accent aria-[current=time]:text-primary"
            aria-current={index === active ? "time" : undefined}
            aria-label={`Seek to ${timeLabel(segment.start)} ${segment.text}${match === index ? " Match" : ""}`}
            onClick={() => seek(index)}
          >
            <span className="text-xs tabular-nums text-muted-foreground">{timeLabel(segment.start)}</span>
            <span className="min-w-0 flex-1 whitespace-pre-wrap [overflow-wrap:anywhere]">{segment.text}</span>
            {match === index && <span className="text-xs font-medium text-primary">Match</span>}
          </Button>
        );
      })}
    </div>
  </>;
}
