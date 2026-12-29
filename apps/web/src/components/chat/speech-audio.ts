import type { SpeechJob } from "@cove/api-contract";

type AudioChunk = {
  start: number;
  duration: number;
  buffer?: AudioBuffer;
  url?: string;
};

export type SpeechPhase = "preparing" | "playing" | "buffering" | "paused" | "finished" | "failed";
type Progress = { position: number; duration: number; speed: number; volume: number };
type Cue = { sentence: number; start: number };
type PlaybackState = { phase: SpeechPhase; passage?: number; sentence?: number };

function indexAt(items: { start: number }[], position: number) {
  let index = items.length - 1;
  while (index > 0 && items[index].start > position) index--;
  return index;
}

// A provider can return several audio chunks for one passage. It supplies
// passage boundaries, not word timings. Interpolate within each passage by
// character count and keep the same timeline for highlighting and seeking.
export function speechCues(job: SpeechJob, chunks: Pick<AudioChunk, "duration" | "start">[]): Cue[] {
  const { sentences, chunk_sentences: first, chunk_end_sentences: last } = job;
  if (!sentences || !first) return [];
  const cues: Cue[] = [];
  for (let i = 0; i < chunks.length; i++) {
    const from = first[i];
    const to = last?.[i] ?? from;
    if (from === undefined || !sentences[from]) continue;
    const start = chunks[i].start;
    while (i + 1 < chunks.length && first[i + 1] === from && last?.[i + 1] === last?.[i]) i++;
    const duration = chunks[i].start + chunks[i].duration - start;
    const weights = sentences.slice(from, to + 1).map(s => Math.max(1, Array.from(s).length));
    const total = weights.reduce((sum, weight) => sum + weight, 0);
    let count = 0;
    for (const [offset, weight] of weights.entries()) {
      // A long sentence can itself be split across different passages.
      if (!cues.length || cues[cues.length - 1].sentence < from + offset) {
        cues.push({ sentence: from + offset, start: start + duration * count / total });
      }
      count += weight;
    }
  }
  return cues;
}

export function openSpeechContext() {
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

const unreadable = "This browser could not play the audio.";

// Each instance owns a single bounded reading. Retain decoded chunks in this
// window until Stop, replacement, navigation or unload, so replay is local.
export class SpeechAudio {
  private chunks: AudioChunk[] = [];
  private cues: Cue[] = [];
  private job: SpeechJob;
  private context?: AudioContext;
  private gain?: GainNode;
  private media?: HTMLAudioElement;
  private sources = new Set<AudioBufferSourceNode>();
  private timer?: ReturnType<typeof setInterval>;
  private closed = false;
  private complete = false;
  private index = 0;
  private anchor = 0;
  private attempt = 0;
  private phase: SpeechPhase;
  private current: Progress;
  private lastState?: PlaybackState;
  private listeners = new Set<() => void>();
  private onState: (state: PlaybackState) => void;
  private onError: (message: string) => void;

  constructor(job: SpeechJob, context: AudioContext | undefined, paused: boolean,
    onState: (state: PlaybackState) => void, onError: (message: string) => void) {
    this.job = job;
    this.context = context;
    this.onState = onState;
    this.onError = onError;
    this.phase = paused ? "paused" : "preparing";
    this.current = { position: 0, duration: 0, speed: job.playback_rate || 1, volume: job.volume ?? .9 };
    if (context) {
      this.gain = context.createGain();
      this.gain.connect(context.destination);
    } else {
      this.media = new Audio();
      this.media.onerror = () => this.onError(unreadable);
      this.media.ontimeupdate = () => this.tick();
    }
    this.setVolume(this.current.volume);
  }

  subscribe = (listener: () => void) => {
    this.listeners.add(listener);
    return () => { this.listeners.delete(listener); };
  };
  snapshot = () => this.current;
  get state() { return this.phase; }

  extend() {
    this.complete = false;
    if (this.phase === "finished") {
      this.phase = "buffering";
      this.notify();
    }
  }

  private notify(patch: Partial<Progress> = {}) {
    if (this.closed) return;
    this.current = { ...this.current, ...patch };
    for (const listener of this.listeners) listener();
    const sentence = this.cues[indexAt(this.cues, this.current.position)]?.sentence;
    const passage = this.chunks.length ? Math.min(this.index + 1, this.chunks.length) : undefined;
    if (this.phase !== this.lastState?.phase || passage !== this.lastState.passage || sentence !== this.lastState.sentence) {
      this.lastState = { phase: this.phase, passage, sentence };
      this.onState(this.lastState);
    }
  }

  async append(blob: Blob, job: SpeechJob) {
    this.job = job;
    const buffer = this.context && await this.context.decodeAudioData(await blob.arrayBuffer());
    if (this.closed) return;
    const duration = buffer?.duration ?? (job.chunk_durations_ms?.[this.chunks.length] ?? 0) / 1000;
    const start = this.current.duration;
    const chunk = { start, duration, buffer, url: buffer ? undefined : URL.createObjectURL(blob) };
    this.chunks.push(chunk);
    this.cues = speechCues(job, this.chunks);
    this.notify({ duration: start + duration });
    if (this.phase === "paused") return;
    if (this.context && this.sources.size) {
      if (this.anchor + start / this.current.speed < this.context.currentTime) {
        this.anchor = this.context.currentTime - start / this.current.speed;
      }
      this.schedule(chunk);
    } else if (this.phase === "buffering" || this.chunks.length === 1) this.start();
  }

  finishLoading() {
    this.complete = true;
    if (!this.chunks.length) this.onError("No audio was returned. Check Speech settings.");
    else if (this.phase === "buffering") this.end();
  }

  private tick = () => {
    if (this.phase !== "playing") return;
    const { speed, duration } = this.current;
    if (this.context) {
      const position = Math.min(duration, Math.max(0, (this.context.currentTime - this.anchor) * speed));
      while (this.chunks[this.index + 1]?.start <= position) this.index++;
      this.notify({ position });
    } else if (this.media && Number.isFinite(this.media.currentTime)) {
      this.notify({ position: this.chunks[this.index].start + this.media.currentTime });
    }
  };

  private end() {
    clearInterval(this.timer);
    this.index = this.chunks.length;
    this.phase = this.complete ? "finished" : "buffering";
    this.notify({ position: this.current.duration });
  }

  // Queue future PCM chunks on the audio clock, independently of rendering,
  // polling jitter, or throttled background-tab timers.
  private schedule(chunk: AudioChunk, offset = 0) {
    const context = this.context!;
    const source = context.createBufferSource();
    source.buffer = chunk.buffer!;
    source.playbackRate.value = this.current.speed;
    source.connect(this.gain!);
    this.sources.add(source);
    source.onended = () => {
      if (!this.sources.delete(source)) return;
      source.disconnect();
      if (this.sources.size) this.tick();
      else this.end();
    };
    source.start(Math.max(0, this.anchor + (chunk.start + offset) / this.current.speed), offset);
  }

  private start() {
    if (this.closed) return;
    const chunk = this.chunks[this.index];
    if (!chunk) {
      this.phase = this.complete ? "finished" : this.chunks.length ? "buffering" : "preparing";
      this.notify();
      return;
    }
    const offset = Math.max(0, this.current.position - chunk.start);
    const ticket = ++this.attempt;
    const current = () => !this.closed && ticket === this.attempt;
    if (this.context) {
      if (this.context.state === "suspended") {
        // A browser may withhold autoplay indefinitely. Keep Resume reachable.
        this.phase = "paused";
        this.notify();
        void this.context.resume().then(() => {
          if (current() && this.context?.state === "running") this.start();
        }).catch(() => {});
        return;
      }
      this.anchor = this.context.currentTime - this.current.position / this.current.speed;
      for (let i = this.index; i < this.chunks.length; i++) this.schedule(this.chunks[i], i === this.index ? offset : 0);
      this.phase = "playing";
      this.timer = setInterval(this.tick, 150);
      this.notify();
      return;
    }
    const media = this.media!;
    if (this.phase === "buffering" || this.phase === "finished") {
      this.phase = "preparing";
      this.notify();
    }
    media.defaultPlaybackRate = this.current.speed;
    if (media.src !== chunk.url) media.src = chunk.url!;
    media.playbackRate = this.current.speed;
    if (offset || media.currentTime) media.currentTime = offset;
    media.onloadedmetadata = () => {
      if (!current() || chunk.duration || !Number.isFinite(media.duration)) return;
      chunk.duration = media.duration;
      for (let i = this.index + 1; i < this.chunks.length; i++) this.chunks[i].start += media.duration;
      this.cues = speechCues(this.job, this.chunks);
      this.notify({ duration: this.current.duration + media.duration });
    };
    media.onended = () => {
      if (!current()) return;
      this.index++;
      if (this.index === this.chunks.length) {
        media.removeAttribute("src");
        this.end();
      } else {
        this.notify({ position: this.chunks[this.index].start });
        this.start();
      }
    };
    void media.play().then(() => {
      if (!current()) return;
      this.phase = "playing";
      this.notify();
    }).catch(() => {
      if (!current()) return;
      if (media.error) this.onError(unreadable);
      else this.pause();
    });
  }

  private halt() {
    this.attempt++;
    clearInterval(this.timer);
    this.media?.pause();
    for (const source of this.sources) {
      source.onended = null;
      source.stop();
      source.disconnect();
    }
    this.sources.clear();
  }

  pause = () => {
    this.tick();
    this.halt();
    this.phase = "paused";
    this.notify();
  };

  resume = () => {
    if (this.phase === "finished") this.seek(0);
    else if (this.phase === "paused") this.start();
  };

  seek = (seconds: number) => {
    if (!this.chunks.length || this.closed) return;
    this.halt();
    const position = Math.max(0, Math.min(seconds, this.current.duration));
    this.index = position ? indexAt(this.chunks, position) : 0;
    this.notify({ position });
    if (this.phase !== "paused") this.start();
    else if (this.media) {
      const chunk = this.chunks[this.index];
      if (this.media.src !== chunk.url) this.media.src = chunk.url!;
      this.media.currentTime = position - chunk.start;
    }
  };

  seekSentence = (sentence: number) => {
    const cue = this.cues.find(item => item.sentence === sentence);
    if (!cue) return false;
    this.seek(cue.start);
    return true;
  };

  setVolume = (volume: number) => {
    if (this.gain) this.gain.gain.value = volume;
    if (this.media) this.media.volume = volume;
    this.notify({ volume });
  };

  setSpeed = (speed: number) => {
    this.tick();
    this.notify({ speed });
    if (this.media) this.media.defaultPlaybackRate = this.media.playbackRate = speed;
    if (this.context && this.phase === "playing") this.seek(this.current.position);
  };

  close() {
    this.closed = true;
    this.halt();
    if (this.media) {
      this.media.onended = this.media.onerror = this.media.ontimeupdate = this.media.onloadedmetadata = null;
      this.media.removeAttribute("src");
      this.media.load();
    }
    for (const chunk of this.chunks) if (chunk.url) URL.revokeObjectURL(chunk.url);
    this.chunks = [];
    this.listeners.clear();
    void this.context?.close().catch(() => {});
  }
}
