// @vitest-environment jsdom
import { act, cleanup, render } from "@testing-library/react";
import {afterEach, expect, test, vi} from "vitest";
import {createWorkspaceFixture} from "@/test/workspace-fixture";
import {createLiveStream} from "@/hooks/chat/use-live-stream";
import {liveTurnFromBatch, type LiveTurnPhase} from "@/lib/chat/live-turn";
import {AutomaticSpeech, readySpeechPrefix} from "./AutomaticSpeech";

const control = vi.hoisted(() => ({
  enqueue:vi.fn(), cancelAutomatic:vi.fn(),
  settings:{auto_read:"streaming",provider:"fish-audio",approval_revisions:{"fish-audio":"active-account"},cloud_profiles:{"fish-audio":{auto_read_approved:true}}},
}));
vi.mock("./LocalSpeech",()=>({useLocalSpeech:()=>control}));
afterEach(()=>{
  cleanup();
  vi.clearAllMocks();
  control.settings.cloud_profiles["fish-audio"].auto_read_approved=true;
  control.settings.auto_read="streaming";
});

function open(options:{targets?:number;restored?:boolean;privateInference?:boolean}={}) {
  const {conversation,pendingBatch}=createWorkspaceFixture(options.targets);
  if (options.privateInference) pendingBatch.targets[0].generation.snapshot.provider_kind="nearai";
  const stream=createLiveStream();
  const turn=liveTurnFromBatch(conversation.id,"Prompt",pendingBatch);
  turn.restored=options.restored;
  render(<AutomaticSpeech active view={conversation} batch={pendingBatch} stream={stream}/>);
  const send=(phase:LiveTurnPhase,assistantBody:string)=>act(()=>{
    stream.set({...turn,targets:turn.targets!.map(t=>({...t,phase,assistantBody}))});
  });
  return {send,id:turn.targets![0].generationId};
}

test("queues just stable ranges and the final tail without sending browser text",()=>{
  const {send,id}=open();
  const first="<think>Hidden.</think>\u4f60\u597d\u{1F310}\u3002";
  send("streaming","<think>Hidden.");
  expect(control.enqueue).not.toHaveBeenCalled();
  send("streaming",first);
  send("streaming",first+" Last");
  send("completed",first+" Last.");
  send("completed",first+" Last.");
  expect(control.enqueue).toHaveBeenCalledTimes(2);
  const common={generation_id:id,provider:"fish-audio",approval_revision:"active-account",streaming:true};
  expect(control.enqueue.mock.calls[0][1]).toEqual({...common,read_start:0,read_end:Array.from(first).length});
  expect(control.enqueue.mock.calls[1][1]).toEqual({...common,read_start:Array.from(first).length});
  expect(control.enqueue.mock.calls[0][0].body).toBe("");
});

test.each([{restored:true},{targets:2}])("never reads restored activity or comparisons",options=>{
  const {send}=open(options);
  send("streaming","Hello. ");
  send("completed","Hello. ");
  expect(control.enqueue).not.toHaveBeenCalled();
});
test("requires separate provider approval even for an enabled mode",()=>{
  control.settings.cloud_profiles["fish-audio"].auto_read_approved=false;
  open().send("completed","No.");
  expect(control.enqueue).not.toHaveBeenCalled();
});
test("waits for a verified completion",()=>{
  const {send,id}=open({privateInference:true});
  send("streaming","Not ready. ");
  expect(control.enqueue).not.toHaveBeenCalled();
  send("completed","Ready.");
  expect(control.enqueue.mock.calls[0][1]).toEqual({generation_id:id,provider:"fish-audio",approval_revision:"active-account"});
});
test("cancels a failed stream and never speaks a late completion",()=>{
  const {send,id}=open();
  send("streaming","Hello. ");
  send("failed","Hello. ");
  send("completed","Hello. Unexpected.");
  expect(control.cancelAutomatic).toHaveBeenCalledWith(id);
  expect(control.enqueue).toHaveBeenCalledTimes(1);
});
test("after completion mode is independent of streaming",()=>{
  control.settings.auto_read="completed";
  const {send}=open();
  send("streaming","First. ");
  expect(control.enqueue).not.toHaveBeenCalled();
  send("completed","First. Last.");
  expect(control.enqueue).toHaveBeenCalledTimes(1);
});
test("holds incomplete reasoning, decimals, URLs and fenced code",()=>{
  for(const text of ["<think>Secret. ","1.25","https://example.org. ","```ts\nfoo. "]) {
    expect(readySpeechPrefix(text,0)).toBe(0);
  }
});
