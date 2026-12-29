import type { SpeechProviderId } from "@cove/api-contract";

export const looksLikeSpeechKey = (input: string) => /^(?:sk[-_]|ek-fish-|bearer )/i.test(input.trimStart());

// Accept a copied Fish Audio model page without storing or requesting its URL.
export function parseSpeechVoice(provider: SpeechProviderId, input: string): string | undefined {
  let value = input.trim();
  if (provider === "fish-audio" && /^https:\/\//i.test(value)) {
    try {
      const url = new URL(value);
      if (!["fish.audio", "www.fish.audio"].includes(url.host) || url.username || url.password) return;
      const page = /^\/(?:[a-z]{2}(?:-[a-z]{2})?\/)?(?:app\/)?(?:m|models?|voices?)\/([a-z0-9_-]+)\/?$/i.exec(url.pathname);
      if (!page) return;
      value = page[1];
    } catch {
      return;
    }
  }
  if (!value) return "";
  if (looksLikeSpeechKey(value)) return;
  if (provider === "anytospeech") {
    if (new TextEncoder().encode(value).length > 160 || value === "." || value === ".." || /[\\/?#%\p{Cc}]/u.test(value)) return;
    return value;
  }
  if (/^[a-zA-Z0-9_-]{1,128}$/.test(value)) return value;
}
