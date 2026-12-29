import { pcmToMP3 } from "./speech-mp3-encoder";

// Dedicated worker messages travel over a private port with an empty origin.
// Never register a window message listener, even if this module is imported there.
if (typeof window === "undefined" && "importScripts" in self) {
  self.onmessage = (event: MessageEvent<unknown>) => {
    if (event.origin !== "" && event.origin !== self.location.origin) return;
    if (event.source !== null || !(event.data instanceof ArrayBuffer)) {
      self.postMessage(null);
      return;
    }
    try {
      self.postMessage(pcmToMP3(event.data));
    } catch {
      self.postMessage(null);
    }
  };
}
