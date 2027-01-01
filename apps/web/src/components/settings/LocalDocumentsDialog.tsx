import { readFileBase64 as readFile } from "@/lib/read-file-base64";
import { Maximize2, Plus, Search, Trash2 } from "lucide-react";
import { Slider } from "@/components/ui/slider";
import { Checkbox } from "@/components/ui/checkbox";
import { FileInput } from "@/components/ui/file-input";
import { FrontSelect } from "@/components/ui/front-select";
import { useEffect, useId, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import type { AttachmentSnapshot, LocalSearchMode, LocalSearchResults, PreparedWebSource } from "@cove/api-contract";
import { DocumentSearchResult } from "./DocumentSearchResult";
import { LocalModelControl } from "./LocalModelControl";
import { searchProjectDocuments,prepareProjectSources,reindexProjectDocument,importLocalDocument, prepareLocalSources, reindexLocalDocument, removeLocalDocument, searchLocalDocuments } from "@/api/local-models";
import { localDocumentsKey, useLocalDocuments, useLocalModels } from "@/api/hooks/useLocalModels";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Dialog, DialogContent, DialogOverlay } from "@/components/ui/dialog";
import { DocumentPreview } from "@/components/chat/SourceDocuments";
import { literalPattern } from "@/components/search/search-sources";
import { useStudio } from "@/components/studio/StudioContext";
import { releaseWebSource } from "@/api";
import { LocalServiceError } from "@/api/client";

type Operation = { signal: AbortSignal; isCurrent: () => boolean };
type SearchOptions = "documents" | "filters";

const searchingLabel = "Searching selected documents locally…";
const indexingLabel = "Indexing documents locally…";

type DocumentSearchProps = {
  projectId?: string;
  initialQuery?: string;
  initialModel?: string;
  initialSelected?: string[];
  initialMode?: LocalSearchMode;
  initialMinimum?: number;
  initialRerank?: boolean;
  onClose: () => void;
  onUseSources?: (sources: PreparedWebSource[]) => boolean;
};

const modes = [
  ["semantic", "Semantic", "Search all passages by meaning."],
  ["hybrid", "Hybrid", "Combine meaning with English, Chinese and Japanese keywords, codes and numbers."],
  ["approximate", "Approximate", "Use an INT8 index above 96 passages per document. Some matches may be missed."],
] as const;

export function LocalDocumentsDialog(props: DocumentSearchProps) {
  return <DocumentSearch {...props} embedded={false} />;
}

export function DocumentSearchPane(props: DocumentSearchProps) {
  return <DocumentSearch {...props} embedded />;
}

function DocumentSearch({
  onClose, onUseSources, projectId, initialModel, initialQuery = "", embedded,
  initialSelected = [], initialMode = "semantic", initialMinimum = 0, initialRerank = false,
}: DocumentSearchProps & { embedded: boolean }) {
  const studio = useStudio();
  const library=useLocalDocuments(projectId);const models=useLocalModels();const cache=useQueryClient();
  const [selection, setSelected] = useState(() => [...new Set(initialSelected)].slice(0, 4));
  const selected = selection.filter(id => library.data?.some(item => item.id === id));
  const [query,setQuery]=useState(initialQuery);const [results,setResults]=useState<LocalSearchResults>();
  const [minimum,setMinimum]=useState(initialMinimum);
  const [mode, setMode] = useState<LocalSearchMode>(initialMode);
  const [rerank, setRerank] = useState(initialRerank);
  const rankerReady = models.data?.some(m => m.role === "rerank" && m.state === "installed" && m.runtime_ready);
  const [chosen,setChosen]=useState<number[]>([]);const [preview,setPreview]=useState<AttachmentSnapshot>();
  const [copied,setCopied]=useState(false);const [busy,setBusy]=useState("");const [error,setError]=useState("");const [remove,setRemove]=useState<string>();
  const [options, setOptions] = useState<SearchOptions | undefined>("documents");
  const [preferredModel, setPreferredModel] = useState(initialModel);
  const [scanPDF, setScanPDF] = useState(false);
  const [repair, setRepair] = useState<string[]>([]);
  const documentOptionsId = useId();
  const filterOptionsId = useId();
  const searchBody = useRef<HTMLDivElement>(null);
  const upload=useRef<HTMLInputElement>(null);const active=useRef<AbortController | undefined>(undefined);const epoch=useRef(0);
  const searchModels = models.data?.filter(model => (model.role === "embedding" || model.id === "bge-small-zh") && model.state === "installed" && model.runtime_ready) ?? [];
  const currentModel = searchModels.find(model => model.id === preferredModel) ?? searchModels[0];
  const installed = Boolean(currentModel);
  const ocrReady = models.data?.some(model => model.id === "pp-ocrv6-small" && model.state === "installed" && model.runtime_ready);
  const title = projectId ? "Search project materials" : "Search local documents";
  const canSearch = !busy && installed && selected.length > 0 && Boolean(query.trim());
  const canUseSelection = !busy && chosen.length > 0;
  useEffect(()=>()=>{epoch.current++;active.current?.abort();},[]);
  function clearResults() {
    setResults(undefined);
    setChosen([]);
    setCopied(false);
  }
  function reset() {
    epoch.current++;
    active.current?.abort();
    clearResults();
    setBusy("");
  }
  function showOptions(next: SearchOptions) {
    setOptions(options === next ? undefined : next);
    if (searchBody.current) searchBody.current.scrollTop = 0;
  }
  function scope(id: string) {
    reset();
    setSelected(selected.includes(id) ? selected.filter(value => value !== id) : [...selected, id].slice(0, 4));
  }
  async function work(label:string,operation:(operation:Operation)=>Promise<void>) {
    active.current?.abort();
    const current = ++epoch.current;
    const controller = new AbortController();
    active.current = controller;
    const isCurrent = () => current === epoch.current && !controller.signal.aborted;
    setBusy(label);setError("");
    try { await operation({signal:controller.signal,isCurrent}); }
    catch(error) { if(isCurrent())setError(error instanceof Error?error.message:"The local document operation failed."); }
    finally {
      void cache.invalidateQueries({queryKey:localDocumentsKey});
      if(isCurrent()){active.current=undefined;setBusy("");}
    }
  }
  async function add(files:File[]){
    await work(indexingLabel,async({signal,isCurrent})=>{
      if(files.length>32)throw new Error("Choose up to 32 documents at a time.");
      for(const file of files){
      if(!isCurrent())return;
      if(file.size<1 || file.size>4*1024*1024)throw new Error("Each document must contain between 1 byte and 4 MiB.");
      const data=await readFile(file,signal);
      if(!isCurrent())return;
      await importLocalDocument({name:file.name,data},signal,currentModel?.id,scanPDF && ocrReady);
      // Importing the same bytes can replace a selected file's extraction.
      if (isCurrent()) clearResults();
    }});
  }
  function reindex(id: string) {
    clearResults();
    void work(indexingLabel, async ({signal, isCurrent}) => {
      if (projectId) await reindexProjectDocument(projectId, id, signal, currentModel?.id);
      else await reindexLocalDocument(id, signal, currentModel?.id);
      if (isCurrent()) setRepair(ids => ids.filter(value => value !== id));
    });
  }
  async function search() {
    const current = ++epoch.current;
    const controller = new AbortController();
    active.current?.abort();
    active.current = controller;
    setBusy(searchingLabel);
    setError("");
    setOptions(undefined);
    clearResults();
    if (searchBody.current) searchBody.current.scrollTop = 0;
    try {
      const args = [selected, query, controller.signal, minimum, currentModel?.id, rerank && rankerReady, mode] as const;
      const value = await (projectId ? searchProjectDocuments(projectId, ...args) : searchLocalDocuments(...args));
      if (current === epoch.current) {
        setRepair([]);
        setResults(value);
      }
    } catch (error) {
      if (current === epoch.current && !controller.signal.aborted) {
        if (error instanceof LocalServiceError && error.envelope.error.code === "invalid_local_index") {
          setRepair(selected);
          setOptions("documents");
        }
        setError(error instanceof Error ? error.message : "Local search failed.");
      }
    } finally {
      // A Project search can refresh one document before a later document fails.
      if (projectId) {
        void cache.invalidateQueries({ queryKey: [...localDocumentsKey, "project", projectId], exact: true });
      }
      if (current === epoch.current) setBusy("");
    }
  }
  async function attach(){
    if(!onUseSources || !results)return;
    await work("Preparing source snapshots…",async({signal,isCurrent})=>{
      const selections = chosen.map(index => {
        const { document_id, ordinal, source } = results.hits[index];
        return { document_id, ordinal, extraction_version: source.extraction_version || undefined };
      });
      const resultModel = models.data?.find(model => model.sha256 === results.model_sha256)?.id ?? currentModel?.id;
      const sources=await (projectId?prepareProjectSources(projectId,selections,signal,resultModel):prepareLocalSources(selections,signal,resultModel));
      if(!isCurrent()){
        for(const source of sources)void releaseWebSource(source.source_token).catch(()=>undefined);
        return;
      }
      if(onUseSources(sources))onClose();
      else throw new Error("Remove an existing source or make room in the chat draft before adding these results.");
    });
  }
  async function copySelected(){
    if(!results)return;const sections=new Map<string,string>();
    for(const index of chosen){const hit=results.hits[index];for(const section of hit.source.sections)sections.set(hit.document_id+":"+section.id,hit.source.name+" · "+section.id+"\n"+section.text);}
    try{await navigator.clipboard.writeText([...sections.values()].join("\n\n"));setCopied(true);}catch{setError("The selected text could not be copied. Select and copy the visible source text instead.");}
  }
  const queryForm = (
    <form className="flex gap-2" onSubmit={event => {
      event.preventDefault();
      event.stopPropagation();
      if (canSearch) void search();
    }}>
      <Input
        aria-label="What are you looking for?"
        autoFocus={embedded}
        className="h-8 min-w-0 flex-1"
        disabled={!!busy && busy !== searchingLabel}
        value={query}
        maxLength={400}
        onChange={event => { reset(); setQuery(event.target.value); }}
        placeholder="Search in selected documents"
      />
      <Button type="submit" size="sm" aria-label="Search selected documents" disabled={!canSearch}>
        {embedded && <Search aria-hidden="true" />} Search
      </Button>
    </form>
  );

  const modelPicker = searchModels.length > 1 && <FrontSelect ariaLabel="Document search model" value={currentModel?.id ?? ""}
    className={embedded ? "h-7 text-xs" : undefined}
    options={searchModels.map(model => ({ value: model.id, label: model.name }))}
    onValueChange={value => { reset(); setPreferredModel(value); }} disabled={!!busy} />;

  const progress = busy && (
    <div className="flex items-center justify-between gap-2 text-xs text-muted-foreground">
      <span role="status">{busy}</span>
      {(busy === searchingLabel || busy === indexingLabel) && (
        <Button type="button" variant="ghost" size="xs" onClick={() => {
          reset();
          setError("Operation stopped. Completed documents stay in the library.");
          void cache.invalidateQueries({ queryKey: localDocumentsKey });
        }}>Stop</Button>
      )}
    </div>
  );

  const messages = (
    <>
      {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
      {!installed && !models.isLoading && (
        <div className="rounded-xl bg-muted p-3 text-sm">
          <p>{embedded
            ? "Install a local embedding model to index and search documents."
            : "Enable document search on this Mac. Your chat draft is preserved while the model downloads."}</p>
          <LocalModelControl id="bge-small-zh" />
        </div>
      )}
    </>
  );

  const librarySection = (
    <section id={documentOptionsId} aria-label="Local document library" hidden={!embedded && options !== "documents"}
      className={embedded ? "flex flex-col gap-2 px-3 py-3 @min-[690px]/documents:min-h-56 @min-[690px]/documents:flex-1" : "space-y-3"}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="text-sm font-semibold">
          {projectId ? "Searchable project materials" : "Your local library"}
          {embedded && library.data && <span className="ml-2 font-normal tabular-nums text-muted-foreground">{library.data.length}</span>}
        </h3>
        <FileInput ref={upload} multiple aria-label="Choose local documents" className="sr-only" tabIndex={-1} disabled={!!busy || !installed || Boolean(projectId)} onChange={event => {
          void add(Array.from(event.target.files ?? []));
          event.target.value = "";
        }} />
        {!projectId && <Button type="button" variant="outline" size={embedded ? "xs" : "sm"} disabled={!!busy || !installed}
          aria-label="Add documents" onClick={() => upload.current?.click()}>
          {embedded ? <><Plus aria-hidden="true" /> Add</> : "Add documents"}
        </Button>}
      </div>
      <p className="text-xs text-muted-foreground">{embedded
        ? projectId ? "Cove indexes these materials locally as you search." : "Text, code or PDF · 4 MiB each · 32 files max"
        : projectId
          ? "Select materials marked Search when needed. Cove builds their indexes on this Mac as you search."
          : "Text, code, or PDF. Files can be up to 4 MiB each, with up to 32 in the library."}</p>
      {!projectId && ocrReady && <label className={embedded ? "flex items-center gap-2 text-xs" : "flex items-center gap-2 text-sm"}>
        <Checkbox checked={scanPDF} onCheckedChange={value => setScanPDF(value === true)} disabled={!!busy} />
        Run OCR on imported PDFs
      </label>}
      {library.isError && <p role="alert" className="text-sm text-destructive">The local library could not be loaded.</p>}
      {library.isLoading && <p role="status">Loading local documents…</p>}
      {embedded && !!library.data?.length && (
        <div className="flex items-center justify-between border-t border-border pt-1 text-xs text-muted-foreground">
          <span>{selected.length} of 4 selected</span>
          <Button type="button" size="xs" variant="ghost" disabled={!selected.length || !!busy}
            onClick={() => { reset(); setSelected([]); }}>Clear selection</Button>
        </div>
      )}
      {!library.isLoading && library.data?.length === 0 && (
        <p className="rounded-xl border border-dashed border-border p-3 text-sm text-muted-foreground">
          {projectId ? "Add project materials in the project editor and choose Search when needed." : "Add a document to begin."}
        </p>
      )}
      <ul className={embedded
        ? "-mx-1 max-h-48 min-h-0 overflow-y-auto @min-[690px]/documents:max-h-none @min-[690px]/documents:flex-1"
        : "grid gap-2"}>
        {library.data?.map(item => {
          const mismatch = Boolean(item.model_sha256 && currentModel?.sha256 && item.model_sha256 !== currentModel.sha256);
          return (
          <li key={item.id} data-selected={selected.includes(item.id)} className={embedded
            ? "flex min-w-0 flex-wrap items-start gap-1.5 rounded-md p-1.5 hover:bg-muted data-[selected=true]:bg-accent"
            : "flex min-w-0 flex-wrap items-start gap-2 rounded-xl border border-border p-3"}>
            <label className="flex min-w-24 flex-1 cursor-pointer items-start gap-2">
              <Checkbox className="mt-0.5 shrink-0" checked={selected.includes(item.id)} disabled={!!busy || (selected.length >= 4 && !selected.includes(item.id))} onCheckedChange={() => scope(item.id)} />
              <span className="min-w-0">
                <strong className={embedded ? "block truncate text-[13px] font-medium" : "block truncate text-sm font-medium"} title={item.name}>{item.name}</strong>
                <span className="block text-xs text-muted-foreground">
                  {item.characters.toLocaleString()} {embedded ? "chars" : "characters"} · {mismatch ? "Indexed with another model" : item.needs_reindex
                    ? "PDF text update available"
                    : item.chunks ? embedded ? `${item.chunks} ${item.chunks === 1 ? "passage" : "passages"}` : `${item.chunks} indexed chunks` : "Needs indexing"}
                </span>
              </span>
            </label>
            {(!item.chunks || item.needs_reindex || mismatch || repair.includes(item.id)) && <Button type="button" variant="outline" size={embedded ? "xs" : "sm"} disabled={!!busy || !installed} onClick={() => reindex(item.id)}>{mismatch ? "Index with selected model" : "Index again"}</Button>}
            {!projectId && <Button type="button" variant="ghost" size={embedded ? "icon-xs" : "sm"} disabled={!!busy}
              aria-label={`Delete document: ${item.name}`} onClick={() => setRemove(item.id)}>
              {embedded ? <Trash2 aria-hidden="true" className="text-muted-foreground" /> : "Delete"}
            </Button>}
            {remove === item.id && (
              <div className="basis-full rounded-lg bg-muted p-3 text-sm">
                <p>Delete this library copy and its index? Snapshots already saved in chats are kept.</p>
                <div className="mt-2 flex flex-wrap gap-2">
                  <Button type="button" variant="destructive" size="sm" disabled={!!busy} onClick={() => void work("Deleting document…", async ({signal,isCurrent}) => {
                    await removeLocalDocument(item.id, signal);
                    if (!isCurrent()) return;
                    clearResults();
                    setSelected(current => current.filter(id => id !== item.id));
                    setRemove(undefined);
                  })}>Delete library copy</Button>
                  <Button type="button" variant="ghost" size="sm" disabled={!!busy} onClick={() => setRemove(undefined)}>Keep document</Button>
                </div>
              </div>
            )}
          </li>
        ); })}
      </ul>
    </section>
  );

  const filters = (
    <section id={filterOptionsId} aria-label="Filters" hidden={!embedded && options !== "filters"}
      className={embedded ? "shrink-0 border-t border-border p-3 text-xs" : "rounded-xl border border-border p-3 text-sm"}>
      {embedded ? <h3 className="mb-2 text-[13px] font-semibold">Filters</h3> : <>
        <label className="flex items-center gap-2">
          <Checkbox checked={mode === "approximate"} disabled={mode === "hybrid" || (!!busy && busy !== searchingLabel)}
            onCheckedChange={value => { reset(); setMode(value === true ? "approximate" : "semantic"); }} />
          Approximate vector search
        </label>
        <p className="mb-3 mt-1 text-xs text-muted-foreground">{mode === "hybrid"
          ? "Turn off Hybrid search to use approximate search."
          : "Builds a local INT8 index for documents with more than 96 passages. It may miss some matches."}</p>
      </>}
      {rankerReady && <label className="mb-3 flex items-center gap-2"><Checkbox checked={rerank} disabled={!!busy}
        onCheckedChange={v => {reset(); setRerank(v === true);}} />
        {embedded ? "Rerank up to 20 passages with Qwen3" : "Rerank up to 20 passages with Qwen3 on this Mac"}
      </label>}
      <label className={embedded ? "grid gap-1" : "grid gap-2"}>
        {embedded
          ? <span className="flex items-center justify-between">Minimum similarity<span className="tabular-nums">{minimum.toFixed(2)}</span></span>
          : "Minimum similarity · " + minimum.toFixed(2)}
        <Slider aria-label="Minimum similarity" min={0} max={1} step={0.05} value={minimum} disabled={!!busy} onValueChange={value => { reset(); setMinimum(value); }} />
        <span className="text-xs text-muted-foreground">{embedded
          ? mode === "hybrid" ? "The cutoff applies even to exact matches." : "Raise the cutoff to hide weaker matches."
          : mode === "hybrid"
            ? "Hybrid search ranks passages by meaning and keywords. It filters by similarity first, even for exact matches."
            : "Similarity ranks passages by closeness to your query. Raise the cutoff to hide weaker matches."}</span>
      </label>
    </section>
  );

  const literal = embedded && results ? literalPattern(query.trim()) : undefined;
  const matches = results && (
    <section aria-label="Local search results" className={embedded ? "grid min-w-0 gap-1 text-sm" : "grid min-w-0 gap-2"}>
      <h3 aria-live="polite" className="text-sm font-semibold">
        {results.hits.length} {results.hits.length === 1 ? "result" : "results"}
        <span className="ml-2 text-xs font-normal text-muted-foreground">{results.elapsed_ms} ms</span>
      </h3>
      {results.hybrid_unavailable && <p role="status">Hybrid search unavailable. Used semantic search instead.</p>}
      {results.approximate_unavailable && <p role="status">Approximate search unavailable for some documents. Searched those documents in full.</p>}
      {results.applied_mode === "approximate" && <p className="text-xs text-muted-foreground">HNSW selected candidates for larger documents. Scores show original similarity.</p>}
      {mode === "approximate" && results.applied_mode === "semantic" && !results.approximate_unavailable && (
        <p role="status">Each document has 96 passages or fewer. Searched all passages.</p>
      )}
      {results.reranked && <p className="text-xs text-muted-foreground">Ordered by Qwen3 Reranker. Scores show original similarity.</p>}
      {results.applied_mode === "hybrid" && !results.reranked && results.hits.length > 0 && (
        <p className="text-xs text-muted-foreground">Ranked by meaning and keywords. Scores show original similarity.</p>
      )}
      {results.rerank_unavailable && <p role="status">Reranking unavailable. {results.applied_mode === "hybrid" ? "Showing hybrid results." : "Showing results by similarity."}</p>}
      {results.hits.length === 0 && <p role="status" className="text-sm text-muted-foreground">No passages meet the current similarity filter. Lower the minimum or try a more specific question.</p>}
      {results.hits.map((hit, index) => (
        <DocumentSearchResult
          key={hit.document_id + ":" + hit.ordinal}
          hit={hit}
          literal={literal}
          embedded={embedded}
          hybrid={results.applied_mode === "hybrid"}
          checked={chosen.includes(index)}
          disabled={!!busy}
          select={() => {
            setChosen(current => current.includes(index) ? current.filter(value => value !== index) : [...current, index]);
            setCopied(false);
          }}
          preview={() => setPreview(hit.source)}
        />
      ))}
      {results.hits.length > 0 && (
        <p className="text-xs text-muted-foreground">{onUseSources
          ? "Only selected original sections are attached. Your model receives them with other relevant context when you send."
          : "Open a conversation to use selected results in chat."}</p>
      )}
    </section>
  );

  const actions = !!results?.hits.length && (
    <footer className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-t border-border px-3 py-2 sm:px-5">
      <span role="status" className="text-xs text-muted-foreground">{chosen.length} {chosen.length === 1 ? "passage" : "passages"} selected</span>
      <div className="flex flex-wrap gap-2">
        <Button type="button" variant="outline" size="sm" aria-label="Copy selected text" disabled={!canUseSelection} onClick={() => void copySelected()}>
          {copied ? "Copied" : "Copy text"}
        </Button>
        {onUseSources && <Button type="button" size="sm" aria-label="Use selected results in chat" disabled={!canUseSelection} onClick={() => void attach()}>Add to chat</Button>}
      </div>
      {copied && <p role="status" className="sr-only">Selected source text copied.</p>}
    </footer>
  );

  const citedSections = preview && <DocumentPreview document={preview} onClose={() => setPreview(undefined)} />;

  if (embedded) {
    const empty = selected.length === 0
      ? "Select up to four documents to search their text."
      : query.trim()
        ? "Run the search to see matching passages and citations."
        : "Enter a question, phrase or identifier to find passages.";
    return (
      <section aria-label={title} className="@container/documents flex min-h-0 min-w-0 flex-1 flex-col">
        <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain @min-[690px]/documents:grid @min-[690px]/documents:grid-cols-[290px_minmax(0,1fr)] @min-[690px]/documents:grid-rows-[minmax(0,1fr)] @min-[690px]/documents:overflow-hidden">
          <aside className="flex min-w-0 flex-col border-b border-border bg-muted/20 @min-[690px]/documents:overflow-y-auto @min-[690px]/documents:border-r @min-[690px]/documents:border-b-0">
            {librarySection}
            {filters}
          </aside>
          <div className="flex min-w-0 flex-col @min-[690px]/documents:overflow-y-auto">
            <header className="shrink-0 space-y-2 border-b border-border px-3 py-3 sm:px-5">
              {queryForm}
              <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
                <div role="group" aria-label="Document search mode" className="flex flex-wrap items-center gap-1">
                  {modes.map(([value, label, description]) => (
                    <Button key={value} type="button" variant="ghost" size="xs" title={description}
                      aria-pressed={mode === value}
                      className="h-7 px-2 text-xs font-medium text-muted-foreground aria-pressed:bg-accent aria-pressed:text-primary"
                      disabled={!!busy && busy !== searchingLabel}
                      onClick={() => { if (mode !== value) { reset(); setMode(value); } }}>
                      {label}
                    </Button>
                  ))}
                </div>
                {searchModels.length > 1 ? <div className="min-w-0 max-w-full">{modelPicker}</div> : currentModel && (
                  <span className="min-w-0 truncate text-xs text-muted-foreground" title="Document search model">
                    {currentModel.name || currentModel.id}
                  </span>
                )}
              </div>
              <p className="text-xs text-muted-foreground">{modes.find(([value]) => value === mode)?.[2]}</p>
              {progress}
            </header>
            <div ref={searchBody} role="region" aria-label="Document search content" tabIndex={0}
              className="min-h-24 min-w-0 flex-1 space-y-3 px-3 py-3 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring sm:px-5 @min-[690px]/documents:overflow-y-auto @min-[690px]/documents:overscroll-contain">
              {messages}
              {!results && !busy && !error && installed && !library.isLoading && !library.isError && (
                <p className="text-sm text-muted-foreground">{empty}</p>
              )}
              {matches}
            </div>
            {actions}
          </div>
        </div>
        {citedSections}
      </section>
    );
  }

  return (
    <>
      <Dialog open onClose={onClose} label={title} className="fixed inset-0 z-80 flex items-center justify-center p-2 sm:p-4">
        <DialogOverlay />
        <DialogContent className="flex max-h-full w-full max-w-3xl flex-col overflow-hidden rounded-2xl [@media(max-height:300px)]:overflow-y-auto">
          <header className="shrink-0 space-y-2 border-b border-border px-3 py-3 sm:px-5">
            <div className="flex items-center justify-between gap-2">
              <h2 className="min-w-0 flex-1 text-base font-semibold sm:text-lg">{title}</h2>
              {studio?.openSearchPage && !busy && (
                <Button type="button" variant="ghost" size="icon-sm" aria-label="Open search page" title="Open search page" onClick={() => {
                  onClose();
                  studio.openSearchPage?.({
                    source: projectId ? "project" : "documents", query, model: currentModel?.id, selected, mode, minimum, rerank,
                  });
                }}>
                  <Maximize2 aria-hidden="true" />
                </Button>
              )}
              <Button type="button" variant="ghost" size="sm" onClick={onClose}>Close</Button>
            </div>
            {queryForm}
            <div className="flex flex-wrap items-center gap-2">
              <Button type="button" variant="outline" size="xs" aria-expanded={options === "documents"} aria-controls={documentOptionsId} onClick={() => showOptions("documents")}>
                Documents
              </Button>
              <span className="text-xs text-muted-foreground">{selected.length} of 4 selected</span>
              <Button type="button" variant="outline" size="xs" aria-expanded={options === "filters"} aria-controls={filterOptionsId} onClick={() => showOptions("filters")}>
                {minimum > 0 ? `Filters · ${minimum.toFixed(2)}` : "Filters"}
                {mode === "approximate" && " · Approximate"}
              </Button>
              <label className="flex items-center gap-1.5 text-xs" title="Combine meaning with keywords in English, Chinese and Japanese, including codes and numbers.">
                <Checkbox checked={mode === "hybrid"} disabled={!!busy && busy !== searchingLabel}
                  onCheckedChange={value => { reset(); setMode(value === true ? "hybrid" : "semantic"); }} />
                Hybrid search
              </label>
              {modelPicker}
            </div>
            {progress}
          </header>
          <div ref={searchBody} role="region" aria-label="Document search content" tabIndex={0} className="min-h-0 min-w-0 flex-1 space-y-4 overflow-y-auto overscroll-contain px-3 py-3 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring sm:px-5 [@media(max-height:300px)]:flex-none [@media(max-height:300px)]:overflow-visible">
            {messages}
            {librarySection}
            {filters}
            {matches}
          </div>
          {actions}
        </DialogContent>
      </Dialog>
      {citedSections}
    </>
  );
}
