import { useEffect, useRef, useState, useSyncExternalStore, type ReactElement } from "react";
import { Download, Loader2, Pause, Play, RotateCcw, RotateCw, Settings2, Volume2, VolumeX, X } from "lucide-react";
import type { SpeechFormat } from "@cove/api-contract";
import { Button } from "@/components/ui/button";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Slider } from "@/components/ui/slider";
import { Tooltip } from "@/components/ui/tooltip";
import { useWorkspaceActive } from "@/lib/workspace-active";
import { cn } from "@/lib/utils";
import type { SpeechControl } from "./LocalSpeech";
import type { SpeechAudio } from "./speech-audio";

function formatTime(value: number) {
  const seconds = Math.floor(value);
  return Math.floor(seconds / 60) + ":" + String(seconds % 60).padStart(2, "0");
}

function skip(audio: SpeechAudio | undefined, seconds: number) {
  if (audio) audio.seek(audio.snapshot().position + seconds);
}

function useSpeechShortcuts(speech: SpeechControl) {
  const latest = useRef(speech);
  latest.current = speech;
  const active = useWorkspaceActive();
  const { audio, phase, kind } = speech.playback ?? {};
  const enabled = !!phase && phase !== "failed" && kind !== "preview";

  useEffect(() => {
    if (!enabled || !active) return;
    function press(event: KeyboardEvent) {
      if (event.defaultPrevented || event.isComposing || event.altKey || event.ctrlKey || event.metaKey) return;
      if (event.target instanceof Element && event.target.closest(
        'textarea,input,select,button,a,[contenteditable],[role="textbox"],[role="slider"],[role="menu"],[role="dialog"]'
      )) return;
      if (document.querySelector('[role="dialog"], [role="alertdialog"]') || window.getSelection()?.isCollapsed === false) return;
      const { playback, pause, resume, seekSentence } = latest.current;
      if (!playback) return;
      if (event.key === " " && !event.shiftKey) {
        event.preventDefault();
        if (!event.repeat) (playback.phase === "paused" || playback.phase === "finished" ? resume : pause)();
      } else if (event.key === "ArrowLeft" || event.key === "ArrowRight") {
        const direction = event.key === "ArrowLeft" ? -1 : 1;
        if (event.shiftKey) {
          if (playback.sentence === undefined || event.repeat) return;
          seekSentence(playback.sentence + direction);
        } else skip(playback.audio, direction * 10);
        event.preventDefault();
      }
    }
    window.addEventListener("keydown", press);
    return () => window.removeEventListener("keydown", press);
  }, [active, enabled]);

  useEffect(() => {
    const session = navigator.mediaSession;
    if (!session || !audio || !enabled) return;
    // Never send conversation titles or spoken text to the system media UI.
    if (typeof MediaMetadata === "function") session.metadata = new MediaMetadata({title: "Read aloud", artist: "Cove"});
    const actions: [MediaSessionAction, MediaSessionActionHandler][] = [
      ["play", () => latest.current.resume()],
      ["pause", () => latest.current.pause()],
      ["stop", () => latest.current.stop()],
      ["seekbackward", event => skip(audio, -(event.seekOffset ?? 10))],
      ["seekforward", event => skip(audio, event.seekOffset ?? 10)],
      ["seekto", event => { if (event.seekTime !== undefined) audio.seek(event.seekTime); }],
    ];
    const supported: MediaSessionAction[] = [];
    for (const [action, handler] of actions) {
      // Browsers support different subsets of the media keys.
      try { session.setActionHandler(action, handler); supported.push(action); } catch { /* unsupported */ }
    }
    function update() {
      const { position, duration, speed } = audio!.snapshot();
      if (duration > 0) session.setPositionState?.({duration, playbackRate: speed, position: Math.min(position, duration)});
    }
    update();
    const unsubscribe = audio.subscribe(update);
    return () => {
      unsubscribe();
      for (const action of supported) session.setActionHandler(action, null);
      session.playbackState = "none";
      session.metadata = null;
      session.setPositionState?.();
    };
  }, [audio, enabled]);
  useEffect(() => {
    if (enabled && audio && navigator.mediaSession) {
      navigator.mediaSession.playbackState = phase === "playing" ? "playing" : "paused";
    }
  }, [audio, enabled, phase]);
}

function IconButton({ label, hint, children, onClick, disabled, primary }: {
  label: string;
  hint?: string;
  children: ReactElement;
  onClick: () => void;
  disabled?: boolean;
  primary?: boolean;
}) {
  return <Tooltip content={hint || label} suppressRestoredFocus>
    <Button size="icon-sm" variant={primary ? "default" : "ghost"} disabled={disabled}
      aria-label={label} onClick={onClick} className="rounded-full">{children}</Button>
  </Tooltip>;
}

function DownloadAudio({ speech }: { speech: SpeechControl }) {
  const [open, setOpen] = useState(false);
  const busy = speech.playback?.exporting;
  return <Popover open={open} onOpenChange={setOpen}>
    <PopoverTrigger asChild>
      <Button size="icon-sm" variant="ghost" aria-label="Download audio" title="Download audio" disabled={busy}>
        {busy ? <Loader2 className="animate-spin" aria-hidden="true"/> : <Download aria-hidden="true"/>}
      </Button>
    </PopoverTrigger>
    <PopoverContent side="top" className="grid w-52 gap-1 p-2">
      <p className="px-2 py-1 text-xs font-medium text-muted-foreground">Download audio</p>
      {(["wav", "mp3", "m4a"] as SpeechFormat[]).map(format =>
        <Button key={format} size="sm" variant="ghost" className="justify-start"
          onClick={() => { setOpen(false); speech.download(format); }}>
          <Download aria-hidden="true"/>Download {format.toUpperCase()}
        </Button>
      )}
    </PopoverContent>
  </Popover>;
}

const empty = { position: 0, duration: 0, speed: 1, volume: .9 };
const emptySnapshot = () => empty;
const idle = () => () => {};

export function SpeechPlayer({speech}: {speech: SpeechControl}) {
  useSpeechShortcuts(speech);
  const state = speech.playback!;
  const { phase, job, audio, sentence } = state;
  const { position, duration, volume, speed } = useSyncExternalStore(audio?.subscribe ?? idle, audio?.snapshot ?? emptySnapshot);
  const playing = job?.provider ? "Reading with " + job.model_name : "Reading on this Mac";
  const loading = phase === "preparing" || phase === "buffering";
  const finished = phase === "finished";
  const failed = phase === "failed";
  const paused = phase === "paused";
  const action = finished ? "Replay" : paused ? "Resume" : "Pause";
  const saved = job?.state === "completed";
  const status = phase === "playing" ? playing : paused ? "Reading paused" : finished ? "Reading finished" :
    failed ? "Reading unavailable" : phase === "buffering" ? "Buffering audio…" : "Preparing audio…";
  const voice = job && (job.provider ? job.voice_name : job.model_name + " · " + job.voice_name);
  const caption = sentence === undefined ? undefined : job?.sentences?.[sentence];
  const volumeLabel = Math.round(volume * 100) + "%";
  return <div className="@container/speech grid gap-1.5 text-xs">
    <div className="flex min-w-0 items-center gap-2">
      <div className="min-w-0 flex-1">
        <div className="flex min-w-0 items-center gap-1.5">
          {loading && <Loader2 className="size-3 shrink-0 animate-spin text-primary" aria-hidden="true"/>}
          <p role="status" className="truncate font-semibold">{status}</p>
          {state.label && <p className="truncate text-muted-foreground" title={state.label}>{state.label}</p>}
        </div>
        {voice && <p className="truncate text-[11px] text-muted-foreground">
          {voice}{job?.cached && " · Cached"}{speech.queued ? " · " + speech.queued + " queued" : ""}
        </p>}
      </div>
      {job && job.total_chunks > 1 && <span className="hidden text-[11px] text-muted-foreground tabular-nums @min-[26rem]/speech:block">
        {state.passage ? "Passage " + state.passage + " of " + job.total_chunks : job.ready_chunks + " passages ready"}
      </span>}
      <div className="flex items-center text-muted-foreground">
        {saved && <DownloadAudio speech={speech}/>}
        {state.kind !== "preview" && <IconButton label="Speech settings" onClick={speech.openSettings}><Settings2 aria-hidden="true"/></IconButton>}
        <IconButton label={finished || failed ? "Close read aloud" : "Stop reading"} onClick={speech.stop}><X aria-hidden="true"/></IconButton>
      </div>
    </div>
    {!failed && <>
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <div className="flex items-center gap-0.5">
          <IconButton label="Back 10 seconds" hint="Back 10 seconds · ←" disabled={!duration} onClick={() => skip(audio, -10)}>
            <RotateCcw aria-hidden="true"/>
          </IconButton>
          <IconButton primary label={action} hint={action + " · Space"} onClick={paused || finished ? speech.resume : speech.pause}>
            {finished ? <RotateCcw aria-hidden="true"/> : paused ? <Play aria-hidden="true"/> : <Pause aria-hidden="true"/>}
          </IconButton>
          <IconButton label="Forward 10 seconds" hint="Forward 10 seconds · →" disabled={!duration} onClick={() => skip(audio, 10)}>
            <RotateCw aria-hidden="true"/>
          </IconButton>
        </div>
        <div className="order-last flex min-w-0 basis-full items-center gap-2 text-[11px] text-muted-foreground tabular-nums @min-[26rem]/speech:order-none @min-[26rem]/speech:flex-1">
          <span>{formatTime(position)}</span>
          {duration ? <Slider aria-label="Playback position" min={0} max={duration} step={.1}
            value={Math.min(position, duration)} onValueChange={value => audio?.seek(value)}
            aria-valuetext={formatTime(position) + " of " + formatTime(duration) + (saved ? "" : " buffered")}/>
            : <div className="my-2 h-1.5 w-full rounded-full bg-muted" aria-hidden="true"/>}
          <span title={saved ? "Total time" : "Audio available so far"}>{duration ? formatTime(duration) + (saved ? "" : "+") : "–:––"}</span>
        </div>
        <div className="ml-auto flex items-center gap-0.5">
          <Popover>
            <PopoverTrigger asChild>
              <Button variant="ghost" size="sm" className="px-2 text-xs tabular-nums" disabled={!audio}
                aria-label="Playback speed" title="Playback speed">{speed}×</Button>
            </PopoverTrigger>
            <PopoverContent side="top" className="grid w-64 gap-2 text-xs">
              <p className="flex justify-between font-medium">Playback speed <span>{speed}×</span></p>
              <Slider aria-label="Playback speed" min={.5} max={2} step={.05} value={speed}
                aria-valuetext={speed + "×"} onValueChange={value => audio?.setSpeed(value)}/>
              <div className="flex justify-between">
                {[.75, 1, 1.25, 1.5, 2].map(rate =>
                  <Button key={rate} size="xs" variant={speed === rate ? "secondary" : "ghost"}
                    className="px-1.5" onClick={() => audio?.setSpeed(rate)}>{rate}×</Button>)}
              </div>
            </PopoverContent>
          </Popover>
          <Popover>
            <PopoverTrigger asChild>
              <Button aria-label="Playback volume" title={"Playback volume · " + volumeLabel} variant="ghost" size="icon-sm" disabled={!audio}>
                {volume ? <Volume2 aria-hidden="true"/> : <VolumeX aria-hidden="true"/>}
              </Button>
            </PopoverTrigger>
            <PopoverContent className="grid w-52 gap-1 text-xs" side="top">
              <p className="flex justify-between font-medium">Volume <span>{volumeLabel}</span></p>
              <Slider aria-label="Playback volume" min={0} max={1} step={.05} value={volume}
                aria-valuetext={volumeLabel} onValueChange={value => audio?.setVolume(value)}/>
            </PopoverContent>
          </Popover>
        </div>
      </div>
      {caption && !finished && <Popover>
        <PopoverTrigger asChild>
          <Button size="none" variant="ghost" className="min-w-0 justify-start rounded-lg bg-muted/50 px-2 py-1.5 text-xs font-normal"
            aria-label="Choose a sentence" title="Choose a sentence · Shift + ← / →">
            <span className="truncate">{caption}</span>
          </Button>
        </PopoverTrigger>
        <PopoverContent side="top" align="start" className="grid max-h-72 w-[min(30rem,calc(100vw-2rem))] gap-1 p-2">
          {job?.sentences?.map((line, index) =>
            <Button key={index} size="none" variant="ghost" aria-current={index === sentence}
              className={cn("justify-start gap-2 whitespace-normal rounded-lg p-2 text-left text-xs font-normal", index === sentence && "bg-primary/10 text-primary")}
              onClick={() => speech.seekSentence(index)}>
              <span className="self-start text-muted-foreground tabular-nums">{index + 1}</span>{line}
            </Button>
          )}
        </PopoverContent>
      </Popover>}
    </>}
    {state.error && <p role="alert" className="text-destructive">{state.error}</p>}
  </div>;
}
