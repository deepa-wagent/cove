import { useCallback, useContext, useEffect, useLayoutEffect, useState } from "react";
import { ArrowUpRight, Lightbulb } from "lucide-react";
import type { PreparedWebSource } from "@cove/api-contract";
import { Button } from "@/components/ui/button";
import { useLocalModels } from "@/api/hooks/useLocalModels";
import { LocalModelActions, type LocalModelInventory } from "./LocalModelControl";
import { LocalModelMemory } from "./LocalModelMemory";
import { LocalDocumentsDialog } from "./LocalDocumentsDialog";
import { LocalFileToolsDialog } from "./LocalFileToolsDialog";
import { isLocalFileTool, localFileTools, type LocalFileSelection } from "@/lib/local-file-tools";
import { LocalModelDiscovery } from "./LocalModelDiscovery";
import { SpeechSettingsPanel } from "./SpeechSettingsPanel";
import { coveIntentModel, installedOnlyMemoryGB, localModelCatalog, modelWeightLabel } from "@/lib/local-model-catalog";
import { useIntentModel } from "@/api/hooks/useIntentModel";
import { IntentModelControls } from "./IntentModelSettings";
import { LocalSettingsView } from "./settings-navigation";

type LocalEntry = {tab:"installed"|"discover"|"speech";purpose?:"speak"|"vision"|"image_generation";modelId?:string};
type PanelProps = {entry?:LocalEntry;manage?:boolean;onUseSources?:(sources:PreparedWebSource[])=>boolean;onUseChat?:(modelId:string)=>Promise<boolean|undefined>};
export function LocalModelsPanel(props: PanelProps) {
  return props.manage ? <ManagedLocalModelsPanel {...props} /> : <LocalModelDiscovery {...props} />;
}

function ManagedLocalModelsPanel(props: PanelProps) {
 const { model: intent } = useIntentModel();
 // Keep one status subscription while filters hide or restore model cards.
 const models = useLocalModels();
 const view = useContext(LocalSettingsView);
 const selectView = view?.select;
 const [modelTab, setModelTab] = useState<LocalEntry["tab"]>(
   view && props.entry?.tab === "speech" ? "installed" : props.entry?.tab ?? "installed",
 );
 const tab = view?.speech ? "speech" : modelTab;
 const [discovered,setDiscovered]=useState(props.entry?.tab==="discover");
 const [speechVisited, setSpeechVisited] = useState(tab === "speech");
 const [speechModel,setSpeechModel]=useState(props.entry?.modelId);
 // Explicit requests may select the same model again after editing another model in the retained panel.
 const [speechSelectionRevision,setSpeechSelectionRevision]=useState(0);
 const [request,setRequest]=useState<{purpose?:"speak"|"vision"|"image_generation"}|undefined>(props.entry);
 const selectTab = useCallback((value: LocalEntry["tab"]) => {
   // Returning from the separate Speech tab restores Installed or Discover.
   if (!selectView || value !== "speech") setModelTab(value);
   selectView?.(value === "speech" ? "speech" : "local-models");
   if (value === "discover") setDiscovered(true);
 }, [selectView]);
 useLayoutEffect(() => {
   const entry = props.entry;
   if (!entry) return;
   selectTab(entry.tab);
   setSpeechModel(entry.modelId);
   if (entry.tab === "speech" && entry.modelId) setSpeechSelectionRevision(value => value + 1);
   setRequest(entry);
 }, [props.entry, selectTab]);
 useEffect(() => {
   if (tab === "speech") setSpeechVisited(true);
 }, [tab]);
 function useSpeech(modelId: string) {
   setSpeechSelectionRevision(value => value + 1);
   setSpeechModel(modelId);
   selectTab("speech");
 }
 function discoverSpeech() {
   setRequest({ purpose: "speak" });
   selectTab("discover");
 }
 const speechPage = view && tab === "speech";
 return <section aria-label={speechPage ? undefined : "On this Mac"} className="grid min-w-0 gap-5">
  {!speechPage && <header className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
    <h3 className="text-xl font-semibold">On this Mac</h3>
    <div className="flex flex-wrap items-center gap-1">
      <div className="flex gap-1 rounded-xl bg-muted/50 p-1" role="group" aria-label="Local capability views">
        {(["installed", "discover", "speech"] as const).map(value => view && value === "speech" ? null :
          <Button key={value} size="sm" variant={tab === value ? "secondary" : "ghost"}
            aria-pressed={tab === value} onClick={() => selectTab(value)}>
            {value === "installed" ? "Installed" : value === "discover" ? "Discover" : "Speech"}
          </Button>
        )}
      </div>
      {view && <Button size="sm" variant="ghost" className="gap-1 px-2 text-primary" onClick={() => selectTab("speech")}>
        Speech <ArrowUpRight aria-hidden="true" />
      </Button>}
    </div>
    <p className="w-full text-xs leading-relaxed text-muted-foreground">Choose which models to download and run on this Mac.</p>
  </header>}
  {tab !== "speech" && models.isLoading && <p role="status">Loading local models…</p>}
  {tab !== "speech" && models.isError && (
    <div className="flex flex-wrap items-center justify-between gap-2">
      <p role="alert" className="text-sm text-destructive">Local model status could not be loaded.</p>
      <Button size="sm" variant="outline" disabled={models.isFetching} onClick={() => void models.refetch()}>
        Retry loading models
      </Button>
    </div>
  )}
  {tab === "installed" && <>
    <article aria-label={coveIntentModel.name} className="grid gap-3 rounded-xl border border-border p-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h4 className="flex items-center gap-2 font-semibold">
          <Lightbulb aria-hidden="true" className="size-4 text-primary" />
          {coveIntentModel.name}
        </h4>
        <span className="text-xs text-muted-foreground">
          {intent?.installed ? `Installed · Revision ${intent.revision}` : `Optional · ${modelWeightLabel(coveIntentModel)}`}
        </span>
      </div>
      <LocalModelMemory gb={coveIntentModel.recommendedMemoryGB} />
      <IntentModelControls />
    </article>
    <InstalledCapabilities {...props} models={models} intentInstalled={!!intent?.installed} onUseSpeech={useSpeech} onDiscover={()=>selectTab("discover")}/>
  </>}
  {discovered&&<div hidden={tab!=="discover"}><LocalModelDiscovery {...props} inventory={models} onUseSpeech={useSpeech} request={request}/></div>}
  {(speechVisited || tab === "speech") && <div className="min-w-0" hidden={tab !== "speech"}>
    <SpeechSettingsPanel active={tab === "speech"}
      initialModelId={speechModel} selectionRevision={speechSelectionRevision} onDiscover={discoverSpeech} />
  </div>}
 </section>;
}
function InstalledCapabilities({ models, onUseChat, onUseSources, onDiscover, onUseSpeech, intentInstalled }: PanelProps & {
  models: LocalModelInventory;
  intentInstalled: boolean;
  onDiscover: () => void;
  onUseSpeech: (id: string) => void;
}) {
 const [documents,setDocuments]=useState<string>();const [using,setUsing]=useState(false);const [error,setError]=useState("");
 const [fileTool, setFileTool] = useState<LocalFileSelection>();
 async function useChat(modelId:string){setUsing(true);setError("");try{if(!await onUseChat?.(modelId))setError("The local chat target is not ready yet. Try again after its catalog loads.");}catch{setError("The local chat model could not be selected. Try again.");}finally{setUsing(false);}}
 const installed=models.data?.filter(model=>model.state==="installed" || model.state==="downloading" || model.state==="failed")??[];
 return <>
  {!models.isLoading&&!models.isError&&!installed.length&&!intentInstalled&&<div className="grid justify-items-start gap-3 rounded-xl border border-dashed border-border p-5"><h4 className="font-medium">More local models</h4><p className="text-sm text-muted-foreground">Download a model to create images, ask about a picture, read aloud, or chat offline.</p><Button onClick={onDiscover}>Discover local capabilities</Button></div>}
  {installed.map(model => {
    const entry = localModelCatalog.find(item => item.id === model.id);
    const search = model.role === "embedding" || model.id === "bge-small-zh";
    const tool = isLocalFileTool(model.role) ? model.role : undefined;
    return <article key={model.id} className="rounded-xl border border-border p-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h4 className="font-semibold">{model.id === "bge-small-zh" ? "Search your documents" : model.name}</h4>
        <span className="text-xs text-muted-foreground">{model.role === "chat" ? "Chat model" : model.role === "tts" ? "Speech tool" : model.role === "text_to_image" ? "Image generator" : "Tool"} · On this Mac</span>
      </div>
      <LocalModelMemory gb={entry?.recommendedMemoryGB ?? installedOnlyMemoryGB.get(model.id)} />
      <p className="mt-2 text-sm text-muted-foreground">{model.id === "bge-small-zh" ? "Find and preview original passages in selected documents. Search uses BGE Small Chinese." : entry?.limitation ?? "Experimental local model. Verify all outputs."}</p>
      <LocalModelActions inventory={models} id={model.id} onUse={tool ? () => setFileTool({ tool, initialModel: model.id }) : model.role === "tts" ? () => onUseSpeech(model.id) : search ? () => setDocuments(model.id) : model.role === "chat" && onUseChat ? () => void useChat(model.id) : undefined}
        useLabel={tool ? localFileTools[tool].title : model.role === "tts" ? "Speech settings" : search ? "Open document search" : "Use in this chat"} useDisabled={using} />
    </article>;
  })}
  {error&&<p role="alert" className="text-sm text-destructive">{error}</p>}
  {documents&&<LocalDocumentsDialog initialModel={documents} onClose={()=>setDocuments(undefined)} onUseSources={onUseSources}/>}
  {fileTool && <LocalFileToolsDialog {...fileTool} onClose={() => setFileTool(undefined)} />}
 </>;
}
