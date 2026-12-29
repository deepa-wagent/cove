// @vitest-environment node
import { afterEach, expect, test, vi } from "vitest";
import { pcmToMP3 } from "./speech-mp3-encoder";

afterEach(() => {
  vi.unstubAllGlobals();
  vi.resetModules();
});

test("does not install the encoder on a window", async () => {
  const page = { onmessage: vi.fn(), importScripts: vi.fn() };
  const previous = page.onmessage;
  vi.stubGlobal("self", page);
  vi.stubGlobal("window", page);
  await import("./speech-mp3.worker");
  expect(page.onmessage).toBe(previous);
});

test("only accepts audio on the worker channel", async () => {
  const worker = {
    importScripts: vi.fn(), location: { origin: "http://localhost" },
    postMessage: vi.fn(), onmessage: (_event: MessageEvent) => {},
  };
  vi.stubGlobal("self", worker);
  await import("./speech-mp3.worker");
  const data = new ArrayBuffer(10);
  worker.onmessage(new MessageEvent("message", { origin: "https://other.invalid", data }));
  expect(worker.postMessage).not.toHaveBeenCalled();
  worker.onmessage(new MessageEvent("message", { data: "wrong type" }));
  worker.onmessage(new MessageEvent("message", { data }));
  expect(worker.postMessage.mock.calls).toEqual([[null], [null]]);
});

test.each([16000,22050,24000,44100,48000])("encodes mono speech at %i Hz in MPEG frames", async rate => {
  const bytes = new ArrayBuffer(44+rate);
  const view = new DataView(bytes);
  view.setUint32(0,0x52494646);
  view.setUint32(8,0x57415645);
  view.setUint16(20,1,true);
  view.setUint16(22,1,true);
  view.setUint32(24,rate,true);
  view.setUint16(34,16,true);
  view.setUint32(36,0x64617461);
  view.setUint32(40,rate,true);
  const output = pcmToMP3(bytes);
  expect(output.type).toBe("audio/mpeg");
  const encoded = new DataView(await output.arrayBuffer());
  expect(encoded.getUint16(0) & 0xffe0).toBe(0xffe0);
  expect(encoded.byteLength).toBeGreaterThan(1024);
  view.setUint16(22,2,true);
  expect(()=>pcmToMP3(bytes)).toThrow();
});
