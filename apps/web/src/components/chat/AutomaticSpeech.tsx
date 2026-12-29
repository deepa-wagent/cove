import { useEffect, useRef } from "react";
import { useQuery } from "@tanstack/react-query";
import type { ConversationView, GenerationBatch, SpeechSettings } from "@cove/api-contract";
import { speechKey } from "@/api/queryKeys";
import { getSpeechConfiguration } from "@/api/speech";
import type { LiveStream } from "@/hooks/chat/use-live-stream";
import { isNearAISnapshot } from "@/components/providers/model-selection";
import { splitReasoning } from "@/lib/chat/reasoning";
import { useLocalSpeech } from "./LocalSpeech";

export function useReaderSettings(active: boolean) {
  return useQuery({
    queryKey: speechKey, queryFn: ({signal}) => getSpeechConfiguration(signal),
    enabled:active, retry:false, refetchOnWindowFocus:true, staleTime: 5000,
    select: configuration => configuration.settings,
  }).data;
}

type Cursor = {id: string; body: string; sent: number; done: boolean; mode: string; provider: string; revision?: string};
type Props = { active: boolean; view?: ConversationView; batch?: GenerationBatch; stream: LiveStream };

function canRead(settings?: SpeechSettings) {
  const provider = settings?.provider;
  return settings?.auto_read && settings.auto_read !== "off" &&
    (!provider || settings.cloud_profiles?.[provider]?.auto_read_approved);
}

// Return a UTF-16 boundary into the original live body. Wait for a stable
// sentence, including trailing quotes. An unfinished code block, link or HTML
// tag is left for the service's full Markdown projection after completion.
export function readySpeechPrefix(body: string, sent: number) {
  const {answer} = splitReasoning(body, true);
  const start = Math.max(sent, body.length - answer.length);
  if (start >= body.length) return sent;
  const unseen = body.slice(start);
  const unsafe = unseen.search(/[`~<\[\]]|https?:\/\//i);
  const safe = unsafe < 0 ? unseen : unseen.slice(0,unsafe);
  let end = 0;
  for (const match of safe.matchAll(/(?:[\u3002\uff01\uff1f]+|[.!?]+(?=\s|["')\u201d\u2019]))["')\u201d\u2019\u300d\u300f]*/gu)) {
    const boundary = match.index! + match[0].length;
    if (/\b(?:mr|mrs|ms|dr|prof|e\.g|i\.e|vs|[a-z])\.$/i.test(safe.slice(Math.max(0,boundary-6),boundary))) continue;
    end=boundary;
  }
  // Keep the first sentence responsive and coalesce tiny follow-ups.
  if (!end || (sent && end < 64 && !safe.slice(0,end).includes("\n"))) return sent;
  return start+end;
}

// Only observe new single-answer generations in this window. A restored
// stream, a comparison and an old entry scrolled into view are never a cue.
export function AutomaticSpeech({active, view, batch, stream}: Props) {
  const speech = useLocalSpeech();
  const settings = speech?.settings;
  const cursor = useRef<Cursor | undefined>(undefined);
  const actions = useRef(speech);
  actions.current = speech;
  const conversationId = view?.id;
  const title = view?.title;
  const enabled = canRead(settings);
  const provider = settings?.provider || undefined;
  const revision = provider ? settings?.approval_revisions?.[provider] : undefined;
  const mode = settings?.auto_read;
  useEffect(() => {
    function update() {
      const live = stream.get();
      const target = live?.targets?.length === 1 ? live.targets[0] : undefined;
      const id = target?.generationId;
      let state = cursor.current;
      if (!enabled || !active || !conversationId || !mode) {
        if (state && !state.done) {
          state.done = true;
          if (!enabled) actions.current?.cancelAutomatic(state.id);
        }
        return;
      }
      if (!live || live.restored || live.conversationId !== conversationId || !id || !target) return;
      if (!state || state.id !== id) {
        state = cursor.current = {id, body:"", sent:0, done:false, mode, provider:provider ?? "", revision};
      }
      if (state.done) return;
      if (target.phase === "stopped" || target.phase === "failed" || target.phase === "unknown" ||
          state.mode !== mode || state.provider !== (provider ?? "") || state.revision !== revision) {
        state.done = true;
        actions.current?.cancelAutomatic(id);
        return;
      }
      const generation = batch?.targets.find(t => t.generation.id === id)?.generation;
      if (generation?.configuration_snapshot?.mini_app) {state.done=true; return;}
      const body = target.assistantBody || state.body;
      const finished = target.phase === "completed";
      const source = {title, conversationId, body:"", messageId:target.assistantMessageId || id};
      const options = {provider, generation_id:id, approval_revision:revision};
      if (finished) {
        state.done=true;
        if (!state.sent) actions.current?.enqueue(source,options);
        else if (body.slice(state.sent).trim()) actions.current?.enqueue(source,{
          ...options,streaming:true,read_start:Array.from(body.slice(0,state.sent)).length,
        });
        return;
      }
      if (mode !== "streaming" || target.phase !== "streaming" || !generation ||
          isNearAISnapshot(generation.snapshot) || generation.configuration_snapshot.web_search ||
          batch?.web_search || body.length > 120000 || body === state.body) return;
      if (state.sent && !body.startsWith(state.body.slice(0,state.sent))) {
        state.done=true;
        actions.current?.cancelAutomatic(id);
        return;
      }
      state.body = body;
      const end = readySpeechPrefix(body,state.sent);
      if (end <= state.sent) return;
      const read_start = Array.from(body.slice(0,state.sent)).length;
      const read_end = read_start+Array.from(body.slice(state.sent,end)).length;
      state.sent=end;
      actions.current?.enqueue(source,{...options,streaming:true,read_start,read_end});
    }
    update();
    return stream.subscribe(update);
  }, [active,batch,conversationId,enabled,mode,provider,revision,stream,title]);
  return null;
}
