import type { DebateSpeechInput, SpeechConfiguration, SpeechJob, SpeechPreview, SpeechSettings, SpeechProviderId, SpeechModel } from "@cove/api-contract";
import { fetchLocalService, LocalServiceError, request } from "./client";
import type { AnswerSpeechOptions, SpeechDiagnostic, SpeechFormat } from "@cove/api-contract";

const json = (value: unknown, method = "POST"): RequestInit => ({method, headers:{"Content-Type":"application/json"}, body:JSON.stringify(value)});
export const getSpeechConfiguration = (signal?: AbortSignal) => request<SpeechConfiguration>("/api/speech/settings",{signal});
export const saveSpeechSettings = (settings: SpeechSettings) => request<SpeechConfiguration>("/api/speech/settings",json(settings,"PUT"));
export const readAnswer = (
  conversation_id: string, message_id: string, selection?: string, provider?: SpeechProviderId, remember = false, options?: AnswerSpeechOptions,
) => request<SpeechJob>("/api/speech", json({
  ...options, conversation_id, message_id, ...(selection ? {selection} : {}), ...(provider ? {provider} : {}),
  ...(provider && remember ? {remember_provider: true} : {}),
}));
export const readDebateTurn = (input: DebateSpeechInput) => request<SpeechJob>("/api/speech/debate",json(input));
export const previewSpeech = (input: SpeechPreview) => request<SpeechJob>("/api/speech/preview",json(input));
export const getSpeechJob = (id: string,signal?: AbortSignal) => request<SpeechJob>(`/api/speech/${encodeURIComponent(id)}`,{signal});
export const stopSpeech = (id: string) => request<void>(`/api/speech/${encodeURIComponent(id)}`,{method:"DELETE",keepalive:true});
export async function speechAudio(id: string,index?: number,signal?: AbortSignal,format: SpeechFormat = "wav") {
  const path = `/api/speech/${encodeURIComponent(id)}/${index===undefined?"audio":`chunks/${index}`}`;
  const response = await fetchLocalService(index === undefined && format === "m4a" ? path+"?format=m4a" : path,{signal});
  if(!response.ok)throw new LocalServiceError(await response.json());
  const blob = await response.blob();
  if (index === undefined && format === "mp3") {
    const { encodeMP3 } = await import("./speech-mp3");
    return encodeMP3(blob, signal);
  }
  return blob;
}

export type SpeechVoice = SpeechModel["voices"][number];
export async function encodeSpeechM4A(wave: Blob, signal?: AbortSignal): Promise<Blob> {
  const result = await fetchLocalService("/api/speech/encode-m4a", {
    method:"POST", headers:{"Content-Type":"audio/wav"}, body:wave, signal,
  });
  if (!result.ok) throw new LocalServiceError(await result.json());
  return result.blob();
}
const providerPath = (id: SpeechProviderId) => `/api/speech/providers/${encodeURIComponent(id)}`;
export const diagnoseSpeechProvider = (id: SpeechProviderId) =>
  request<SpeechDiagnostic>(`${providerPath(id)}/diagnostics`, json({}));
export const loadSpeechVoices = (id: SpeechProviderId) =>
  request<{voices: SpeechVoice[]}>(`${providerPath(id)}/voices`, json({}));
export const saveSpeechKey = (id: SpeechProviderId, api_key: string) =>
  request<{voices: SpeechVoice[]}>(`${providerPath(id)}/key`, json({api_key}, "PUT"));
export const deleteSpeechKey = (id: SpeechProviderId) =>
  request<void>(`${providerPath(id)}/key`, {method: "DELETE"});
