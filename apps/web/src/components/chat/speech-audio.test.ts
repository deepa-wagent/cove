// @vitest-environment node
import { expect, test, vi } from "vitest";
import type { SpeechJob } from "@cove/api-contract";
import { SpeechAudio, speechCues } from "./speech-audio";
import { joinSpeechWaves, speechFilename } from "./speech-stream";

const job: SpeechJob = {
  id:"fixture", state:"completed", model_id:"voice", model_name:"Voice", voice_name:"Local", language:"en",
  ready_chunks:3, total_chunks:3, characters:16, playback_rate:1, volume:.9,
  sentences:["First.", "Second.", "End."], chunk_sentences:[0, 0, 2], chunk_end_sentences:[1, 1, 2],
};

test("PCM buffers share an audio clock, including pause, seek, rescheduling and replay", async () => {
  const source = () => ({
    connect:vi.fn(), disconnect:vi.fn(), stop:vi.fn(), start:vi.fn(), playbackRate:{value:1},
    onended:undefined as (() => void) | undefined,
  });
  const gain = {gain:{value:0}, connect:vi.fn()};
  const context = {
    currentTime:5, state:"running", createGain:() => gain, createBufferSource:vi.fn(source),
    decodeAudioData:vi.fn(async () => ({duration:2})), close:vi.fn().mockResolvedValue(undefined),
  };
  const player = new SpeechAudio(job, context as unknown as AudioContext, false, vi.fn(), vi.fn());
  const outputs = context.createBufferSource.mock.results;
  try {
    for (let i=0; i<3; i++) await player.append(new Blob(["fixture"]), job);
    player.finishLoading();
    expect(outputs.map(result => result.value.start.mock.calls[0])).toEqual([[5,0], [7,0], [9,0]]);
    context.currentTime = 6;
    player.pause();
    expect(player.snapshot().position).toBe(1);
    expect(outputs[1].value.stop).toHaveBeenCalledOnce();
    player.seek(3);
    player.setSpeed(2);
    player.setVolume(.45);
    expect(gain.gain.value).toBe(.45);
    expect(outputs).toHaveLength(3);
    player.resume();
    expect(outputs[3].value.start).toHaveBeenCalledWith(6, 1);
    expect(outputs[4].value.start).toHaveBeenCalledWith(6.5, 0);
    context.currentTime = 7.5;
    outputs[3].value.onended();
    outputs[4].value.onended();
    expect(player.state).toBe("finished");
    player.resume();
    expect(outputs).toHaveLength(8);
    expect(context.decodeAudioData).toHaveBeenCalledTimes(3);
    expect(player.snapshot().position).toBe(0);
  } finally { player.close(); }
  expect(context.close).toHaveBeenCalledOnce();
});

test("sentence cues use the combined duration of subdivided passages", () => {
  const cues = speechCues(job, [{start:0,duration:1}, {start:1,duration:12}, {start:13,duration:2}]);
  expect(cues).toEqual([{sentence:0,start:0},{sentence:1,start:6},{sentence:2,start:13}]);
});

function wave(rate: number, samples: number[]) {
  const header = new DataView(new ArrayBuffer(44));
  header.setUint32(0,0x52494646);
  header.setUint32(8,0x57415645);
  header.setUint16(20,1,true);
  header.setUint16(22,1,true);
  header.setUint32(24,rate,true);
  header.setUint16(34,16,true);
  header.setUint32(36,0x64617461);
  header.setUint32(40,samples.length * 2,true);
  return new Blob([header, new Int16Array(samples)]);
}

test("a combined download preserves all PCM samples and normalizes different voice rates", async () => {
  const combined = await joinSpeechWaves([wave(32000,[1,2]),wave(16000,[3,5])]);
  const bytes = await combined.arrayBuffer();
  expect(new DataView(bytes).getUint32(40,true)).toBe(12);
  expect(Array.from(new Int16Array(bytes,44))).toEqual([1,2,3,4,5,5]);
  await expect(joinSpeechWaves([new Blob(["bad"])] )).rejects.toThrow();
  expect(speechFilename(".../\\\u202e", "m4a")).toBe("cove-reading.m4a");
});
