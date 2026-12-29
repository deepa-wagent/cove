// Only completed, session-owned WAV audio crosses this worker boundary.
export async function encodeMP3(wave: Blob, signal?: AbortSignal): Promise<Blob> {
  signal?.throwIfAborted();
  const bytes = await wave.arrayBuffer();
  signal?.throwIfAborted();
  const worker = new Worker(new URL("./speech-mp3.worker.ts", import.meta.url), {type: "module"});
  let abort: (() => void) | undefined;
  try {
    return await new Promise<Blob>((resolve, reject) => {
      abort = () => reject(signal?.reason);
      signal?.addEventListener("abort", abort, {once:true});
      const fail = () => reject(new Error("Could not encode MP3 audio. Try WAV instead."));
      worker.onmessage = ({data}) => data instanceof Blob && data.size ? resolve(data) : fail();
      worker.onerror = worker.onmessageerror = fail;
      worker.postMessage(bytes, [bytes]);
    });
  } finally {
    worker.terminate();
    if (abort) signal?.removeEventListener("abort", abort);
  }
}
