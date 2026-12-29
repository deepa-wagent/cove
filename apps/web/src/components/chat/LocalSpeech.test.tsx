// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { LocalSpeechProvider, ReadAloudButton, useLocalSpeech, type SpeechControl } from "./LocalSpeech";
import { LocalServiceError } from "@/api/client";
import * as api from "@/api/speech";
import type { SpeechJob, SpeechSettings } from "@cove/api-contract";
import { speechRanges, useSpeechHighlight } from "./SpeechHighlight";
import { useRef } from "react";
vi.mock("@/api/speech",()=>({getSpeechConfiguration:vi.fn(),readAnswer:vi.fn(),previewSpeech:vi.fn(),getSpeechJob:vi.fn(),stopSpeech:vi.fn(),speechAudio:vi.fn()}));
const job:SpeechJob={id:"fixture",state:"completed",model_id:"kokoro-en",model_name:"Kokoro English",voice_name:"Heart",language:"en",ready_chunks:1,total_chunks:1,characters:20,playback_rate:1,volume:.9};
const players:FakeAudio[]=[];
class FakeAudio {
 currentTime=0;ontimeupdate:(()=>void)|null=null;
 volume=1;playbackRate=1;defaultPlaybackRate=1;private source="";get src(){return this.source;}set src(value:string){this.source=value;this.playbackRate=this.defaultPlaybackRate;}onended:(()=>void)|null=null;onerror:(()=>void)|null=null;
 play=vi.fn().mockResolvedValue(undefined);pause=vi.fn();load=vi.fn();removeAttribute=vi.fn();
 constructor(){players.push(this);}
}
beforeEach(()=>{vi.clearAllMocks();players.length=0;vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });vi.stubGlobal("Audio",FakeAudio);vi.stubGlobal("URL",class extends URL{static createObjectURL=vi.fn(()=>"blob:fixture");static revokeObjectURL=vi.fn();});vi.mocked(api.stopSpeech).mockResolvedValue(undefined);vi.mocked(api.speechAudio).mockResolvedValue(new Blob(["wave"]));vi.mocked(api.getSpeechJob).mockResolvedValue(job);vi.mocked(api.readAnswer).mockResolvedValue({...job,state:"preparing",ready_chunks:0});});
afterEach(()=>{cleanup();vi.unstubAllGlobals();});
const source={messageId:"answer",conversationId:"chat",body:"A saved answer."};
function view(conversationId="chat",onDiscover=vi.fn()){return <LocalSpeechProvider conversationId={conversationId} onDiscover={onDiscover} onSettings={vi.fn()}><input aria-label="Unsent draft" defaultValue="Keep this draft"/><ReadAloudButton source={source}/></LocalSpeechProvider>;}
test("missing voice leads to Discover and preserves the draft",async()=>{
 const onDiscover=vi.fn();vi.mocked(api.readAnswer).mockRejectedValue(new LocalServiceError({error:{code:"speech_model_required",message:"Install a local voice.",details:null,request_id:"fixture"}}));
 const user=userEvent.setup();render(view("chat",onDiscover));await user.click(screen.getByRole("button",{name:"Read aloud"}));await user.click(await screen.findByRole("button",{name:"Open Discover"}));
 expect(onDiscover).toHaveBeenCalledOnce();expect((screen.getByRole("textbox") as HTMLInputElement).value).toBe("Keep this draft");expect(players).toHaveLength(0);
});
test("read aloud pauses, resumes, and stops local playback and releases audio",async()=>{
 const user=userEvent.setup();render(view());await user.click(screen.getByRole("button",{name:"Read aloud"}));await screen.findByText("Reading on this Mac");
 expect(api.readAnswer).toHaveBeenCalledWith("chat","answer",undefined);expect(players[0].play).toHaveBeenCalledOnce();
 await user.click(screen.getByRole("button",{name:"Pause"}));expect(players[0].pause).toHaveBeenCalled();await user.click(screen.getByRole("button",{name:"Resume"}));await screen.findByText("Reading on this Mac");
 await user.click(screen.getByRole("button",{name:"Stop reading"}));expect(api.stopSpeech).toHaveBeenCalledWith("fixture");expect(URL.revokeObjectURL).toHaveBeenCalledWith("blob:fixture");expect(screen.queryByRole("region",{name:"Local read aloud"})).toBeNull();
});
test("pausing before the job is admitted prevents autoplay until resumed",async()=>{
 let resolve!:(job:SpeechJob)=>void;
 vi.mocked(api.readAnswer).mockReturnValueOnce(new Promise(value=>{resolve=value;}));
 const user=userEvent.setup();
 render(view());
 await user.click(screen.getByRole("button",{name:"Read aloud"}));
 await user.click(screen.getByRole("button",{name:"Pause"}));
 await act(async()=>resolve(job));
 await waitFor(()=>expect(api.speechAudio).toHaveBeenCalled());
 expect(players[0].play).not.toHaveBeenCalled();
 await user.click(screen.getByRole("button",{name:"Resume"}));
 await screen.findByText("Reading on this Mac");
 expect(players[0].play).toHaveBeenCalledOnce();
});
test("completed speech stops polling while paused and finishes from downloaded audio",async()=>{
 vi.useFakeTimers();
 try {
  render(view());
  await act(async()=>{fireEvent.click(screen.getByRole("button",{name:"Read aloud"}));});
  fireEvent.click(screen.getByRole("button",{name:"Pause"}));
  await act(async()=>{await vi.advanceTimersByTimeAsync(5000);});
  expect(api.getSpeechJob).toHaveBeenCalledOnce();
  expect(screen.getByText("Reading paused")).toBeTruthy();
  await act(async()=>{fireEvent.click(screen.getByRole("button",{name:"Resume"}));});
  await act(async()=>players[0].onended?.());
  expect(screen.getByText("Reading finished")).toBeTruthy();
 } finally {vi.useRealTimers();}
});
test("changing conversation cancels a late accepted job",async()=>{
 let resolve!:(job:SpeechJob)=>void;vi.mocked(api.readAnswer).mockReturnValue(new Promise(value=>{resolve=value;}));const user=userEvent.setup();const rendered=render(view());await user.click(screen.getByRole("button",{name:"Read aloud"}));rendered.rerender(view("other-chat"));
 await act(async()=>resolve(job));await waitFor(()=>expect(api.stopSpeech).toHaveBeenCalledWith("fixture"));expect(players).toHaveLength(0);
});

 test("Pocket speed survives media loads across multiple passages",async()=>{
  vi.mocked(api.readAnswer).mockResolvedValue({...job,playback_rate:1.5});
  vi.mocked(api.getSpeechJob).mockResolvedValue({...job,ready_chunks:2,total_chunks:2,playback_rate:1.5});
  const user=userEvent.setup();render(view());await user.click(screen.getByRole("button",{name:"Read aloud"}));await screen.findByText("Reading on this Mac");
  expect(players[0].defaultPlaybackRate).toBe(1.5);expect(players[0].playbackRate).toBe(1.5);
  await act(async()=>players[0].onended?.());expect(screen.getByText("Passage 2 of 2")).toBeTruthy();expect(players[0].play).toHaveBeenCalledTimes(2);expect(players[0].playbackRate).toBe(1.5);
 });
 test("selected reading replaces a whole-answer reading and bounds the selected action",async()=>{
  const user=userEvent.setup();render(<LocalSpeechProvider conversationId="chat" onDiscover={vi.fn()} onSettings={vi.fn()}><ReadAloudButton source={source}/><ReadAloudButton source={source} selection="New selection"/><ReadAloudButton source={source} selection={"x".repeat(6001)}/></LocalSpeechProvider>);
  expect(screen.getByRole<HTMLButtonElement>("button",{name:"Select up to 6,000 characters to read aloud"}).disabled).toBe(true);
  await user.click(screen.getByRole("button",{name:"Read aloud"}));await screen.findByText("Reading on this Mac");
  await user.click(screen.getByRole("button",{name:"Read selected text aloud"}));
  expect(api.readAnswer).toHaveBeenLastCalledWith("chat","answer","New selection");expect(players).toHaveLength(2);
 });

test("switching conversations releases every buffered speech URL", async () => {
  let n = 0;
  vi.mocked(URL.createObjectURL).mockImplementation(() => "blob:test-" + ++n);
  vi.mocked(api.getSpeechJob).mockResolvedValue({ ...job, ready_chunks: 64, total_chunks: 64 });
  const user = userEvent.setup();
  const surface = render(view());
  await user.click(screen.getByRole("button", { name: "Read aloud" }));
  await waitFor(() => expect(URL.createObjectURL).toHaveBeenCalledTimes(64));
  surface.rerender(view("another"));
  await waitFor(() => expect(URL.revokeObjectURL).toHaveBeenCalledTimes(64));
  expect(new Set(vi.mocked(URL.revokeObjectURL).mock.calls.flat()).size).toBe(64);
});

function cloudAnswer(revision?: string) {
  vi.mocked(api.readAnswer).mockRejectedValueOnce(new LocalServiceError({error:{
    code: "speech_confirmation_required", message: "Confirm the provider.", details: null, request_id: "fixture",
  }}));
  vi.mocked(api.getSpeechConfiguration).mockResolvedValue({
    settings: { provider: "elevenlabs", approval_revisions: {elevenlabs: revision}, mode: "auto", model_id: "", english_model_id: "", chinese_model_id: "", profiles: {}, volume: 1, threads: 1, include_code: false },
    models: [], providers: [{id: "elevenlabs", name: "ElevenLabs", configured: true, voice_required: true, models: ["eleven_flash_v2_5"], min_speed: .7, max_speed: 1.2}],
  });
}
test("only confirms a selected passage with the named provider and shows it in the player", async () => {
  cloudAnswer();
  vi.mocked(api.getSpeechJob).mockResolvedValue({...job, model_name: "ElevenLabs", provider: "elevenlabs"});
  const user = userEvent.setup();
  render(<LocalSpeechProvider conversationId="chat" onDiscover={vi.fn()} onSettings={vi.fn()}><ReadAloudButton source={source} selection="saved"/></LocalSpeechProvider>);
  await user.click(screen.getByRole("button",{name:"Read selected text aloud"}));
  await screen.findByText(/send the selected text to ElevenLabs/);
  expect(api.readAnswer).toHaveBeenCalledExactlyOnceWith("chat","answer","saved");
  await user.click(screen.getByRole("button",{name:"Send to ElevenLabs"}));
  await screen.findByText("Reading with ElevenLabs");
  expect(api.readAnswer).toHaveBeenLastCalledWith("chat","answer","saved","elevenlabs",false);
});
test("declining or navigating away never retries an answer with cloud consent", async () => {
  const user = userEvent.setup();
  const rendered = render(view());
  for (const cancel of [true, false]) {
    cloudAnswer();
    await user.click(screen.getByRole("button",{name:"Read aloud"}));
    await screen.findByText(/send this answer to ElevenLabs/);
    const remember = screen.getByRole("checkbox", {name:"Don't ask again for ElevenLabs"});
    expect(remember.getAttribute("aria-checked")).toBe("false");
    await user.click(remember);
    if (cancel) await user.click(screen.getByRole("button",{name:"Cancel"}));
    else rendered.rerender(view("other"));
    await waitFor(() => expect(screen.queryByRole("region",{name:"Read aloud player"})).toBeNull());
  }
  expect(api.readAnswer).toHaveBeenCalledTimes(2);
  expect(players).toHaveLength(0);
});

test("remembering requires a positive decision and the next reading can start without a dialog", async () => {
  cloudAnswer("confirmed-account");
  vi.mocked(api.getSpeechJob).mockResolvedValue({...job, model_name: "ElevenLabs", provider: "elevenlabs"});
  const user = userEvent.setup();
  render(view());
  await user.click(screen.getByRole("button", {name:"Read aloud"}));
  const remember = await screen.findByRole("checkbox", {name:"Don't ask again for ElevenLabs"});
  expect(remember.getAttribute("aria-checked")).toBe("false");
  await user.click(remember);
  expect(api.readAnswer).toHaveBeenCalledTimes(1);
  await user.click(screen.getByRole("button", {name:"Send to ElevenLabs"}));
  await screen.findByText("Reading with ElevenLabs");
  expect(api.readAnswer).toHaveBeenLastCalledWith("chat","answer",undefined,"elevenlabs",true,{approval_revision:"confirmed-account"});
  await user.click(screen.getByRole("button", {name:"Stop reading"}));
  await user.click(screen.getByRole("button", {name:"Read aloud"}));
  await screen.findByText("Reading with ElevenLabs");
  expect(api.getSpeechConfiguration).toHaveBeenCalledTimes(1);
  expect(screen.queryByRole("dialog")).toBeNull();
});

const timed: SpeechJob = {
  ...job, ready_chunks: 2, total_chunks: 2, sentences: ["First sentence.", "Second sentence."],
  chunk_sentences: [0, 1], chunk_end_sentences: [0, 1], chunk_durations_ms: [8000, 14000],
};
const settings: SpeechSettings = {
  mode: "auto", model_id: "", english_model_id: "", chinese_model_id: "", profiles: {},
  volume: .9, threads: 2, include_code: false,
};
let control: SpeechControl;
function Reader() {
  control = useLocalSpeech()!;
  return <ReadAloudButton source={source}/>;
}
function reader(conversationId = "chat", options = settings) {
  return <LocalSpeechProvider conversationId={conversationId} settings={options}
    onDiscover={vi.fn()} onSettings={vi.fn()}><Reader/></LocalSpeechProvider>;
}

test.each(["already playing", "earlier", "later", "different job", "stop", "failed"])("release only abandoned preview jobs (%s)", async order => {
  let first!: (job: SpeechJob) => void;
  let second!: (job: SpeechJob) => void;
  let fail!: (error: Error) => void;
  vi.mocked(api.previewSpeech)
    .mockReturnValueOnce(new Promise(resolve => { first = resolve; }))
    .mockReturnValueOnce(new Promise((resolve, reject) => { second = resolve; fail = reject; }));
  render(reader());
  const preview = (speed: number) => control.preview({
    text: "Sample", provider: "anytospeech", cloud_profile: {model_id: "auto", voice_id: "Kore", speed},
  });
  const shared = order === "earlier" || order === "later" || order === "already playing";
  const old = shared ? {...job, playback_rate: 1.5} : {...job, id: "old"};
  await act(async () => preview(old.playback_rate));
  await waitFor(() => expect(api.previewSpeech).toHaveBeenCalledOnce());
  if (order === "already playing") await act(async () => first(old));
  await act(async () => preview(1.5));
  await waitFor(() => expect(api.previewSpeech).toHaveBeenCalledTimes(2));
  if (order !== "later" && order !== "already playing") await act(async () => first(old));
  if (order === "failed") {
    await act(async () => fail(new Error("Preview failed")));
    expect(api.stopSpeech).toHaveBeenCalledExactlyOnceWith("old");
    return;
  }
  if (order === "stop") act(() => control.stop());
  await act(async () => second({...job, playback_rate: 1.5}));
  if (order === "later") await act(async () => first(old));
  if (order === "stop") {
    expect(api.stopSpeech).toHaveBeenCalledWith("old");
    expect(api.stopSpeech).toHaveBeenCalledWith(job.id);
    expect(players).toHaveLength(0);
    return;
  }
  if (order === "different job") expect(api.stopSpeech).toHaveBeenCalledExactlyOnceWith("old");
  else expect(api.stopSpeech).not.toHaveBeenCalled();
  expect(players.at(-1)?.playbackRate).toBe(1.5);
  act(() => control.stop());
  expect(api.stopSpeech).toHaveBeenLastCalledWith(job.id);
});

test("seek, skip, speed, volume and replay share one downloaded reading", async () => {
  vi.mocked(api.getSpeechJob).mockResolvedValue(timed);
  const user = userEvent.setup();
  render(reader());
  await user.click(screen.getByRole("button", {name: "Read aloud"}));
  await screen.findByText("0:22");
  expect(control.playback?.sentence).toBe(0);
  await user.click(screen.getByRole("button", {name: "Forward 10 seconds"}));
  expect(control.playback?.sentence).toBe(1);
  expect(players[0].currentTime).toBe(2);
  await user.click(screen.getByRole("button", {name: "Pause"}));
  const plays = players[0].play.mock.calls.length;
  await user.click(screen.getByRole("button", {name: "Back 10 seconds"}));
  expect(players[0].currentTime).toBe(0);
  expect(players[0].play).toHaveBeenCalledTimes(plays);
  await user.click(screen.getByRole("button", {name: "Playback speed"}));
  await user.click(screen.getByRole("button", {name: "1.5×"}));
  await user.keyboard("{Escape}");
  expect(players[0].playbackRate).toBe(1.5);
  await user.click(screen.getByRole("button", {name: "Playback volume"}));
  fireEvent.keyDown(screen.getByRole("slider", {name:"Playback volume"}), {key:"Home"});
  await user.keyboard("{Escape}");
  expect(players[0].volume).toBe(0);
  await act(async () => control.seekSentence(1));
  expect(players[0].playbackRate).toBe(1.5);
  expect(control.playback?.phase).toBe("playing");
  expect(screen.getByRole("slider", {name:"Playback position"}).getAttribute("aria-valuenow")).toBe("8");
  await act(async () => players[0].onended?.());
  await user.click(screen.getByRole("button", {name: "Replay"}));
  expect(control.playback?.sentence).toBe(0);
  expect(api.readAnswer).toHaveBeenCalledOnce();
  expect(api.speechAudio).toHaveBeenCalledTimes(2);
});

test("manual sentence starts submit an explicit offset and retain the preset", async () => {
  vi.mocked(api.getSpeechJob).mockResolvedValue({...timed, ready_chunks:1});
  render(reader("chat", {...settings, presets: [{id:"slow", name:"Slow", model_id:"kokoro-en"}]}));
  expect(screen.getByRole("button", {name:"Choose a voice preset"})).toBeTruthy();
  await act(async () => control.read(source, undefined, "slow"));
  await act(async () => control.seekSentence(1));
  expect(api.readAnswer).toHaveBeenLastCalledWith("chat","answer",undefined,undefined,false,
    {preset_id:"slow", start_sentence:1});
});

test("available media actions and keyboard shortcuts do not override draft editing", async () => {
  vi.mocked(api.getSpeechJob).mockResolvedValue(timed);
  const handlers = new Map<string, MediaSessionActionHandler>();
  const media = {
    playbackState:"none", setActionHandler(action: string, handler: MediaSessionActionHandler | null) {
      if (action === "seekbackward") throw new Error("Unsupported action");
      if (handler) handlers.set(action, handler); else handlers.delete(action);
    },
    setPositionState: vi.fn(),
  };
  Object.defineProperty(navigator, "mediaSession", {configurable:true, value:media});
  try {
    render(view());
    await act(async () => { fireEvent.click(screen.getByRole("button", {name:"Read aloud"})); });
    expect(media.playbackState).toBe("playing");
    fireEvent.keyDown(screen.getByRole("textbox"), {key:" "});
    expect(players[0].pause).not.toHaveBeenCalled();
    fireEvent.keyDown(window, {key:" "});
    expect(media.playbackState).toBe("paused");
    await act(async () => handlers.get("play")?.({action:"play"}));
    await act(async () => handlers.get("seekto")?.({action:"seekto", seekTime:12}));
    expect(players[0].currentTime).toBe(4);
    await act(async () => { fireEvent.keyDown(window, {key:"ArrowLeft", shiftKey:true}); });
    expect(players[0].currentTime).toBe(0);
    await act(async () => handlers.get("stop")?.({action:"stop"}));
    expect(handlers.size).toBe(0);
    expect(media.playbackState).toBe("none");
  } finally { Reflect.deleteProperty(navigator, "mediaSession"); }
});

test("cross-chat playback is opt-in and releases audio on page hide", async () => {
  const options = {...settings, continue_across_chats:true};
  const result = render(reader("chat", options));
  await act(async () => control.read({...source, title:"First chat"}));
  result.rerender(reader("new-chat", options));
  expect(screen.getByText("First chat")).toBeTruthy();
  expect(api.stopSpeech).not.toHaveBeenCalled();
  fireEvent(window, new Event("pagehide"));
  expect(api.stopSpeech).toHaveBeenCalledWith("fixture");
});

test("automatic streaming coalesces while paused, replays all parts, and honors Stop between requests", async () => {
  const options = {generation_id:"gen", streaming:true, provider:"fish-audio"} as const;
  vi.mocked(api.getSpeechJob)
    .mockResolvedValueOnce({...job, sentences:["One."], chunk_durations_ms:[2000], chunk_sentences:[0], chunk_end_sentences:[0]})
    .mockResolvedValueOnce({...job, sentences:["Two.", "Three."], chunk_durations_ms:[5000], chunk_sentences:[0], chunk_end_sentences:[1]});
  render(reader());
  await act(async () => control.enqueue(source, {...options, read_start:0, read_end:4}));
  await act(async () => {
    control.pause();
    control.enqueue(source, {...options, read_start:4, read_end:9});
    control.enqueue(source, {...options, read_start:9, read_end:16});
  });
  expect(api.readAnswer).toHaveBeenCalledOnce();
  expect(control.queued).toBe(1);
  await act(async () => control.resume());
  expect(api.readAnswer).toHaveBeenLastCalledWith("chat","answer",undefined,"fish-audio",false,{
    generation_id:"gen", streaming:true, automatic:true, read_start:4, read_end:16,
  });
  expect(control.playback?.job?.sentences).toEqual(["One.", "Two.", "Three."]);
  expect(control.playback?.audio?.snapshot().duration).toBe(7);
  expect(players).toHaveLength(1);
  await act(async () => players[0].onended?.());
  expect(control.playback?.sentence).toBe(1);
  await act(async () => players[0].onended?.());
  const requests = vi.mocked(api.readAnswer).mock.calls.length;
  await act(async () => control.read({...source, generationId:"gen"}));
  expect(api.readAnswer).toHaveBeenCalledTimes(requests);
  expect(control.playback?.sentence).toBe(0);
  await act(async () => control.stop());
  await act(async () => control.enqueue(source, {...options, read_start:16}));
  expect(api.readAnswer).toHaveBeenCalledTimes(2);
});

test("downloads use a safe title and the selected output format", async () => {
  const click = vi.spyOn(HTMLAnchorElement.prototype,"click").mockImplementation(() => {});
  try {
    const user = userEvent.setup();
    render(reader());
    await act(async () => control.read({...source, title:"../Notes: plan\u202e"}));
    await user.click(screen.getByRole("button", {name:"Download audio"}));
    await user.click(screen.getByRole("button", {name:"Download MP3"}));
    expect(api.speechAudio).toHaveBeenLastCalledWith("fixture", undefined, expect.any(AbortSignal), "mp3");
    expect((click.mock.instances[0] as HTMLAnchorElement).download).toBe("Notes plan.mp3");
  } finally { click.mockRestore(); }
});

test("speech ranges distinguish repeated sentences across markup without touching the answer", () => {
  const root = document.createElement("div");
  root.innerHTML = "<div data-reasoning>One.</div><p>One.</p><code>One.</code><p>One.</p><p>Two <strong>words.</strong></p>";
  const ranges = speechRanges(root, ["One.", "One.", "Two words."], false);
  expect(ranges[0]?.startContainer.parentElement).toBe(root.querySelector("p"));
  expect(ranges[1]?.startContainer.parentElement).toBe(root.querySelectorAll("p")[1]);
  expect(ranges[2]?.toString()).toBe("Two words.");
  expect(root.childNodes.length).toBe(5);
});

test("a saved answer maps its streaming generation to the highlighted and clicked sentence", async () => {
  vi.mocked(api.getSpeechJob).mockResolvedValue(timed);
  const highlights = new Map<string, Set<Range>>();
  vi.stubGlobal("Highlight", Set);
  vi.stubGlobal("CSS", {...globalThis.CSS, highlights});
  function Answer() {
    const ref = useRef<HTMLDivElement>(null);
    const saved = {...source, generationId:"gen"};
    useSpeechHighlight(saved, ref);
    return <div ref={ref}><p>First sentence.</p><p>Second sentence.</p></div>;
  }
  render(<LocalSpeechProvider conversationId="chat" onDiscover={vi.fn()} onSettings={vi.fn()}>
    <Reader/><Answer/>
  </LocalSpeechProvider>);
  await act(async () => control.enqueue({...source, messageId:"gen"}, {
    generation_id:"gen", streaming:true, read_start:0, read_end:32,
  }));
  const highlighted = () => Array.from(highlights.get("cove-read-aloud") ?? [], String);
  expect(highlighted()).toEqual(["First sentence."]);
  const paragraph = screen.getByText("Second sentence.");
  Object.defineProperty(document, "caretPositionFromPoint", {
    configurable:true, value:() => ({offsetNode:paragraph.firstChild, offset:2}),
  });
  try {
    await act(async () => { fireEvent.click(paragraph, {detail:1}); });
    expect(highlighted()).toEqual(["Second sentence."]);
    expect(control.playback?.audio?.snapshot().position).toBe(8);
    await act(async () => control.stop());
    expect(highlights.size).toBe(0);
  } finally { Reflect.deleteProperty(document, "caretPositionFromPoint"); }
});
