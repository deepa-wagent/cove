import type { SpeechJob } from "@cove/api-contract";

export const maxSpeechBytes = 32 * 1024 * 1024;

// A streaming Generation can start multiple bounded synthesis jobs. Expose
// just one sentence index, playback timeline and download for that answer.
export function joinSpeechStatus(previous: SpeechJob | undefined, job: SpeechJob): SpeechJob {
  if (!previous) return job;
  const offset = previous.sentences?.length ?? 0;
  return {
    ...job,
    ready_chunks: previous.ready_chunks + job.ready_chunks,
    total_chunks: previous.total_chunks + job.total_chunks,
    characters: previous.characters + job.characters,
    cached: previous.cached && job.cached,
    sentences: [...(previous.sentences ?? []), ...(job.sentences ?? [])],
    chunk_durations_ms: [...(previous.chunk_durations_ms ?? []), ...(job.chunk_durations_ms ?? [])],
    chunk_sentences: [...(previous.chunk_sentences ?? []), ...(job.chunk_sentences ?? []).map(index => index + offset)],
    chunk_end_sentences: [...(previous.chunk_end_sentences ?? []), ...(job.chunk_end_sentences ?? []).map(index => index + offset)],
  };
}

export function speechFilename(title: string | undefined, format: string) {
  const safe = (title ?? "").normalize("NFKC").replace(/[\p{Cc}\p{Cf}<>:"/\\|?*]/gu, " ")
    .replace(/\s+/g, " ").replace(/^[. ]+|[. ]+$/g, "");
  // Keep the extension intact even with four-byte Unicode characters.
  return (Array.from(safe).slice(0, 60).join("").trim() || "cove-reading") + "." + format;
}

// The local service returns normalized mono PCM16 WAVs. Some adjacent jobs
// use different local voices. Resample only those with a different rate.
export async function joinSpeechWaves(chunks: Blob[], signal?: AbortSignal) {
  const header = new DataView(await chunks[0].slice(0, 44).arrayBuffer());
  const rate = header.getUint32(24, true);
  let bytes = 44;
  const parts: BlobPart[] = [header];
  for (const blob of chunks) {
    signal?.throwIfAborted();
    const view = new DataView(await blob.slice(0, 44).arrayBuffer());
    const hz = view.getUint32(24, true);
    if (hz < 16000 || hz > 48000 || blob.size <= 44 || blob.size % 2 ||
        view.getUint32(0) !== 0x52494646 || view.getUint32(8) !== 0x57415645 ||
        view.getUint16(20, true) !== 1 || view.getUint16(22, true) !== 1 ||
        view.getUint16(34, true) !== 16 || view.getUint32(36) !== 0x64617461 ||
        view.getUint32(40, true) !== blob.size - 44) throw new Error("Invalid speech audio.");
    const samples = Math.round((blob.size - 44) / 2 * rate / hz);
    bytes += samples * 2;
    if (bytes > maxSpeechBytes) throw new Error("The audio export exceeds its limit.");
    const pcm = blob.slice(44);
    if (hz === rate) parts.push(pcm);
    else {
      const data = new Int16Array(await pcm.arrayBuffer());
      const output = new Int16Array(samples);
      for (let i = 0; i < samples; i++) {
        const position = i * hz / rate;
        const index = Math.floor(position);
        const next = data[Math.min(index + 1, data.length - 1)];
        output[i] = Math.round(data[index] + (next - data[index]) * (position - index));
      }
      parts.push(output);
    }
  }
  header.setUint32(4, bytes - 8, true);
  header.setUint32(40, bytes - 44, true);
  return new Blob(parts, {type: "audio/wav"});
}
