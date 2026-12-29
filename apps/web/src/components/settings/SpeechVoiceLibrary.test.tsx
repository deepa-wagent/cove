// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import type { SpeechSettings } from "@cove/api-contract";
import { chooseOption, setupControlTests } from "@/test/control-helpers";
import { Button } from "@/components/ui/button";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { SpeechPresetPicker } from "./SpeechVoiceLibrary";
import { parseSpeechVoice } from "./speech-voice-id";

setupControlTests();
afterEach(cleanup);

test("the shared picker only offers matching presets and defaults safely after a destination change", async () => {
  const user = userEvent.setup();
  const onChange = vi.fn();
  const settings: SpeechSettings = {
    mode: "auto", model_id: "", english_model_id: "", chinese_model_id: "", profiles: {}, volume: .9, include_code: false, threads: 2,
    presets: [
      {id: "local", name: "Local reader", model_id: "pocket", profile: {voice_id: "bill", speed: 1, noise_scale: .5, temperature: .3}},
      {id: "cloud", name: "Cloud reader", model_id: "s3-pro", provider: "fish-audio", cloud_profile: {voice_id: "reference", model_id: "s3-pro", speed: 1}},
    ],
  };
  const picker = (value: string, provider?: SpeechSettings["provider"]) =>
    <SpeechPresetPicker label="Voice for chair" settings={{...settings, provider}} value={value} onChange={onChange} />;
  const view = render(picker(""));
  const field = () => screen.getByRole("combobox", {name: "Voice for chair"});
  await user.click(field());
  expect(screen.queryByRole("option", {name: "Cloud reader"})).toBeNull();
  await user.click(screen.getByRole("option", {name: "Local reader"}));
  expect(onChange).toHaveBeenCalledWith("local");
  view.rerender(picker("local", "fish-audio"));
  expect(field().textContent).toContain("Default voice");
  await chooseOption(user, field(), "Cloud reader");
  expect(onChange).toHaveBeenLastCalledWith("cloud");
  view.rerender(picker("cloud", "elevenlabs"));
  expect(field().textContent).toContain("Default voice");
  expect(field().hasAttribute("disabled")).toBe(true);
});

test("voice IDs follow provider limits and reject keys, malformed paths and untrusted URLs", () => {
  expect(parseSpeechVoice("fish-audio", "https://fish.audio/m/voice-1/")).toBe("voice-1");
  expect(parseSpeechVoice("fish-audio", "https://www.fish.audio/ja/m/voice-2?share=1")).toBe("voice-2");
  for (const input of ["https://fish.audio@untrusted.test/m/voice", "https://fish.audio/m/bad/path", "https://fish.audio/m/sk-fish-fixture", "https://fish.audio/app/developers/api-keys/"]) {
    expect(parseSpeechVoice("fish-audio", input)).toBeUndefined();
  }
  for (const provider of ["fish-audio", "elevenlabs", "anytospeech"] as const) {
    for (const input of ["sk_fixture", "sk-fish-fixture", "ek-fish-fixture", "Bearer fixture", "voice/id"]) {
      expect(parseSpeechVoice(provider, input)).toBeUndefined();
    }
  }
  expect(parseSpeechVoice("elevenlabs", "https://fish.audio/m/id")).toBeUndefined();
  expect(parseSpeechVoice("anytospeech", "Test voice:1")).toBe("Test voice:1");
  expect(parseSpeechVoice("anytospeech", "\u4e2d".repeat(54))).toBeUndefined();
});

test("long preset lists can be searched by voice ID in a playback popover", async () => {
  const user = userEvent.setup();
  const onChange = vi.fn();
  const settings: SpeechSettings = {
    mode: "auto", model_id: "", english_model_id: "", chinese_model_id: "", profiles: {}, volume: .9, include_code: false, threads: 2,
    presets: Array.from({length: 12}, (_, i) => ({id: `preset${i}`, name: `Reader ${i}`, model_id: "kokoro",
      profile: {voice_id: `speaker-${i}`, speed: 1, noise_scale: .5, temperature: .3}})),
  };
  render(<Popover>
    <PopoverTrigger asChild><Button>Choose voice</Button></PopoverTrigger>
    <PopoverContent><SpeechPresetPicker label="Seat voice" settings={settings} value="" onChange={onChange} /></PopoverContent>
  </Popover>);
  await user.click(screen.getByRole("button", {name: "Choose voice"}));
  const field = await screen.findByRole("combobox", {name: "Seat voice"});
  await user.click(field);
  await user.clear(field);
  await user.type(field, "speaker-10");
  await user.click(await screen.findByRole("option", {name: "Reader 10"}));
  expect(onChange).toHaveBeenCalledWith("preset10");
  expect(screen.getByRole("combobox", {name: "Seat voice"})).toBeTruthy();
});
