import { cn } from "@/lib/utils";
import { LoadingStatus } from "@/components/ui/loading-status";
import { Checkbox } from "@/components/ui/checkbox";
import { Textarea } from "@/components/ui/textarea";
import { Disclosure, DisclosureTrigger, DisclosureContent } from "@/components/ui/disclosure";
import { useEffect, useRef, useState } from "react";
import { Play, Save } from "lucide-react";
import { useQueryClient } from "@tanstack/react-query";
import type { CloudSpeechProfile, SpeechConfiguration, SpeechModel, SpeechProfile, SpeechProviderId, SpeechSettings } from "@cove/api-contract";
import { useSpeechConfiguration } from "@/api/hooks/useSpeech";
import { getSpeechConfiguration, saveSpeechSettings } from "@/api/speech";
import { speechKey } from "@/api/queryKeys";
import { Button } from "@/components/ui/button";
import { useLocalSpeech, SpeechPlaybackControls } from "@/components/chat/LocalSpeech";
import { FrontSelect } from "@/components/ui/front-select";
import { CloudSpeechSettings, SpeechDestinations, type InvalidVoiceInputs } from "./CloudSpeechSettings";
import { SpeechPlaybackSettings, SpeechUsageDetails } from "./SpeechPlaybackSettings";
import { SpeechVoiceLibrary } from "./SpeechVoiceLibrary";
import { Slider } from "@/components/ui/slider";

function localSample(model?: SpeechModel) {
  if (model?.languages.includes("ja")) return "\u3053\u3093\u306b\u3061\u306f\u3002\u4eca\u65e5\u306f\u3044\u3044\u5929\u6c17\u3067\u3059\u306d\u3002\u5348\u5f8c\u306f\u4eac\u90fd\u306e\u56f3\u66f8\u9928\u3067\u672c\u3092\u8aad\u307f\u307e\u3059\u3002";
  if (model?.languages.includes("zh")) return "\u4f60\u597d\uff0c\u8fd9\u662f Cove \u7684\u672c\u5730\u6717\u8bfb\u3002\u4f60\u53ef\u4ee5\u9009\u62e9\u559c\u6b22\u7684\u58f0\u97f3\uff0c\u8c03\u6574\u8bed\u901f\u3002";
  return "Hello, this is Cove reading on your Mac. Choose a voice and a comfortable reading pace.";
}

function clearSpeechApproval(settings: SpeechSettings, id: SpeechProviderId, resetManual: boolean): SpeechSettings {
  const profile = settings.cloud_profiles?.[id];
  const next = {...settings};
  if (settings.provider === id && settings.auto_read) next.auto_read = "off";
  if (profile) {
    const updated = {...profile};
    if (resetManual) delete updated.skip_answer_confirmation;
    delete updated.auto_read_approved;
    next.cloud_profiles = {...settings.cloud_profiles, [id]: updated};
  }
  return next;
}

function switchDestination(settings: SpeechSettings, id: SpeechProviderId | "") {
  const next = settings.provider ? clearSpeechApproval(settings, settings.provider, false) : {...settings};
  if (next.auto_read) next.auto_read = "off";
  next.provider = id || undefined;
  return next;
}

export function SpeechSettingsPanel({onDiscover,initialModelId,active=true,selectionRevision=0}:{onDiscover:()=>void;initialModelId?:string;active?:boolean;selectionRevision?:number}){
  const configuration=useSpeechConfiguration();const cache=useQueryClient();const speech=useLocalSpeech();
  const [draft,setDraft]=useState<SpeechSettings>();const speechRef=useRef(speech);speechRef.current=speech;
  const [editing,setEditing]=useState(initialModelId??"");const [preview,setPreview]=useState<string>();
  const [saving,setSaving]=useState(false);const [feedback,setFeedback]=useState<{error:boolean;text:string}>();
  const [invalid, setInvalid] = useState<InvalidVoiceInputs>({});
  const [keyBusy, setKeyBusy] = useState(false);
  const hasInvalidVoice = Object.keys(invalid).length > 0;
  const baseline=useRef<SpeechSettings | undefined>(undefined);const draftRef=useRef(draft);draftRef.current=draft;
  const dirty=hasInvalidVoice || Boolean(draft&&JSON.stringify(draft)!==JSON.stringify(baseline.current));const dirtyRef=useRef(dirty);dirtyRef.current=dirty;
  useEffect(()=>{if(configuration.data&&!dirtyRef.current){baseline.current=structuredClone(configuration.data.settings);setDraft(structuredClone(configuration.data.settings));}},[configuration.data]);
  const loaded = !!configuration.data;
  useEffect(() => {
    if (initialModelId && loaded) {
      setEditing(initialModelId);
      setPreview(undefined);
      setInvalid({});
      setDraft(value => value?.provider ? switchDestination(value, "") : value);
    }
  }, [initialModelId, selectionRevision, loaded]);
  useEffect(()=>{if(!active&&speechRef.current?.playback?.kind==="preview")speechRef.current.stop();},[active]);
  useEffect(()=>()=>{if(speechRef.current?.playback?.kind==="preview")speechRef.current.stop();},[]);
  if(configuration.isLoading)return <LoadingStatus>Loading speech settings…</LoadingStatus>;
  if(configuration.isError)return <div role="alert" className="grid justify-items-start gap-3"><p>Speech settings could not be loaded.</p><Button variant="outline" onClick={()=>void configuration.refetch()}>Try again</Button></div>;
  if(!draft||!configuration.data)return null;
  const {models, providers = []} = configuration.data;
  const selected = draft.provider ?? "";
  const destination = providers.find(p => p.id === selected);
  const current = providers.find(p => p.id === baseline.current?.provider);
  const activeName = current?.name ?? "On this Mac";
  const cloud: CloudSpeechProfile | undefined = destination && (draft.cloud_profiles?.[destination.id] ?? {
    model_id: destination.models[0], voice_id: "", speed: 1,
  });
  const needsConsent = !!selected && !!draft.auto_read && draft.auto_read !== "off" && !cloud?.auto_read_approved;
  const ready = !keyBusy && !hasInvalidVoice && !needsConsent && (!selected || !!(destination?.configured && cloud && (!destination.voice_required || cloud.voice_id)));
  async function keyChanged(id: SpeechProviderId, configured: boolean) {
    const player = speechRef.current;
    if (baseline.current?.provider === id || player?.playback?.job?.provider === id || player?.playback?.kind === "preview") player?.stop();
    // A same-key check can preserve previously saved approvals. Verify with the
    // service and fall back to asking again if it cannot be reached.
    let refreshed: SpeechConfiguration | undefined;
    try { refreshed = await getSpeechConfiguration(); } catch { /* Keep the conservative reset below. */ }
    function reconcile(settings: SpeechSettings) {
      const revisions = refreshed?.settings.approval_revisions;
      const profile = refreshed?.settings.cloud_profiles?.[id];
      const retained = configured && revisions?.[id] === settings.approval_revisions?.[id] &&
        (revisions?.[id] || profile?.skip_answer_confirmation || profile?.auto_read_approved);
      let next = retained ? settings : clearSpeechApproval(settings, id, true);
      if (!revisions) return next;
      for (const provider of providers) {
        if (provider.id !== id && revisions[provider.id] !== settings.approval_revisions?.[provider.id]) {
          next = clearSpeechApproval(next, provider.id, true);
        }
      }
      return {...next, approval_revisions: revisions};
    }
    if (baseline.current) baseline.current = reconcile(baseline.current);
    setDraft(value => value && reconcile(value));
    setFeedback(undefined);
    cache.setQueryData<SpeechConfiguration>(speechKey, old => refreshed ?? (old && ({
      ...old, settings: clearSpeechApproval(old.settings, id, true),
      providers: old.providers?.map(item => item.id === id ? {...item, configured} : item),
    })));
  }
  function stopPreview() {
    if (speech?.playback?.kind === "preview") speech.stop();
  }
  const selectedId=editing||(draft.mode==="manual"?draft.model_id:"")||models.find(model=>model.installed)?.id||models[0]?.id;
  const model=models.find(model=>model.id===selectedId)??models[0];
  const profile=model?draft.profiles[model.id]:undefined;
  const sample = preview ?? localSample(model);
  function update(patch:Partial<SpeechSettings>){setFeedback(undefined);setDraft(value=>value?{...value,...patch}:value);}
  function updateProfile(patch:Partial<SpeechProfile>){if(!model||!profile)return;update({profiles:{...draft!.profiles,[model.id]:{...profile,...patch}}});}
  async function save() {
    if (!draft || !ready || saving) return;
    setSaving(true);
    setFeedback(undefined);
    speech?.stop();
    try {
      const submitted = structuredClone(draft);
      if (destination && cloud) (submitted.cloud_profiles ??= {})[destination.id] = {...cloud};
      // An unfinished setup on another provider must not block local preferences.
      for (const p of providers) {
        if (p.voice_required && submitted.cloud_profiles && !submitted.cloud_profiles[p.id]?.voice_id) {
          delete submitted.cloud_profiles[p.id];
          const previous = baseline.current?.cloud_profiles?.[p.id];
          if (previous) submitted.cloud_profiles[p.id] = {...previous};
        }
        const profile = submitted.cloud_profiles?.[p.id];
        if (profile && (p.id !== selected || !draft.auto_read || draft.auto_read === "off")) delete profile.auto_read_approved;
      }
      const result = await saveSpeechSettings(submitted);
      baseline.current = structuredClone(result.settings);
      const unchanged = draftRef.current === draft;
      cache.setQueryData<SpeechConfiguration>(speechKey, result);
      if (unchanged) setDraft(structuredClone(result.settings));
      setFeedback({error:false, text:unchanged ? "Speech settings saved." : "Speech settings saved. Your newer changes are not saved yet."});
    } catch (error) {
      setFeedback({error:true, text:error instanceof Error ? error.message : "Speech settings could not be saved."});
    } finally { setSaving(false); }
  }
  const modelOption=(id:string,name:string,installed:boolean)=>({value:id,label:name+(installed?"":" · Not installed")});
  return <section aria-label="Speech settings" className="grid min-w-0 gap-5">
    <header>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="text-xl font-semibold">Speech</h2>
        <span className="rounded-full bg-muted px-2.5 py-1 text-xs font-medium">{current && !current.configured ? "Key required" : "Active"} · {activeName}</span>
      </div>
      <p className="mt-1.5 text-xs leading-relaxed text-muted-foreground">Choose how Cove reads answers and debate turns aloud.</p>
    </header>
    {providers.length > 0 && <SpeechDestinations providers={providers} selected={selected} onSelect={provider => {
      if (provider === selected) return;
      stopPreview();
      setInvalid({});
      update(switchDestination(draft, provider));
    }} />}
    {destination && cloud && <CloudSpeechSettings key={destination.id} provider={destination} profile={cloud}
      settings={draft} active={active} invalid={invalid} setInvalid={value => {setInvalid(value); setFeedback(undefined);}}
      keyBusy={keyBusy || saving} setKeyBusy={setKeyBusy} onKeyChange={keyChanged}
      onPresetsChange={presets => update({presets})}
      onChange={profile => update({cloud_profiles: {...draft.cloud_profiles, [destination.id]: profile}})} />}
    {!selected && <>
    <p className="text-xs leading-relaxed text-muted-foreground">Local voices work offline once installed. Your text stays on this Mac.</p>
    {!models.some(item=>item.installed)&&<div className="grid justify-items-start gap-2 rounded-xl border border-dashed border-border p-4"><p className="text-sm font-medium">Start with a local voice</p><p className="text-xs text-muted-foreground">Download an English, Chinese, or Japanese speech model, then choose its voice here.</p><Button size="sm" onClick={onDiscover}>Find speech models in Discover</Button></div>}
    <FrontSelect label="Reading model" ariaLabel="Reading model" value={draft.mode==="auto"?"auto":draft.model_id} onValueChange={value=>{if(value!=="auto"){setEditing(value);setPreview(undefined);}update(value==="auto"?{mode:"auto"}:{mode:"manual",model_id:value});}} options={[{value:"auto",label:"Automatic · English, Chinese, or Japanese"},...models.map(item=>modelOption(item.id,item.name,item.installed))]}/>
    {draft.mode==="auto"&&<div className="grid gap-3 rounded-xl border border-border p-3 sm:grid-cols-2">{([['en','English',draft.english_model_id],['zh','Chinese',draft.chinese_model_id]] as const).map(([language,label,value])=><FrontSelect key={language} label={label} ariaLabel={`${label} reading model`} value={value} onValueChange={value=>update(language==="en"?{english_model_id:value}:{chinese_model_id:value})} options={[{value:"",label:"Choose an installed model automatically"},...models.filter(item=>item.languages.includes(language)).map(item=>modelOption(item.id,item.name,item.installed))]}/>)}</div>}
    {model&&profile&&<div className="grid gap-4 rounded-xl border border-border p-4">
      <FrontSelect label="Voice options for" ariaLabel="Voice options for" value={model.id} onValueChange={value=>{setEditing(value);setPreview(undefined);}} options={models.map(item=>modelOption(item.id,item.name,item.installed))}/>
      <div className="flex flex-wrap items-center justify-between gap-2"><h5 className="text-sm font-semibold">{model.name}</h5><span className="text-xs text-muted-foreground">{model.installed?"Installed locally":"Download required"}</span></div>
      <FrontSelect label="Voice" ariaLabel="Speech voice" value={profile.voice_id} onValueChange={value=>updateProfile({voice_id:value})} options={model.voices.map(voice=>({value:voice.id,label:voice.name}))} searchable={model.voices.length>12} searchPlaceholder="Search voices" emptyText="No matching voices"/>
      <label className="grid gap-2 text-xs font-medium"><span className="flex items-center justify-between">Reading speed<output>{profile.speed.toFixed(2)}×</output></span><Slider aria-label="Reading speed" min={0.5} max={2} step={0.05} value={profile.speed} onValueChange={value=>updateProfile({speed:value})}/></label>
      {model.engine==="pocket"&&<p className="text-xs text-muted-foreground">Speed changes playback. Downloaded audio keeps its original pace.</p>}
      {model.engine==="mili"&&<p className="text-xs text-muted-foreground">Mili TTS uses one CPU thread. Speed applies to playback and downloaded audio.</p>}
      {(model.engine==="melo"||model.engine==="pocket")&&<Disclosure className="text-xs"><DisclosureTrigger className="cursor-pointer font-medium">Model options</DisclosureTrigger><DisclosureContent>{model.engine==="melo"?<label className="mt-3 grid gap-2">Voice variation · {profile.noise_scale.toFixed(2)}<Slider aria-label="Voice variation" min={0.1} max={1} step={0.05} value={profile.noise_scale} onValueChange={value=>updateProfile({noise_scale:value})}/><span className="text-muted-foreground">Lower values make delivery more consistent.</span></label>:<label className="mt-3 grid gap-2">Temperature · {profile.temperature.toFixed(2)}<Slider aria-label="Speech temperature" min={0.1} max={1} step={0.05} value={profile.temperature} onValueChange={value=>updateProfile({temperature:value})}/><span className="text-muted-foreground">Keep 0.30 for the default voice behavior.</span></label>}</DisclosureContent></Disclosure>}
      <label className="grid gap-2 text-xs font-medium">Try this voice<Textarea aria-label="Voice preview text" rows={3} maxLength={400} value={sample} onChange={event=>setPreview(event.target.value)} className="w-full resize-y rounded-xl border border-input bg-muted/30 p-3 text-sm font-normal outline-none focus-visible:ring-2 focus-visible:ring-ring"/></label>
      <div className="flex flex-wrap gap-2"><Button size="sm" variant="outline" disabled={!model.installed||!model.runtime_ready||!sample.trim()||!speech} onClick={()=>speech?.preview({text:sample,model_id:model.id,profile,volume:draft.volume,threads:draft.threads})}><Play className="size-3.5" aria-hidden="true"/>Preview voice</Button>{!model.installed&&<Button size="sm" onClick={onDiscover}>Find this model in Discover</Button>}</div>
      {speech?.playback?.kind==="preview"&&<div className="rounded-xl bg-muted/40 p-3"><SpeechPlaybackControls/></div>}
    </div>}
    {model && profile && <SpeechVoiceLibrary settings={draft} modelId={model.id} destination="On this Mac" valid
      onChange={presets => update({presets})}
      canPreview={item => !!speech && !!sample.trim() && !!item.profile && models.some(m => m.id === item.model_id && m.installed && m.runtime_ready)}
      onPreview={item => {
        const target = models.find(m => m.id === item.model_id);
        if (item.profile && target) speech?.preview({text: preview ?? localSample(target), model_id: item.model_id,
          profile: item.profile, volume: draft.volume, threads: draft.threads});
      }}
      onUse={item => {
        if (!item.profile) return;
        stopPreview();
        setEditing(item.model_id);
        setPreview(undefined);
        update({mode: "manual", model_id: item.model_id, profiles: {...draft.profiles, [item.model_id]: item.profile}});
      }} />}
    </>}
    <div className="grid min-w-0 gap-4">
      <SpeechPlaybackSettings settings={draft} destination={destination} cloud={cloud} keyBusy={keyBusy} update={update} />
      <label className="grid gap-2 text-xs font-medium"><span className="flex justify-between">Volume<output>{Math.round(draft.volume*100)}%</output></span><Slider aria-label="Speech volume" min={0} max={1} step={0.05} value={draft.volume} onValueChange={value=>update({volume:value})}/></label>
      <label className="flex items-start gap-2 text-sm"><Checkbox  checked={draft.include_code} onCheckedChange={checked=>update({include_code:(checked === true)})} className="mt-0.5 "/><span>Include code in readings<span className="mt-1 block text-xs text-muted-foreground">Off by default. Markdown formatting, citation markers, and link addresses are skipped.</span></span></label>
      {!selected && <FrontSelect label="CPU usage" ariaLabel="Speech CPU usage" value={String(draft.threads)} onValueChange={value=>update({threads:Number(value)})} options={[{value:"1",label:"Low · 1 thread"},{value:"2",label:"Balanced · 2 threads"},{value:"4",label:"Faster · 4 threads"}]}/>}
    </div>
    <SpeechUsageDetails usage={configuration.data.usage} providers={providers} />
    <p className="text-xs leading-relaxed text-muted-foreground">Starting a reading stops the previous one. Cove keeps audio temporarily unless you download it.</p>
    <div className={cn("flex flex-wrap items-center justify-end gap-2 border-t border-border bg-card py-3",
      (dirty || !!feedback) && "sticky -bottom-4 z-10 -mx-4 px-4 md:-bottom-6 md:-mx-8 md:px-8")}>
      {feedback && <p role={feedback.error ? "alert" : "status"}
        className={cn("mr-auto text-xs", feedback.error ? "text-destructive" : "text-primary")}>{feedback.text}</p>}
      {!selected && !dirty && !feedback && <Button className="mr-auto" variant="ghost" size="sm" onClick={onDiscover}>Discover speech models</Button>}
      {dirty && !feedback && <span className="mr-auto hidden text-xs text-muted-foreground sm:inline">
        {keyBusy ? "Updating key…" : hasInvalidVoice ? "Check the voice ID." : needsConsent ? "Approve automatic reading to continue."
          : ready ? "Unsaved changes" : destination?.configured ? "Choose a default voice to continue." : "Connect a provider to continue."}
      </span>}
      {dirty && <Button variant="ghost" size="sm" disabled={saving} onClick={() => {
        stopPreview();
        setInvalid({});
        setEditing(initialModelId ?? "");
        setDraft(structuredClone(baseline.current));
        setFeedback(undefined);
      }}>Discard changes</Button>}
      <Button size="sm" disabled={!dirty || !ready || saving} onClick={() => void save()}>
        <Save className="size-3.5" aria-hidden="true"/>{saving ? "Saving…" : "Save speech settings"}
      </Button>
    </div>
  </section>;
}
