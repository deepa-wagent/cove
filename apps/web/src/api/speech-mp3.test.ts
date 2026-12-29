// @vitest-environment node
import { expect, test } from "vitest";
import { pcmToMP3 } from "./speech-mp3-encoder";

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
