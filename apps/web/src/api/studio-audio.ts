import type { StudioAudioInput, StudioAudioRecording, StudioAudioSummary } from "@cove/api-contract";
import { request } from "./client";

const path = "/api/studio/audio";

export function listRecordings(signal: AbortSignal) {
  return request<StudioAudioSummary[]>(path, { cache: "no-store", signal });
}

export function getRecording(id: string, signal: AbortSignal) {
  return request<StudioAudioRecording>(path + "/" + encodeURIComponent(id), { cache: "no-store", signal });
}

export function saveRecording(input: StudioAudioInput, signal: AbortSignal) {
  return request<StudioAudioSummary>(path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(input),
    signal,
  });
}

export function deleteRecording(id: string) {
  return request<void>(path + "/" + encodeURIComponent(id), { method: "DELETE" });
}
