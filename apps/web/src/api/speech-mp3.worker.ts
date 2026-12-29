import { pcmToMP3 } from "./speech-mp3-encoder";

self.onmessage = ({data}: MessageEvent<ArrayBuffer>) => {
  try {
    self.postMessage(pcmToMP3(data));
  } catch {
    self.postMessage(null);
  }
};
