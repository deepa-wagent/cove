import { Mp3Encoder } from "@breezystack/lamejs";

// The service normalizes exports to a 44-byte WAVE header and mono PCM16.
export function pcmToMP3(bytes: ArrayBuffer): Blob {
  const view = new DataView(bytes);
  if (bytes.byteLength <= 44 || bytes.byteLength > 32 * 1024 * 1024 || bytes.byteLength % 2 ||
      view.getUint32(0) !== 0x52494646 || view.getUint32(8) !== 0x57415645 ||
      view.getUint16(20, true) !== 1 || view.getUint16(22, true) !== 1 ||
      view.getUint16(34, true) !== 16 || view.getUint32(36) !== 0x64617461 ||
      view.getUint32(40, true) !== bytes.byteLength - 44) {
    throw new Error("Invalid speech export.");
  }
  const rate = view.getUint32(24, true);
  if (rate < 16000 || rate > 48000) throw new Error("Unsupported sample rate.");
  const encoder = new Mp3Encoder(1, rate, 96);
  const samples = new Int16Array(bytes, 44);
  const parts: Uint8Array<ArrayBuffer>[] = [];
  for (let offset=0; offset<samples.length; offset+=1152) {
    const buffer = encoder.encodeBuffer(samples.subarray(offset,offset+1152));
    if (buffer.length) parts.push(new Uint8Array(buffer));
  }
  parts.push(new Uint8Array(encoder.flush()));
  return new Blob(parts, {type:"audio/mpeg"});
}
