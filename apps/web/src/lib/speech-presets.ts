import { useSyncExternalStore } from "react";
import type { SpeechPreset, SpeechSettings } from "@cove/api-contract";

// Only preset IDs are retained, and only for the lifetime of this window.
let recent: string[] = [];
const listeners = new Set<() => void>();

export function rememberSpeechPreset(id?: string) {
  if (!id || recent[0] === id) return;
  recent = [id, ...recent.filter(value => value !== id)].slice(0, 12);
  for (const notify of listeners) notify();
}

function subscribe(notify: () => void) {
  listeners.add(notify);
  return () => { listeners.delete(notify); };
}

export function useRecentSpeechPresets() {
  return useSyncExternalStore(subscribe, () => recent);
}

export function speechPresetsForDestination(settings: SpeechSettings) {
  return settings.presets?.filter(item => (item.provider || "") === (settings.provider || "")) ?? [];
}

// A preset contains voice choices only. Applying one preserves the destination's
// current consent, and sharing one between readers cannot grant consent.
export function presetVoice(settings: SpeechSettings, modelId?: string): Pick<SpeechPreset, "provider" | "model_id" | "cloud_profile" | "profile"> | undefined {
  const provider = settings.provider;
  if (provider) {
    const voice = settings.cloud_profiles?.[provider];
    if (!voice) return;
    const {skip_answer_confirmation, auto_read_approved, ...cloud_profile} = voice;
    return {provider, model_id: voice.model_id, cloud_profile};
  }
  if (modelId && settings.profiles[modelId]) return {model_id: modelId, profile: settings.profiles[modelId]};
}
