import { applicationMessages, loadApplicationMessages, resolveLanguage } from "@/messages";
import { afterEach, expect, test, vi } from "vitest";

afterEach(() => vi.unstubAllGlobals());

test.each([
  ["en", "Settings", "selected context", "Provider"],
  ["zh", "\u8bbe\u7f6e", "\u6240\u9009\u4e0a\u4e0b\u6587", "\u670d\u52a1\u5546"],
  ["ja", "\u8a2d\u5b9a", "\u9078\u629e\u3057\u305f\u30b3\u30f3\u30c6\u30ad\u30b9\u30c8", "\u30d7\u30ed\u30d0\u30a4\u30c0\u30fc"],
] as const)("keeps the pre-submit disclosure in %s", async (locale, settings, context, provider) => {
  const copy = await loadApplicationMessages(locale);
  expect(applicationMessages(locale)).toBe(copy);
  expect(copy.settings).toBe(settings);
  expect(copy.composerFoot).toContain(context);
  expect(copy.composerFoot).toContain(provider);
});

test.each([
  ["zh-Hans-CN", "zh"], ["ja-JP", "ja"], ["en-US", "en"], ["fr-FR", "en"],
] as const)("resolves the system language for %s without overriding explicit choices", async (language, locale) => {
  vi.stubGlobal("navigator", { language });
  expect(resolveLanguage("system")).toBe(locale);
  const selected = await loadApplicationMessages(locale);
  expect(applicationMessages("system")).toBe(selected);
  expect(applicationMessages("en").settings).toBe("Settings");
});
