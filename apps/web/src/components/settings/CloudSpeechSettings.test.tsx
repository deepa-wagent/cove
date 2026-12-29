// @vitest-environment jsdom
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, expect, test, vi } from "vitest";
import type { SpeechConfiguration } from "@cove/api-contract";
import { chooseOption, setupControlTests } from "@/test/control-helpers";
import { speechKey } from "@/api/queryKeys";
import * as api from "@/api/speech";
import { SpeechSettingsPanel } from "./SpeechSettingsPanel";

const playback = vi.hoisted(() => ({preview: vi.fn(), stop: vi.fn()}));
vi.mock("@/components/chat/LocalSpeech", () => ({useLocalSpeech: () => playback, SpeechPlaybackControls: () => null}));
vi.mock("@/api/hooks/useLocalModels", () => ({useLocalModels: () => ({})}));
vi.mock("@/api/speech", () => ({
  getSpeechConfiguration: vi.fn(), saveSpeechSettings: vi.fn(), loadSpeechVoices: vi.fn(), saveSpeechKey: vi.fn(), deleteSpeechKey: vi.fn(), diagnoseSpeechProvider: vi.fn(),
}));
setupControlTests();
afterEach(() => { cleanup(); vi.resetAllMocks(); });

function openSpeech(fishConfigured = true) {
  const config: SpeechConfiguration = {
    settings: {mode: "auto", english_model_id: "", chinese_model_id: "", model_id: "", profiles: {}, volume: .8, include_code: false, threads: 2},
    models: [],
    usage: {"fish-audio": {characters: 128, requests: 4, cache_hits: 2}, local: {characters: 64, requests: 1, cache_hits: 0}},
    providers: [
      {id:"elevenlabs", name:"ElevenLabs", configured:false, voice_required:true, models:["eleven_flash_v2_5","eleven_multilingual_v2","eleven_v3"], min_speed:.7, max_speed:1.2},
      {id:"anytospeech", name:"AnyToSpeech", configured:false, voice_required:true, models:["auto"], min_speed:.5, max_speed:2},
      {id:"fish-audio", name:"Fish Audio", configured:fishConfigured, voice_required:false, models:["s3-pro", "s3-pro-free", "s2.1-pro"], min_speed:.5, max_speed:2},
    ],
  };
  const cache = new QueryClient({defaultOptions:{queries:{staleTime:Infinity}}});
  cache.setQueryData(speechKey, config);
  vi.mocked(api.saveSpeechSettings).mockImplementation(async settings => ({...cache.getQueryData<SpeechConfiguration>(speechKey)!, settings}));
  render(<QueryClientProvider client={cache}><SpeechSettingsPanel onDiscover={vi.fn()} /></QueryClientProvider>);
  return cache;
}
const button = (name:string) => screen.getByRole<HTMLButtonElement>("button", {name});

test("testing a key does not change the default and previews only send an explicit cloud sample", async () => {
  const user = userEvent.setup();
  const cache = openSpeech();
  vi.mocked(api.saveSpeechKey).mockResolvedValue({voices:[{id:"voice-42", name:"Alex", language:"English", speaker:0}]});
  await user.click(button("ElevenLabs"));
  expect(button("Save speech settings").disabled).toBe(true);
  expect(api.loadSpeechVoices).not.toHaveBeenCalled();
  const key = screen.getByLabelText<HTMLInputElement>("ElevenLabs API key");
  expect(key.type).toBe("password");
  await user.type(key,"fixture-secret");
  await user.click(button("Test & save key"));
  await screen.findByText("ElevenLabs key saved");
  expect(api.saveSpeechKey).toHaveBeenCalledExactlyOnceWith("elevenlabs","fixture-secret");
  expect(JSON.stringify(cache.getQueryData(speechKey))).not.toContain("fixture-secret");
  expect(screen.getByText("Active · On this Mac")).toBeTruthy();
  expect(button("Preview with ElevenLabs").disabled).toBe(true);
  await user.click(screen.getByRole("combobox",{name:"Default voice"}));
  await user.click(await screen.findByRole("option",{name:/Alex/}));
  const field = screen.getByRole("textbox",{name:"Voice preview text"});
  await user.clear(field);
  await user.type(field,"A sample.");
  await user.click(button("Preview with ElevenLabs"));
  const profile = {model_id:"eleven_flash_v2_5", voice_id:"voice-42", speed:1};
  expect(playback.preview).toHaveBeenCalledExactlyOnceWith({text:"A sample.",provider:"elevenlabs",cloud_profile:profile,volume:.8});
  expect(api.saveSpeechSettings).not.toHaveBeenCalled();
  await user.click(button("Save speech settings"));
  await screen.findByText("Active · ElevenLabs");
  expect(api.saveSpeechSettings).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({provider:"elevenlabs", cloud_profiles:{elevenlabs:profile}}));
  await user.click(button("On this Mac"));
  await user.click(button("Save speech settings"));
  await screen.findByText("Active · On this Mac");
  expect(cache.getQueryData<SpeechConfiguration>(speechKey)?.settings.cloud_profiles?.elevenlabs).toEqual(profile);
});

test("provider changes clear unsaved keys and manual language choices use the saved key", async () => {
  const user = userEvent.setup();
  openSpeech();
  await user.click(button("AnyToSpeech"));
  await user.type(screen.getByLabelText("AnyToSpeech Integration key"), "do-not-copy");
  await user.click(button("ElevenLabs"));
  expect(screen.getByLabelText<HTMLInputElement>("ElevenLabs API key").value).toBe("");
  await user.click(button("Fish Audio"));
  await user.click(button("Voices by language"));
  await user.type(screen.getByLabelText("Chinese ID"), "voice-zh");
  await user.click(button("Preview with Fish Audio"));
  expect(playback.preview).toHaveBeenCalledWith(expect.objectContaining({
    provider:"fish-audio",cloud_profile:{model_id:"s3-pro",speed:1,voice_id:"",language_voices:{zh:"voice-zh"}},
  }));
  await user.click(button("Discard changes"));
  expect(button("On this Mac").getAttribute("aria-pressed")).toBe("true");
  expect(api.saveSpeechKey).not.toHaveBeenCalled();
  expect(api.saveSpeechSettings).not.toHaveBeenCalled();
});

test("a failed replacement leaves the existing key active and removal requires confirmation", async () => {
  const user = userEvent.setup();
  openSpeech();
  vi.mocked(api.saveSpeechKey).mockRejectedValue(new Error("Check the speech key."));
  await user.click(button("Fish Audio"));
  await user.click(button("Replace key"));
  await user.type(screen.getByLabelText("Fish Audio API key"),"invalid");
  await user.click(button("Test & save key"));
  expect((await screen.findByRole("alert")).textContent).toContain("Check the speech key.");
  await user.click(button("Cancel"));
  await user.click(button("Remove Fish Audio key"));
  expect(api.deleteSpeechKey).not.toHaveBeenCalled();
  await user.click(button("Remove key"));
  await waitFor(() => expect(api.deleteSpeechKey).toHaveBeenCalledExactlyOnceWith("fish-audio"));
  await screen.findByText("Connect Fish Audio");
  expect(button("Save speech settings").disabled).toBe(true);
});

test("removing the default key shows a recovery path without silently switching providers", async () => {
  const user = userEvent.setup();
  const cache = openSpeech();
  await user.click(button("Fish Audio"));
  expect(button("Save speech settings").disabled).toBe(false);
  await user.click(button("Save speech settings"));
  await screen.findByText("Active · Fish Audio");
  await user.click(button("Remove Fish Audio key"));
  await user.click(button("Remove key"));
  await screen.findByText("Key required · Fish Audio");
  expect(cache.getQueryData<SpeechConfiguration>(speechKey)?.settings.provider).toBe("fish-audio");
  expect(screen.getByRole("link", {name:"Get API key"}).getAttribute("href")).toBe("https://fish.audio/app/developers/api-keys/");
  await user.click(button("On this Mac"));
  await user.click(button("Save speech settings"));
  await screen.findByText("Active · On this Mac");
});

test("ElevenLabs keeps unsaved voice tuning through connection and saves the previewed settings", async () => {
  const user = userEvent.setup();
  const cache = openSpeech();
  await user.click(button("ElevenLabs"));
  await user.type(screen.getByLabelText("Default voice ID"), "my-voice");
  await chooseOption(user, screen.getByRole("combobox", {name:"Speech model"}), "Multilingual v2");
  await user.click(screen.getByRole("checkbox", {name:"Customize voice settings"}));
  screen.getByRole("slider", {name:"Stability"}).focus();
  await user.keyboard("{Home}");
  await user.click(screen.getByRole("checkbox", {name:"Speaker boost"}));
  screen.getByRole("slider", {name:"Reading speed"}).focus();
  await user.keyboard("{End}");
  expect(button("Save speech settings").disabled).toBe(true);
  expect(api.loadSpeechVoices).not.toHaveBeenCalled();
  expect(screen.queryByText("Preview with ElevenLabs")).toBeNull();
  vi.mocked(api.saveSpeechKey).mockResolvedValue({voices:[]});
  await user.type(screen.getByLabelText("ElevenLabs API key"), "fixture");
  await user.click(button("Test & save key"));
  await screen.findByText("ElevenLabs key saved");
  await user.click(button("Preview with ElevenLabs"));
  const profile = {model_id:"eleven_multilingual_v2", voice_id:"my-voice", speed:1.2,
    elevenlabs:{stability:0, similarity_boost:.75, style:0, use_speaker_boost:false}};
  expect(playback.preview).toHaveBeenCalledWith(expect.objectContaining({cloud_profile:profile}));
  await user.click(button("Save speech settings"));
  await screen.findByText("Active · ElevenLabs");
  expect(cache.getQueryData<SpeechConfiguration>(speechKey)?.settings.cloud_profiles?.elevenlabs).toEqual(profile);
  await chooseOption(user, screen.getByRole("combobox", {name:"Speech model"}), "Eleven v3");
  expect(screen.queryByRole("checkbox", {name:"Customize voice settings"})).toBeNull();
  await user.click(button("Preview with ElevenLabs"));
  expect(playback.preview).toHaveBeenLastCalledWith(expect.objectContaining({
    cloud_profile:{model_id:"eleven_v3",voice_id:"my-voice",speed:1.2},
  }));
});

test("AnyToSpeech keeps manual voice IDs and local playback speed across a failed key check", async () => {
  const user = userEvent.setup();
  const cache = openSpeech();
  await user.click(button("AnyToSpeech"));
  expect(screen.getByRole<HTMLButtonElement>("combobox", {name:"Speech model"}).disabled).toBe(true);
  await user.type(screen.getByLabelText("Default voice ID"), "Kore");
  await user.click(button("Voices by language"));
  await user.type(screen.getByLabelText("Chinese ID"), "Jing");
  screen.getByRole("slider", {name:"Playback speed"}).focus();
  await user.keyboard("{End}");
  expect(button("Save speech settings").disabled).toBe(true);
  expect(api.loadSpeechVoices).not.toHaveBeenCalled();
  vi.mocked(api.saveSpeechKey).mockRejectedValueOnce(new Error("Check the key.")).mockResolvedValue({voices:[]});
  await user.type(screen.getByLabelText("AnyToSpeech Integration key"), "fixture");
  await user.click(button("Test & save key"));
  await screen.findByText("Check the key.");
  await user.click(button("Test & save key"));
  await screen.findByText("AnyToSpeech key saved");
  await user.click(button("Preview with AnyToSpeech"));
  const profile = {model_id:"auto",voice_id:"Kore",speed:2,language_voices:{zh:"Jing"}};
  expect(playback.preview).toHaveBeenCalledWith(expect.objectContaining({provider:"anytospeech", cloud_profile:profile}));
  await user.click(button("Save speech settings"));
  await screen.findByText("Active · AnyToSpeech");
  expect(cache.getQueryData<SpeechConfiguration>(speechKey)?.settings.cloud_profiles?.anytospeech).toEqual(profile);
});

test("Fish Audio allows setup before connecting and preserves the draft across a failed key check", async () => {
  const user = userEvent.setup();
  const cache = openSpeech(false);
  await user.click(button("Fish Audio"));
  const id = screen.getByRole<HTMLInputElement>("textbox", {name:"Voice model ID"});
  await user.type(id, "voice-42");
  await chooseOption(user, screen.getByRole("combobox", {name:"Speech model"}), "S2.1 Pro");
  await chooseOption(user, screen.getByRole("combobox", {name:"Latency"}), "Low · Fastest");
  screen.getByRole("slider", {name:"Reading speed"}).focus();
  await user.keyboard("{End}");
  expect(button("Save speech settings").disabled).toBe(true);
  expect(api.loadSpeechVoices).not.toHaveBeenCalled();
  vi.mocked(api.saveSpeechKey).mockRejectedValueOnce(new Error("Check the system proxy.")).mockResolvedValue({voices:[]});
  await user.type(screen.getByLabelText("Fish Audio API key"), "fixture-key");
  await user.click(button("Test & save key"));
  await screen.findByText("Check the system proxy.");
  expect(id.value).toBe("voice-42");
  await user.click(button("Test & save key"));
  await screen.findByText("Fish Audio key saved");
  await user.click(button("Preview with Fish Audio"));
  const profile = {model_id:"s2.1-pro", voice_id:"voice-42", speed:2, latency:"low"};
  expect(playback.preview).toHaveBeenCalledWith(expect.objectContaining({provider:"fish-audio", cloud_profile:profile}));
  await user.click(button("Save speech settings"));
  await screen.findByText("Active · Fish Audio");
  expect(cache.getQueryData<SpeechConfiguration>(speechKey)?.settings.cloud_profiles?.["fish-audio"]).toEqual(profile);
});

test("Fish voice browsing fills an editable reference ID and free speech uses supported settings", async () => {
  const user = userEvent.setup();
  openSpeech();
  vi.mocked(api.loadSpeechVoices).mockResolvedValue({voices:[{id:"voice-1",name:"Sam",language:"en",speaker:0}]});
  await user.click(button("Fish Audio"));
  await user.click(button("Test & load voices"));
  await chooseOption(user, await screen.findByRole("combobox",{name:"Voice library"}), "Sam · en");
  const id = screen.getByRole<HTMLInputElement>("textbox", {name:"Voice model ID"});
  expect(id.value).toBe("voice-1");
  await user.clear(id);
  await user.type(id,"private-id");
  await chooseOption(user, screen.getByRole("combobox",{name:"Latency"}), "Low · Fastest");
  screen.getByRole("slider", {name:"Reading speed"}).focus();
  await user.keyboard("{Home}");
  await chooseOption(user, screen.getByRole("combobox",{name:"Speech model"}), "S3 Pro Free");
  expect(screen.queryByRole("slider", {name:"Reading speed"})).toBeNull();
  await user.click(button("Preview with Fish Audio"));
  expect(playback.preview).toHaveBeenCalledWith(expect.objectContaining({
    cloud_profile:{model_id:"s3-pro-free",voice_id:"private-id",speed:1,latency:"balanced"},
  }));
});

test("answer confirmations are opt-out for each cloud provider and can be restored", async () => {
  const user = userEvent.setup();
  const cache = openSpeech();
  const ask = () => screen.getByRole("checkbox", {name:"Ask before sending answers to Fish Audio"});
  await user.click(button("Fish Audio"));
  expect(ask().getAttribute("aria-checked")).toBe("true");
  await user.click(ask());
  await user.click(button("Save speech settings"));
  await screen.findByText("Active · Fish Audio");
  const profile = () => cache.getQueryData<SpeechConfiguration>(speechKey)?.settings.cloud_profiles?.["fish-audio"];
  expect(profile()?.skip_answer_confirmation).toBe(true);
  await user.click(ask());
  await user.click(button("Save speech settings"));
  await waitFor(() => expect(profile()?.skip_answer_confirmation).toBeUndefined());
  expect(ask().getAttribute("aria-checked")).toBe("true");
});

test("Fish Audio extracts only the model ID and blocks invalid or sensitive input for all voice fields", async () => {
  const user = userEvent.setup();
  const cache = openSpeech();
  await user.click(button("Fish Audio"));
  const voice = screen.getByRole<HTMLInputElement>("textbox", {name: "Voice model ID"});
  await user.click(voice);
  await user.paste("https://fish.audio/en/m/reference-123/?share=discard#voice");
  expect(voice.value).toBe("reference-123");
  for (const value of ["https://fish.audio.example/m/private/", "bad.voice", "sk-fish-fixture", "ek-fish-fixture", "a".repeat(129)]) {
    await user.clear(voice);
    await user.paste(value);
    expect(voice.getAttribute("aria-invalid")).toBe("true");
    expect(voice.value).not.toContain("fixture");
    expect(button("Save speech settings").disabled).toBe(true);
    expect(button("Preview with Fish Audio").disabled).toBe(true);
    expect(screen.getByRole("alert").textContent).toContain("valid Fish Audio");
  }
  await user.clear(voice);
  await user.paste("https://fish.audio/m/reference-123/?share=discard");
  await user.click(button("Voices by language"));
  const english = screen.getByLabelText<HTMLInputElement>("English ID");
  await user.type(english, "bad/");
  expect(button("Save speech settings").disabled).toBe(true);
  expect(button("Preview with Fish Audio").disabled).toBe(true);
  await user.clear(english);
  await user.paste("https://fish.audio/zh-CN/m/english_42/");
  expect(english.value).toBe("english_42");
  expect(api.saveSpeechSettings).not.toHaveBeenCalled();
  expect(playback.preview).not.toHaveBeenCalled();
  await user.click(button("Save speech settings"));
  await screen.findByText("Active · Fish Audio");
  const saved = cache.getQueryData<SpeechConfiguration>(speechKey)!.settings;
  expect(saved.cloud_profiles?.["fish-audio"]).toMatchObject({voice_id: "reference-123", language_voices: {en: "english_42"}});
  expect(JSON.stringify(saved)).not.toMatch(/https|share|fixture/);
});

test("automatic cloud reading needs its own approval for each mode and destination", async () => {
  const user = userEvent.setup();
  const cache = openSpeech();
  const reading = () => screen.getByRole("combobox", {name: "Read new answers automatically"});
  const approve = () => screen.getByRole("checkbox", {name: "Allow automatic reading with Fish Audio"});
  await chooseOption(user, reading(), "After each answer finishes");
  await user.click(screen.getByRole("checkbox", {name: "Continue reading across chats"}));
  await user.click(button("Fish Audio"));
  expect(reading().textContent).toContain("Off");
  await user.click(screen.getByRole("checkbox", {name:"Ask before sending answers to Fish Audio"}));
  await chooseOption(user, reading(), "After each answer finishes");
  expect(button("Save speech settings").disabled).toBe(true);
  await user.click(approve());
  await chooseOption(user, reading(), "While the answer streams");
  expect(approve().getAttribute("aria-checked")).toBe("false");
  expect(button("Save speech settings").disabled).toBe(true);
  await user.click(approve());
  await user.click(button("Save speech settings"));
  await screen.findByText("Active · Fish Audio");
  const saved = () => cache.getQueryData<SpeechConfiguration>(speechKey)!.settings;
  expect(saved()).toMatchObject({auto_read: "streaming", continue_across_chats: true,
    cloud_profiles: {"fish-audio": {auto_read_approved: true, skip_answer_confirmation: true}}});
  await chooseOption(user, reading(), "Off");
  await user.click(button("Save speech settings"));
  await waitFor(() => expect(saved().auto_read).toBe("off"));
  expect(saved().cloud_profiles?.["fish-audio"]?.auto_read_approved).toBeUndefined();
  expect(saved().cloud_profiles?.["fish-audio"]?.skip_answer_confirmation).toBe(true);
});

test("key changes revoke approvals in the cache, baseline and unsaved draft without losing voice edits", async () => {
  const user = userEvent.setup();
  const cache = openSpeech();
  const ask = () => screen.getByRole("checkbox", {name: "Ask before sending answers to Fish Audio"});
  const voice = () => screen.getByRole<HTMLInputElement>("textbox", {name: "Voice model ID"});
  const reading = () => screen.getByRole("combobox", {name: "Read new answers automatically"});
  await user.click(button("Fish Audio"));
  await user.click(ask());
  await chooseOption(user, reading(), "After each answer finishes");
  await user.click(screen.getByRole("checkbox", {name: "Allow automatic reading with Fish Audio"}));
  await user.click(button("Save speech settings"));
  await screen.findByText("Active · Fish Audio");
  const old = cache.getQueryData<SpeechConfiguration>(speechKey)!;
  const current: SpeechConfiguration = {...old, settings: {...old.settings,
    approval_revisions: {"fish-audio": "updated"}, auto_read: "off",
    cloud_profiles: {"fish-audio": {model_id: "s3-pro", voice_id: "", speed: 1}},
  }};
  vi.mocked(api.getSpeechConfiguration).mockResolvedValue(current);
  vi.mocked(api.saveSpeechKey).mockResolvedValue({voices: []});
  playback.stop.mockClear();
  await user.type(voice(), "work-draft");
  await user.click(button("Replace key"));
  await user.type(screen.getByLabelText("Fish Audio API key"), "replacement-fixture");
  await user.click(button("Test & save key"));
  await screen.findByText(/Key verified/);
  expect(playback.stop).toHaveBeenCalledOnce();
  expect(ask().getAttribute("aria-checked")).toBe("true");
  expect(reading().textContent).toContain("Off");
  expect(voice().value).toBe("work-draft");
  expect(cache.getQueryData<SpeechConfiguration>(speechKey)?.settings).toEqual(current.settings);
  await user.click(button("Save speech settings"));
  expect(vi.mocked(api.saveSpeechSettings).mock.lastCall?.[0]).toMatchObject({
    approval_revisions: {"fish-audio": "updated"}, auto_read: "off",
    cloud_profiles: {"fish-audio": {model_id: "s3-pro", voice_id: "work-draft", speed: 1}},
  });
  await user.click(ask());
  await user.click(button("Discard changes"));
  expect(ask().getAttribute("aria-checked")).toBe("true");
  expect(reading().textContent).toContain("Off");
});

test("presets copy voice settings without approvals, preview independently and support favorites, search and recents", async () => {
  const user = userEvent.setup();
  const cache = openSpeech();
  await user.click(button("Fish Audio"));
  await user.click(screen.getByRole("checkbox", {name: "Ask before sending answers to Fish Audio"}));
  await chooseOption(user, screen.getByRole("combobox", {name: "Read new answers automatically"}), "While the answer streams");
  await user.click(screen.getByRole("checkbox", {name: "Allow automatic reading with Fish Audio"}));
  const field = screen.getByLabelText<HTMLInputElement>("Voice model ID");
  await user.type(field, "voice-1");
  await user.click(screen.getByRole("button", {name: /Voice library/}));
  const name = screen.getByLabelText("Preset name");
  await user.type(name, "Narrator");
  await user.click(button("Add preset"));
  await user.click(button("Favorite Narrator"));
  await user.clear(field);
  await user.type(field, "voice-2");
  await user.type(name, "Guide");
  await user.click(button("Add preset"));
  await user.click(button("Favorites"));
  expect(screen.queryByText("Guide")).toBeNull();
  await user.click(button("Preview Narrator · Fish Audio"));
  expect(playback.preview).toHaveBeenCalledWith(expect.objectContaining({
    provider: "fish-audio", cloud_profile: {model_id: "s3-pro", voice_id: "voice-1", speed: 1},
  }));
  expect(field.value).toBe("voice-2");
  await user.click(button("Recent"));
  expect(screen.getByText("Narrator")).toBeTruthy();
  expect(screen.queryByText("Guide")).toBeNull();
  await user.click(button("All"));
  const search = screen.getByRole("searchbox", {name: "Search voice presets"});
  await user.type(search, "voice-2");
  expect(screen.getByText("Guide")).toBeTruthy();
  expect(screen.queryByText("Narrator")).toBeNull();
  await user.click(button("Remove Guide"));
  await user.clear(search);
  await user.click(button("Use Narrator"));
  expect(field.value).toBe("voice-1");
  expect(api.saveSpeechSettings).not.toHaveBeenCalled();
  await user.click(button("Save speech settings"));
  await screen.findByText("Active · Fish Audio");
  const saved = cache.getQueryData<SpeechConfiguration>(speechKey)!.settings;
  expect(saved.presets).toEqual([{
    id: expect.any(String), name: "Narrator", favorite: true, provider: "fish-audio", model_id: "s3-pro",
    cloud_profile: {model_id: "s3-pro", voice_id: "voice-1", speed: 1},
  }]);
  expect(saved.cloud_profiles?.["fish-audio"]).toMatchObject({skip_answer_confirmation: true, auto_read_approved: true});
});

test("connection checks show the measured route, permissions and failures without synthesizing or loading voices", async () => {
  const user = userEvent.setup();
  openSpeech();
  await user.click(button("Fish Audio"));
  expect(api.diagnoseSpeechProvider).not.toHaveBeenCalled();
  vi.mocked(api.diagnoseSpeechProvider)
    .mockResolvedValueOnce({latency_ms: 151, route: "System proxy", access: "Synthesis allowed."})
    .mockResolvedValueOnce({latency_ms: 313, route: "Not connected", access: "Not verified", error: "Check your system proxy."});
  await user.click(button("Check connection"));
  await screen.findByText("151 ms");
  expect(api.diagnoseSpeechProvider).toHaveBeenCalledExactlyOnceWith("fish-audio");
  expect(screen.getByText("System proxy")).toBeTruthy();
  expect(screen.getByText("Synthesis allowed.")).toBeTruthy();
  await user.click(button("Check connection"));
  const alert = await screen.findByRole("alert");
  expect(alert.textContent).toContain("Check your system proxy.");
  expect(alert.textContent).toContain("Not verified");
  expect(screen.queryByText("151 ms")).toBeNull();
  expect(api.loadSpeechVoices).not.toHaveBeenCalled();
  expect(playback.preview).not.toHaveBeenCalled();
  await user.click(button("Speech usage"));
  const table = screen.getByRole("table", {name: "Speech usage by provider"});
  expect(within(table).getByRole("row", {name: "Fish Audio 128 4 2"})).toBeTruthy();
  expect(within(table).getByRole("row", {name: "On this Mac 64 1 0"})).toBeTruthy();
});
