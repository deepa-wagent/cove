import { createContext, useMemo, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { ChevronDown, Loader2, Square, Volume2 } from "lucide-react";
import type { AnswerSpeechOptions, SpeechFormat, SpeechJob, SpeechPreview, SpeechProviderId, SpeechConfiguration, SpeechSettings } from "@cove/api-contract";
import * as api from "@/api/speech";
import { LocalServiceError } from "@/api/client";
import { Checkbox } from "@/components/ui/checkbox";
import { ConfirmationDialog } from "@/components/ui/ConfirmationDialog";
import { Button } from "@/components/ui/button";
import { lazyPanel } from "@/components/ui/lazy-panel";
import { Dialog, DialogContent, DialogOverlay, DialogTitle } from "@/components/ui/dialog";
import { dialogStyles } from "@/styles/conversation-dialog";
import { answerToolsStyles } from "@/styles/answer-tools";
import { cn } from "@/lib/utils";
import { Tooltip } from "@/components/ui/tooltip";
import type { AnswerSource } from "./AnswerActions";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { highlightPrefix, onHighlightsDeleted } from "@/lib/chat/answer-highlights";
import { rememberSpeechPreset, speechPresetsForDestination } from "@/lib/speech-presets";
import type { SpeechAudio, SpeechPhase } from "./speech-audio";
import { joinSpeechStatus, joinSpeechWaves, maxSpeechBytes, speechFilename } from "./speech-stream";

const SpeechPresetPicker = lazyPanel(
  "voice presets",
  async () => (await import("../settings/SpeechVoiceLibrary")).SpeechPresetPicker,
);
const SpeechPlayer = lazyPanel(
  "playback controls",
  async () => (await import("./SpeechPlayer")).SpeechPlayer,
);

export type SpeechResult = "finished" | "stopped" | "failed";
type ReadingDecision = "cancel" | "once" | "remember";
type AutomaticOptions = {
  provider?: SpeechProviderId;
  approval_revision?: string;
  streaming?: boolean;
  generation_id: string;
  read_start?: number;
  read_end?: number;
};
type AutomaticReading = { source: AnswerSource; options: AutomaticOptions; id: string };
type Reading = {
  kind: "answer" | "preview" | "debate";
  sourceId?: string;
  conversationId?: string;
  label?: string;
  title?: string;
  automatic?: boolean;
  streaming?: boolean;
  generationId?: string;
  presetId?: string;
  selection?: string;
};
type Playback = Reading & {
  phase: SpeechPhase;
  job?: SpeechJob;
  audio?: SpeechAudio;
  passage?: number;
  sentence?: number;
  error?: string;
  exporting?: boolean;
};
export type SpeechControl = {
  playback?: Playback;
  queued: number;
  settings?: SpeechSettings;
  presetId: string;
  setPresetId: (id: string) => void;
  read: (source: AnswerSource, selection?: string, presetId?: string, startSentence?: number) => void;
  enqueue: (source: AnswerSource, options: AutomaticOptions) => void;
  cancelAutomatic: (generationId?: string) => void;
  preview: (input: SpeechPreview) => void;
  readDebateTurn: (debateId: string, turnId: string, label: string, presetId?: string, title?: string) => Promise<SpeechResult>;
  ensureReady: () => Promise<boolean>;
  stop: () => void;
  pause: () => void;
  resume: () => void;
  download: (format: SpeechFormat) => void;
  seekSentence: (index: number) => void;
  openSettings: () => void;
};
const SpeechContext = createContext<SpeechControl | undefined>(undefined);
const SpeechDockContext = createContext<((node: HTMLDivElement | null) => void) | undefined>(undefined);
export function SpeechDock() {
  const attach = useContext(SpeechDockContext);
  return attach ? <div className="empty:hidden" ref={attach}/> : null;
}
export const useLocalSpeech = () => useContext(SpeechContext);

function sameAnswer(state: Playback | undefined, source: AnswerSource) {
  return state?.kind === "answer" && state.conversationId === source.conversationId &&
    !!state.sourceId && (source.messageId === state.sourceId || (!!source.generationId && source.generationId === state.sourceId));
}

export function readingAnswer(state: Playback | undefined, source: AnswerSource) {
  return sameAnswer(state, source) && state?.phase !== "failed" && state?.phase !== "finished";
}

type Props = {
  children: ReactNode;
  conversationId?: string;
  settings?: SpeechSettings;
  onDiscover: () => void;
  onSettings: () => void;
};

function openSpeechContext() {
  // Open synchronously in the click handler so user activation is still valid.
  if (typeof AudioContext === "undefined") return;
  try {
    const context = new AudioContext();
    if (context.state === "suspended") void context.resume().catch(() => {});
    return context;
  } catch {
    // Older web views and browsers with an audio context limit use <audio>.
    return;
  }
}

export function LocalSpeechProvider({children, conversationId, settings, onDiscover, onSettings}: Props) {
  const [dock, setDock] = useState<HTMLDivElement | null>(null);
  const [playback, setPlayback] = useState<Playback>();
  const [missing, setMissing] = useState(false);
  const [queued, setQueued] = useState(0);
  const [preset, setPresetId] = useState("");
  const presetId = settings?.presets?.some(p => p.id === preset && (p.provider || "") === (settings.provider || "")) ? preset : "";
  const epoch = useRef(0);
  const readingRef = useRef<Reading | undefined>(undefined);
  const stream = useRef<{ status?: SpeechJob; blobs: Blob[]; bytes: number } | undefined>(undefined);
  const active = useRef<AutomaticReading | undefined>(undefined);
  const queue = useRef<AutomaticReading[]>([]);
  const blocked = useRef(new Set<string>());
  const jobId = useRef<string | undefined>(undefined);
  const pendingStops = useRef(new Set<string>());
  const audio = useRef<SpeechAudio | undefined>(undefined);
  const opening = useRef<AudioContext | undefined>(undefined);
  const paused = useRef(false);
  const controller = useRef<AbortController | undefined>(undefined);
  const drained = useRef<((error?: string) => void) | undefined>(undefined);
  const callbacks = useRef({onDiscover, onSettings});
  callbacks.current = {onDiscover, onSettings};
  const [confirmation, setConfirmation] = useState<{name: string; content: string; remember?: boolean}>();
  const decision = useRef<((choice: ReadingDecision) => void) | undefined>(undefined);
  const debateProvider = useRef<{provider: SpeechProviderId; approval_revision?: string} | undefined>(undefined);
  const decide = useCallback((choice: ReadingDecision) => {
    const resolve = decision.current;
    decision.current = undefined;
    setConfirmation(undefined);
    resolve?.(choice);
  }, []);

  const flushStops = useCallback(() => {
    for (const id of pendingStops.current) {
      if (id !== jobId.current) void api.stopSpeech(id).catch(() => {});
    }
    pendingStops.current.clear();
  }, []);

  const releaseJob = useCallback((replacingPreview = false) => {
    drained.current?.();
    drained.current = undefined;
    controller.current?.abort();
    controller.current = undefined;
    if (jobId.current) pendingStops.current.add(jobId.current);
    jobId.current = undefined;
    // The next preview may reuse the same job. Wait for its ID before
    // sending a DELETE that could stop the new player.
    if (!replacingPreview) flushStops();
  }, [flushStops]);

  const release = useCallback((replacingPreview = false) => {
    decide("cancel");
    epoch.current++;
    releaseJob(replacingPreview);
    audio.current?.close();
    audio.current = undefined;
    void opening.current?.close().catch(() => {});
    opening.current = undefined;
    paused.current = false;
    readingRef.current = undefined;
    stream.current = undefined;
    setPlayback(undefined);
  }, [decide, releaseJob]);

  const reset = useCallback((replacingPreview: boolean) => {
    // Later streaming events from an interrupted answer must not restart it.
    if (readingRef.current?.generationId) blocked.current.add(readingRef.current.generationId);
    if (active.current) blocked.current.add(active.current.id);
    for (const item of queue.current) blocked.current.add(item.id);
    while (blocked.current.size > 128) blocked.current.delete(blocked.current.values().next().value!);
    active.current = undefined;
    queue.current = [];
    setQueued(0);
    release(replacingPreview);
  }, [release]);
  const stop = useCallback(() => reset(false), [reset]);
  const cancelAutomatic = useCallback((generationId?: string) => {
    if (generationId) blocked.current.add(generationId);
    if (readingRef.current?.automatic && (!generationId || readingRef.current.generationId === generationId)) stop();
    else if (queue.current.length) {
      queue.current = generationId ? queue.current.filter(item => item.id !== generationId) : [];
      setQueued(queue.current.length);
    }
  }, [stop]);

  const lastConversation = useRef(conversationId);
  useEffect(() => {
    if (lastConversation.current === conversationId) return;
    lastConversation.current = conversationId;
    setMissing(false);
    if (!settings?.continue_across_chats || readingRef.current?.kind !== "answer" || !jobId.current || decision.current) stop();
  }, [conversationId, settings?.continue_across_chats, stop]);
  useEffect(() => {
    const end = () => stop();
    const unsubscribe = onHighlightsDeleted(keys => {
      if (!keys || keys.has(highlightPrefix + readingRef.current?.conversationId) ||
          queue.current.some(item => keys.has(highlightPrefix + item.source.conversationId))) stop();
    });
    window.addEventListener("pagehide", end);
    return () => {
      unsubscribe();
      window.removeEventListener("pagehide", end);
      stop();
    };
  }, [stop]);

  async function confirmProvider(config: SpeechConfiguration, content: string, version: number, kind: "answer" | "debate") {
    if (version !== epoch.current) return;
    const provider = config.providers?.find(p => p.id === config.settings.provider);
    if (!provider?.configured) throw new Error("Check the provider and key in Speech settings.");
    decide("cancel");
    setConfirmation({name: provider.name, content, remember: kind === "answer" ? false : undefined});
    const choice = await new Promise<ReadingDecision>(resolve => { decision.current = resolve; });
    if (choice !== "cancel" && version === epoch.current) return {
      id: provider.id, remember: choice === "remember", revision: config.settings.approval_revisions?.[provider.id],
    };
  }

  async function readAnswer(source: AnswerSource, selection?: string, options?: AnswerSpeechOptions) {
    const version = epoch.current;
    const request = (provider?: SpeechProviderId, remember = false, revision?: string) => {
      const { conversationId, messageId } = source;
      const confirmed = revision ? {...options, approval_revision: revision} : options;
      if (confirmed) return api.readAnswer(conversationId, messageId, selection, provider, remember, confirmed);
      if (provider) return api.readAnswer(conversationId, messageId, selection, provider, remember);
      return api.readAnswer(conversationId, messageId, selection);
    };
    try {
      // Local-only answers stay local even when a cloud provider is saved.
      return await request();
    } catch (error) {
      if (version !== epoch.current) return;
      if (!(error instanceof LocalServiceError) || error.envelope.error.code !== "speech_confirmation_required") throw error;
      const config = await api.getSpeechConfiguration();
      const provider = await confirmProvider(config, selection ? "the selected text" : "this answer", version, "answer");
      if (provider && version === epoch.current) return request(provider.id, provider.remember, provider.revision);
    }
  }

  async function begin(start: () => Promise<SpeechJob | undefined>, reading: Reading): Promise<SpeechResult> {
    const continuing = reading.streaming && reading.generationId === readingRef.current?.generationId && stream.current;
    if (continuing) {
      releaseJob();
      audio.current?.extend();
      setPlayback(value => value && {...value, ...reading, exporting: false, job: undefined});
    } else {
      if (reading.automatic) release();
      else reset(reading.kind === "preview" && readingRef.current?.kind === "preview");
      setPlayback({...reading, phase: "preparing"});
      opening.current = openSpeechContext();
      if (reading.streaming) stream.current = {blobs: [], bytes: 0};
    }
    const previous = stream.current?.status;
    const version = epoch.current;
    readingRef.current = reading;
    setMissing(false);
    const update = (patch: Partial<Playback>) => {
      if (version === epoch.current) setPlayback(value => value && {...value, ...patch});
    };
    function fail(message: string) {
      if (version !== epoch.current) return;
      stop();
      setPlayback({...reading, phase: "failed", error: message});
    }
    try {
      const { SpeechAudio } = await import("./speech-audio");
      if (version !== epoch.current) return "stopped";
      // Do not abort admission. A late reply still needs cancellation by ID.
      const job = await start();
      if (!job) {
        if (version === epoch.current) stop();
        return "stopped";
      }
      if (version !== epoch.current) {
        if (reading.kind === "preview" && readingRef.current?.kind === "preview" && !jobId.current) {
          pendingStops.current.add(job.id);
        } else if (job.id !== jobId.current) {
          void api.stopSpeech(job.id).catch(() => {});
        }
        return "stopped";
      }
      jobId.current = job.id;
      flushStops();
      if (reading.presetId) rememberSpeechPreset(reading.presetId);
      const abort = new AbortController();
      controller.current = abort;
      const finished = new Promise<string | undefined>(resolve => { drained.current = resolve; });
      const player = audio.current ?? new SpeechAudio(job, opening.current, paused.current, state => {
        update(state);
        if (version !== epoch.current) return;
        if (state.phase === "finished") drained.current?.();
        if (state.phase === "finished" || state.phase === "playing") queueMicrotask(() => pump.current());
      }, error => {
        if (version !== epoch.current) return;
        if (drained.current) drained.current(error);
        fail(error);
      });
      opening.current = undefined;
      audio.current = player;
      update({job: joinSpeechStatus(previous, job), audio: player});
      let downloaded = 0;
      let bytes = stream.current?.bytes ?? 0;
      while (version === epoch.current) {
        const status = await api.getSpeechJob(job.id, abort.signal);
        if (version !== epoch.current) return "stopped";
        if (status.state === "failed" || status.state === "stopped") throw new Error(status.error || "Reading stopped.");
        const combined = joinSpeechStatus(previous, status);
        if (status.state !== "completed") update({job: combined});
        for (; downloaded < status.ready_chunks; downloaded++) {
          const blob = await api.speechAudio(job.id, downloaded, abort.signal);
          if (version !== epoch.current) return "stopped";
          bytes += blob.size;
          if (bytes > maxSpeechBytes) throw new Error("This reading exceeds the audio limit. Select a shorter passage.");
          stream.current?.blobs.push(blob);
          await player.append(blob, combined);
          if (version !== epoch.current) return "stopped";
        }
        if (status.state === "completed") {
          // From here all playback (including replay while offline) is local.
          update({job: combined});
          player.finishLoading();
          if (stream.current) {
            stream.current.status = combined;
            stream.current.bytes = bytes;
            drained.current = undefined;
            // Let the next part of the same answer buffer while audio plays.
            return "finished";
          }
          const problem = await finished;
          if (version !== epoch.current) return "stopped";
          drained.current = undefined;
          if (problem) throw new Error(problem);
          return "finished";
        }
        await new Promise(resolve => setTimeout(resolve, downloaded ? 250 : 120));
      }
      return "stopped";
    } catch (error) {
      if (version !== epoch.current) return "stopped";
      const requiresModel = error instanceof LocalServiceError && error.envelope.error.code === "speech_model_required";
      fail(error instanceof Error && !(error instanceof DOMException) ? error.message : "This browser could not play the audio.");
      if (requiresModel) setMissing(true);
      return "failed";
    }
  }

  async function ensureReady(){
    const version=epoch.current;
    const configuration=await api.getSpeechConfiguration();
    if(version!==epoch.current)return false;
    const {settings,models}=configuration;
    debateProvider.current = undefined;
    if (settings.provider) {
      const provider = await confirmProvider(configuration, "each new completed model turn while debate read aloud is on", version, "debate");
      if (!provider || version !== epoch.current) return false;
      debateProvider.current = {provider: provider.id, approval_revision: provider.revision};
      return true;
    }
    const choices=settings.mode==="manual"?models.filter(model=>model.id===settings.model_id):models.filter(model=>
      model.languages.some(language=>{
        if(language==="ja")return true;
        const preferred=language==="zh"?settings.chinese_model_id:settings.english_model_id;
        return !preferred||preferred===model.id;
      }));
    if(!choices.some(model=>model.installed)){setMissing(true);return false;}
    if(!choices.some(model=>model.installed&&model.runtime_ready))throw new Error("The local speech runtime is unavailable. Check Speech settings or update Cove.");
    return true;
  }

  const pump = useRef<() => void>(() => {});
  pump.current = () => {
    if (active.current || !queue.current.length) return;
    const state = audio.current?.state;
    if (state === "paused" || paused.current) return;
    if (state && state !== "finished" && readingRef.current?.generationId !== queue.current[0].id) return;
    const next = queue.current.shift()!;
    active.current = next;
    setQueued(queue.current.length);
    const { source, options: { provider, ...options } } = next;
    const requested = presetId ? {...options, preset_id: presetId} : options;
    void begin(() => api.readAnswer(source.conversationId, source.messageId, undefined, provider, false,
      {...requested, automatic: true}), {
      kind: "answer", conversationId: source.conversationId, sourceId: source.messageId,
      automatic: true, streaming: options.streaming, generationId: next.id, label: source.title, presetId,
    }).then(result => {
      if (active.current !== next) return;
      active.current = undefined;
      if (result === "finished") pump.current();
    });
  };
  const enqueue = useCallback((source: AnswerSource, options: AutomaticOptions) => {
    const id = options.generation_id || source.messageId;
    if (!id || blocked.current.has(id)) return;
    // Do not interrupt a manual reading, voice test, or Debate.
    if (readingRef.current && !readingRef.current.automatic && audio.current?.state !== "finished") {
      blocked.current.add(id);
      return;
    }
    const last = queue.current.at(-1);
    // Pausing never starts another request. Coalesce contiguous text ranges
    // instead of accumulating copies of a growing answer while waiting.
    const reference = {...source, body: ""};
    if (options.streaming && last?.id === id && last.options.provider === options.provider &&
        last.options.approval_revision === options.approval_revision &&
        last.options.streaming && last.options.read_end === options.read_start) {
      last.options = {...last.options, read_end: options.read_end};
      last.source = reference;
    } else if (queue.current.length < 32) queue.current.push({source: reference, options, id});
    else {
      blocked.current.add(id);
      setPlayback(value => value && {...value, error: "The reading queue is full. Read this answer manually when ready."});
      return;
    }
    setQueued(queue.current.length);
    pump.current();
  }, []);

  const pause = () => {
    paused.current = true;
    audio.current?.pause();
    setPlayback(value => value && {...value, phase: "paused"});
  };
  const resume = () => {
    paused.current = false;
    if (audio.current) audio.current.resume();
    else setPlayback(value => value && {...value, phase: "preparing"});
  };

  async function download(format: SpeechFormat) {
    const id = jobId.current;
    if (!id) return;
    const version = epoch.current;
    setPlayback(value => value && {...value, exporting: true, error: undefined});
    try {
      const signal = controller.current?.signal;
      let blob: Blob;
      if (stream.current) {
        const wave = await joinSpeechWaves(stream.current.blobs.slice(), signal);
        blob = format === "m4a" ? await api.encodeSpeechM4A(wave, signal)
          : format === "mp3" ? await (await import("@/api/speech-mp3")).encodeMP3(wave, signal) : wave;
      } else blob = await api.speechAudio(id, undefined, signal, format);
      if (epoch.current !== version || signal?.aborted) return;
      const url = URL.createObjectURL(blob);
      const link = document.createElement("a");
      link.href = url;
      link.download = speechFilename(readingRef.current?.title ?? readingRef.current?.label, format);
      link.click();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
    } catch {
      if (epoch.current === version && jobId.current === id) setPlayback(value => value && {...value, error: "The audio could not be exported. Try another format."});
    } finally {
      if (epoch.current === version && jobId.current === id) setPlayback(value => value && {...value, exporting: false});
    }
  }

  const value = useMemo<SpeechControl>(() => ({
    playback, settings, presetId, setPresetId, queued, enqueue, cancelAutomatic,
    read: (source, selection, id = presetId, startSentence) => {
      if (playback?.phase === "finished" && sameAnswer(playback, source) && !active.current && !queue.current.length &&
          !playback.job?.start_sentence && startSentence === undefined && playback.selection === selection && playback.presetId === id) {
        resume();
        return;
      }
      const options = id || startSentence !== undefined
        ? {...(id ? {preset_id: id} : {}), ...(startSentence !== undefined ? {start_sentence: startSentence} : {})}
        : undefined;
      void begin(() => readAnswer(source, selection, options), {
        kind: "answer", conversationId: source.conversationId, sourceId: source.messageId,
        label: source.title, selection, presetId: id,
      });
    },
    readDebateTurn: (debateId, turnId, label, id, title) => begin(() => api.readDebateTurn({
      debate_id: debateId, turn_id: turnId, ...(id ? {preset_id: id} : {}),
      ...debateProvider.current,
    }), {kind: "debate", sourceId: turnId, label, title, presetId: id}),
    ensureReady,
    preview: input => void begin(() => api.previewSpeech(input), {kind: "preview"}),
    stop, pause, resume, download,
    seekSentence: index => {
      const moved = audio.current?.seekSentence(index);
      if (moved) resume();
      else if (playback?.job?.sentences?.[index] && playback.conversationId && playback.sourceId && !playback.automatic) {
        const {conversationId, sourceId: messageId, selection, presetId: id, label} = playback;
        const options = {start_sentence: index, ...(id ? {preset_id: id} : {})};
        void begin(() => readAnswer({conversationId, messageId, body: ""}, selection, options),
          {kind: "answer", conversationId, sourceId: messageId, selection, presetId: id, label});
      }
    },
    openSettings: () => { stop(); callbacks.current.onSettings(); },
  }), [playback, settings, presetId, queued, enqueue, cancelAutomatic, stop]);
  const player = (playback?.kind === "answer" || playback?.kind === "debate") &&
    <div role="region" aria-label="Read aloud player" className={cn(
      "max-h-[32dvh] overflow-auto rounded-2xl border border-border bg-popover p-3 text-popover-foreground",
      dock ? "mx-auto mb-2 w-[min(46rem,calc(100%-2rem))] shadow-sm" :
        "fixed bottom-5 left-1/2 z-60 w-[min(40rem,calc(100vw-2rem))] -translate-x-1/2 shadow-popover"
    )}><SpeechPlaybackControls/></div>;
  return <SpeechContext.Provider value={value}><SpeechDockContext.Provider value={setDock}>{children}</SpeechDockContext.Provider>
    {player && (dock ? createPortal(player,dock) : player)}
    {confirmation && <ConfirmationDialog open focusCancel
      title={`Read with ${confirmation.name}?`}
      description={`Cove will send ${confirmation.content} to ${confirmation.name} for speech synthesis. Your provider may charge for this, even if you stop playback.`}
      confirmLabel={`Send to ${confirmation.name}`}
      onConfirm={() => decide(confirmation.remember ? "remember" : "once")} onCancel={() => decide("cancel")}>
      {confirmation.remember !== undefined && <label className="flex cursor-pointer items-start gap-2 text-sm">
        <Checkbox className="mt-0.5 shrink-0" checked={confirmation.remember}
          aria-label={`Don't ask again for ${confirmation.name}`}
          onCheckedChange={checked => setConfirmation(current => current && {...current, remember: checked === true})} />
        <span>Don't ask again for {confirmation.name}
          <span className="mt-1 block text-xs leading-relaxed text-muted-foreground">
            Applies to answers and selected text across chats on this Mac. Change this in Settings → Speech.
          </span>
        </span>
      </label>}
    </ConfirmationDialog>}
    <Dialog open={missing} onClose={()=>setMissing(false)} className={dialogStyles.conversationDialog}>
      <DialogOverlay className={dialogStyles.conversationDialog_backdrop}/>
      <div className={dialogStyles.conversationDialog_viewport}><DialogContent className={dialogStyles.conversationDialog_panel}>
        <DialogTitle as="h2">Add a local voice</DialogTitle>
        <p>Download a speech model in On this Mac &gt; Discover, or choose an installed voice in Speech settings. Your conversation and unsent draft stay here. Debate read aloud stays off until you enable it again.</p>
        <div className={dialogStyles.conversationDialog_actions}>
          <Button variant="ghost" onClick={()=>setMissing(false)}>Cancel</Button>
          <Button variant="outline" onClick={()=>{setMissing(false);stop();callbacks.current.onSettings();}}>Speech settings</Button>
          <Button autoFocus onClick={()=>{setMissing(false);stop();callbacks.current.onDiscover();}}>Open Discover</Button>
        </div>
      </DialogContent></div>
    </Dialog>
  </SpeechContext.Provider>;
}

export function SpeechPlaybackControls() {
  const speech = useLocalSpeech();
  return speech?.playback ? <SpeechPlayer speech={speech}/> : null;
}

export function ReadAloudButton({source,selection}:{source:AnswerSource;selection?:string}){
  const speech = useLocalSpeech();
  const [open, setOpen] = useState(false);
  if(!speech||!source.body.trim())return null;
  const presets = speech.settings && !selection && speechPresetsForDestination(speech.settings);
  const chosen = presets && presets.find(item => item.id === speech.presetId);
  const tooLong=Boolean(selection && Array.from(selection).length>6000);
  const active = !selection && readingAnswer(speech.playback, source);
  const preparing=active&&['preparing','buffering'].includes(speech.playback!.phase);
  const label=tooLong?"Select up to 6,000 characters to read aloud":selection?"Read selected text aloud":active?"Stop reading this answer":"Read aloud";
  return <>
    <Tooltip content={chosen && label === "Read aloud" ? "Read with " + chosen.name : label} suppressRestoredFocus>
      <Button
        size={selection ? "icon-xs" : "icon-sm"}
        variant="ghost"
        aria-label={label}
        aria-pressed={active}
        disabled={tooLong}
        onClick={() => active ? speech.stop() : speech.read(source, selection)}
        className={cn(!selection && answerToolsStyles.action, active && "text-primary")}
      >
        {preparing ? <Loader2 className="animate-spin" aria-hidden="true" /> : active ? <Square aria-hidden="true" /> : <Volume2 aria-hidden="true" />}
      </Button>
    </Tooltip>
    {presets && presets.length > 0 && <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <Button variant="ghost" size="icon-xs" aria-label="Choose a voice preset"
          className={cn("-ml-1.5 w-5", chosen && "text-primary")}><ChevronDown aria-hidden="true"/></Button>
      </PopoverTrigger>
      <PopoverContent side="top" align="start" className="grid gap-3">
        <SpeechPresetPicker settings={speech.settings!} value={speech.presetId}
          onChange={speech.setPresetId} label="Voice for this window"/>
        <Button size="sm" onClick={() => { setOpen(false); speech.read(source); }}>
          <Volume2 aria-hidden="true"/>Read this answer
        </Button>
      </PopoverContent>
    </Popover>}
  </>;
}
