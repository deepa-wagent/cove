import { request } from "./client";
import type { BrowserApp } from "./browser-apps";
import type { LocalToolMethod } from "@/lib/local-tools";
import type { LocalToolInput, LocalToolResult, AttachmentInput, LocalDocument, LocalModelStatus, LocalImageResult, LocalProcessingResult, LocalSearchMode, LocalSearchRequest, LocalSearchResults, LocalSearchSelection, PreparedWebSource } from "@cove/api-contract";

const json = (body: unknown, signal?: AbortSignal): RequestInit => ({ method: "POST", headers: {"Content-Type":"application/json"}, body: JSON.stringify(body), signal });
export const getLocalModels = (signal?: AbortSignal) => request<LocalModelStatus[]>("/api/local-models", {signal});
export const getWordTimingLocales = async (signal: AbortSignal) => {
  const models = await request<LocalModelStatus[]>("/api/local-models?word_timing=1", {signal});
  return models.find(model => model.word_timing)?.word_timing ?? [];
};
export const installLocalModel = (id: string) => request<void>(`/api/local-models/${encodeURIComponent(id)}/install`, {method:"POST"});
export const cancelLocalModel = (id: string) => request<void>(`/api/local-models/${encodeURIComponent(id)}/cancel`, {method:"POST"});
export const removeLocalModel = (id: string) => request<void>(`/api/local-models/${encodeURIComponent(id)}`, {method:"DELETE"});
export const generateLocalImage = (id: string, prompt: string, signal: AbortSignal) => request<LocalImageResult>(`/api/local-models/${encodeURIComponent(id)}/generate-image`, json({prompt}, signal));
export const processLocalFile = (id: string, file: AttachmentInput, signal: AbortSignal, language = "") => request<LocalProcessingResult>(`/api/local-models/${encodeURIComponent(id)}/process`, json({ ...file, language }, signal));
export const getLocalDocuments = (signal?: AbortSignal) => request<LocalDocument[]>("/api/local-documents", {signal});
export const importLocalDocument = (input: AttachmentInput, signal?: AbortSignal, model?: string, scan = false) => request<void>("/api/local-documents"+documentScope(undefined,model,scan), json(input,signal));
export const removeLocalDocument = (id: string, signal?: AbortSignal) => request<void>(`/api/local-documents/${encodeURIComponent(id)}`, {method:"DELETE",signal});
export const reindexLocalDocument = (id: string, signal?: AbortSignal, model?: string) => request<void>(`/api/local-documents/${encodeURIComponent(id)}/index`+documentScope(undefined,model), {method:"POST",signal});
type SearchArgs = [
  documentIds: string[], query: string, signal?: AbortSignal, minimumSimilarity?: number,
  model?: string, rerank?: boolean, mode?: LocalSearchMode,
];

function searchDocuments(project: string | undefined, [document_ids, query, signal, minimum_similarity = 0, model, rerank, mode]: SearchArgs) {
  const body: LocalSearchRequest = { document_ids, query, minimum_similarity };
  if (rerank) body.rerank = true;
  if (mode && mode !== "semantic") body.mode = mode;
  return request<LocalSearchResults>("/api/local-documents/search" + documentScope(project, model), json(body, signal));
}

export const searchLocalDocuments = (...args: SearchArgs) => searchDocuments(undefined, args);
export const searchProjectDocuments = (id: string, ...args: SearchArgs) => searchDocuments(id, args);
export const prepareLocalSources = (selections: LocalSearchSelection[], signal?: AbortSignal, model?: string) => request<PreparedWebSource[]>("/api/local-documents/prepare"+documentScope(undefined,model),json({selections},signal));

function documentScope(project?: string, model?: string, scan = false) {
  const query = new URLSearchParams();
  if (project) query.set("project_id", project);
  if (model && model !== "bge-small-zh") query.set("embedding_model", model);
  if (scan) query.set("scan_pdf", "true");
  return query.size ? `?${query}` : "";
}
export const getProjectDocuments = (id: string, signal?: AbortSignal) => request<LocalDocument[]>("/api/local-documents"+documentScope(id), {signal});
export const prepareProjectSources = (id: string, selections: LocalSearchSelection[], signal?: AbortSignal, model?: string) => request<PreparedWebSource[]>("/api/local-documents/prepare"+documentScope(id,model),json({selections},signal));
export const reindexProjectDocument = (project: string,id:string,signal?:AbortSignal,model?:string)=> request<void>(`/api/local-documents/${encodeURIComponent(id)}/index`+documentScope(project,model),{method:"POST",signal});

export function runLocalTool(method: LocalToolMethod, input: LocalToolInput,
  signal: AbortSignal, app?: BrowserApp) {
  const base = app ? "/api/browser-apps/instances/" + encodeURIComponent(app.id) : "/api";
  const body = app ? {...input,generation:app.generation,revision:app.revision} : input;
  return request<LocalToolResult>(base + "/local-tools/" + encodeURIComponent(method),json(body,signal));
}
