import { useEffect, useState, type ClipboardEvent } from "react";
import { Activity, ArrowUpRight, AudioLines, Check, CheckCircle2, Fish, KeyRound, Laptop, LoaderCircle, Pause, Play, RefreshCw, Trash2 } from "lucide-react";
import type { CloudSpeechProfile, CloudSpeechProvider, SpeechDiagnostic, SpeechPreset, SpeechProviderId, SpeechSettings } from "@cove/api-contract";
import { deleteSpeechKey, diagnoseSpeechProvider, loadSpeechVoices, saveSpeechKey, type SpeechVoice } from "@/api/speech";
import { SpeechPlaybackControls, useLocalSpeech } from "@/components/chat/LocalSpeech";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { ConfirmationDialog } from "@/components/ui/ConfirmationDialog";
import { Disclosure, DisclosureContent, DisclosureTrigger } from "@/components/ui/disclosure";
import { FrontSelect } from "@/components/ui/front-select";
import { Input } from "@/components/ui/input";
import { Slider } from "@/components/ui/slider";
import { TextLink } from "@/components/ui/text-link";
import { Textarea } from "@/components/ui/textarea";
import { cn } from "@/lib/utils";
import { primitivesStyles } from "@/styles/primitives";
import { SpeechVoiceLibrary } from "./SpeechVoiceLibrary";
import { looksLikeSpeechKey, parseSpeechVoice } from "./speech-voice-id";

const providerDetails = {
  elevenlabs: { icon: Pause, url: "https://elevenlabs.io/app/developers/api-keys", help: "Allow Voices read access and Text to Speech in ElevenLabs." },
  anytospeech: { icon: AudioLines, url: "https://anytospeech.com/integrations", help: "Use an AnyToSpeech integration key with tts:write and jobs:read access." },
  "fish-audio": { icon: Fish, url: "https://fish.audio/app/developers/api-keys/", help: "Allow tts:write in Fish Audio. Add models:read to browse voices." },
};

const modelLabels: Record<string, string> = {
  eleven_flash_v2_5: "Flash v2.5", eleven_multilingual_v2: "Multilingual v2", eleven_v3: "Eleven v3",
  eleven_v4: "Eleven v4", eleven_v4_turbo: "Eleven v4 Turbo", "s3-pro": "S3 Pro", "s3-pro-free": "S3 Pro Free", "s2.1-pro": "S2.1 Pro",
  "s2-pro": "S2 Pro", "drama-3": "Drama 3", auto: "Automatic",
};

export function SpeechDestinations({providers, selected, onSelect}: {
  providers: CloudSpeechProvider[];
  selected: SpeechProviderId | "";
  onSelect: (id: SpeechProviderId | "") => void;
}) {
  const options = [
    { id: "" as const, name: "On this Mac", status: "Offline", icon: Laptop },
    ...providers.map(p => ({ id: p.id, name: p.name, status: p.configured ? "Key saved" : "Set up", icon: providerDetails[p.id].icon })),
  ];
  return <div role="group" aria-label="Speech provider" className="@container">
    <div className="grid grid-cols-2 gap-2 @[32rem]:grid-cols-4">
      {options.map(({ id, name, status, icon: Icon }) =>
        <Button key={id} variant="outline" aria-pressed={selected === id} aria-label={name} onClick={() => onSelect(id)}
          className={cn("h-auto min-w-0 flex-col items-start gap-1 rounded-xl p-3 text-left shadow-none",
            selected === id && "border-primary/60 bg-primary/5 text-primary ring-1 ring-primary/25 hover:bg-primary/10")}>
          <span className="mb-1 flex w-full items-center justify-between">
            <Icon aria-hidden="true" className={cn("size-4", id === "elevenlabs" && "fill-current")} />
            {selected === id && <Check className="size-3.5" aria-hidden="true" />}
          </span>
          <span className="text-sm font-medium">{name}</span>
          <span className="text-xs font-normal text-muted-foreground">{status}</span>
        </Button>)}
    </div>
  </div>;
}

function pasteVoice(event: ClipboardEvent<HTMLInputElement>, onChange: (value: string) => void) {
  const value = event.clipboardData.getData("text/plain").trim();
  if (!/^https?:\/\//i.test(value) && !looksLikeSpeechKey(value)) return;
  event.preventDefault();
  onChange(value);
}

function VoiceChoice({ label, value, fallback, voices, onChange, invalid }: {
  label: string; value: string; fallback: string; voices: SpeechVoice[]; onChange: (value: string) => void; invalid: boolean;
}) {
  const [custom, setCustom] = useState(false);
  const manual = invalid || !voices.length || custom || !!value && !voices.some(v => v.id === value);
  return <div className="grid min-w-0 gap-1.5">
    {manual ? <label className={primitivesStyles.fieldSelect}><span className={primitivesStyles.fieldSelect_label}>{label} ID</span>
      <Input aria-label={`${label} ID`} className="h-10 rounded-[calc(var(--radius)*0.75)] bg-popover text-xs"
        spellCheck={false} autoComplete="off" placeholder={label === "Default voice" ? "Enter voice ID" : fallback} value={value} aria-invalid={invalid}
        onPaste={event => pasteVoice(event, onChange)} onChange={e => onChange(e.target.value)} />
    </label> : <FrontSelect label={label} value={value} searchable searchPlaceholder="Search name, language or ID"
      emptyText="No matching voices" onValueChange={onChange}
      options={[{value: "", label: fallback}, ...voices.map(v => ({
        value: v.id, label: v.language ? `${v.name} · ${v.language}` : v.name, keywords: [v.id, v.language],
      }))]} />}
    {invalid && <div className="flex flex-wrap items-center gap-1">
      <p role="alert" className="text-xs text-destructive">Enter a valid voice ID.</p>
      <Button variant="link" size="xs" aria-label={`Clear ${label} ID`} onClick={() => onChange("")}>Clear</Button>
    </div>}
    {!!voices.length && <Button size="xs" variant="link" className="h-auto justify-self-start p-0 text-xs"
      onClick={() => {
        if (invalid || (manual && value && !voices.some(v => v.id === value))) onChange("");
        setCustom(!manual);
      }}>{manual ? "Browse voices" : "Enter a voice ID"}</Button>}
  </div>;
}

function FishOptions({provider, profile, voices, update, selectVoice, invalid}: {
  provider: CloudSpeechProvider;
  profile: CloudSpeechProfile;
  voices: SpeechVoice[];
  update: (patch: Partial<CloudSpeechProfile>) => void;
  selectVoice: (value: string) => void;
  invalid?: string;
}) {
  const free = profile.model_id === "s3-pro-free";
  const latencyOptions = [
    {value: "balanced", label: "Balanced"},
    {value: "normal", label: "Normal · Best quality"},
    ...(free ? [] : [{value: "low", label: "Low · Fastest"}]),
  ];
  return <>
    <div className="grid min-w-0 items-start gap-3 sm:grid-cols-2">
      <FrontSelect label="Speech model" value={profile.model_id} options={provider.models.map(value => ({
        value, label: modelLabels[value] ?? value,
      }))} onValueChange={model_id => {
        if (model_id === "s3-pro-free") {
          update({model_id, speed: 1, latency: profile.latency === "low" ? "balanced" : profile.latency});
        } else update({model_id});
      }}/>
      <FrontSelect label="Latency" value={profile.latency ?? "balanced"} options={latencyOptions}
        onValueChange={value => update({latency: value as CloudSpeechProfile["latency"]})} />
    </div>
    <div className="grid min-w-0 gap-2">
      {!!voices.length && <FrontSelect label="Voice library" searchable
        options={[{value: "", label: "Provider default"}, ...voices.map(voice => ({
          value: voice.id, label: voice.language ? `${voice.name} · ${voice.language}` : voice.name, keywords: [voice.id],
        }))]}
        value={voices.some(v => v.id === profile.voice_id) ? profile.voice_id : ""}
        onValueChange={selectVoice} searchPlaceholder="Search voices or IDs" emptyText="No matching voices" />}
      <label className="grid gap-1.5 text-xs font-medium">Voice model ID
        <Input className="h-9 font-mono text-xs" aria-label="Voice model ID" spellCheck={false} autoComplete="off" value={invalid ?? profile.voice_id}
          onPaste={event => pasteVoice(event, selectVoice)} onChange={event => selectVoice(event.target.value)} aria-invalid={invalid !== undefined}
          placeholder="Optional · Use Fish Audio’s default voice" />
      </label>
      {invalid !== undefined ? <div className="flex flex-wrap items-center gap-1">
        <p className="text-xs text-destructive" role="alert">Enter a valid Fish Audio voice ID or model page URL. API keys belong in the connection field.</p>
        <Button variant="link" size="xs" aria-label="Clear voice model ID" onClick={() => selectVoice("")}>Clear</Button>
      </div>
        : <p className="text-xs leading-relaxed text-muted-foreground">Paste a Fish Audio voice page URL or model ID. Cove sends only the ID as <code>reference_id</code>.</p>}
    </div>
    {free && <p className="text-xs text-muted-foreground">S3 Pro Free uses 1.00× speed and supports normal or balanced latency.</p>}
  </>;
}

function supportsTuning(model: string) {
  return model === "eleven_flash_v2_5" || model === "eleven_multilingual_v2";
}

function ElevenLabsTuning({value, onChange}: {
  value: CloudSpeechProfile["elevenlabs"];
  onChange: (settings: CloudSpeechProfile["elevenlabs"]) => void;
}) {
  return <div className="grid gap-3">
    <label className="flex cursor-pointer items-start gap-2 text-xs font-medium">
      <Checkbox checked={!!value} aria-label="Customize voice settings" onCheckedChange={checked => onChange(checked === true
        ? {stability: .5, similarity_boost: .75, style: 0, use_speaker_boost: true} : undefined)} />
      <span>Customize voice settings
        <span className="mt-1 block font-normal leading-relaxed text-muted-foreground">
          {value ? "Turn off to restore the voice’s own settings." : "Adjust stability, similarity, style and speaker boost."}
        </span>
      </span>
    </label>
    {value && <div className="grid gap-4 rounded-lg bg-muted/50 p-3">
      {([["stability", "Stability"], ["similarity_boost", "Similarity"], ["style", "Style exaggeration"]] as const).map(([key, label]) =>
        <label key={key} className="grid gap-2 text-xs font-medium">
          <span className="flex justify-between">{label}<output>{Math.round(value[key] * 100)}%</output></span>
          <Slider aria-label={label} min={0} max={100} step={1} value={Math.round(value[key] * 100)}
            onValueChange={percent => onChange({...value, [key]: percent / 100})} />
        </label>)}
      <label className="flex cursor-pointer items-center gap-2 text-xs font-medium">
        <Checkbox checked={value.use_speaker_boost} onCheckedChange={checked => onChange({...value, use_speaker_boost: checked === true})} />
        Speaker boost
      </label>
    </div>}
  </div>;
}

type VoiceField = "default" | "en" | "zh" | "ja";
export type InvalidVoiceInputs = Partial<Record<VoiceField, string>>;

export function CloudSpeechSettings({provider, profile, settings, active, onChange, invalid, setInvalid,
  keyBusy, setKeyBusy, onKeyChange, onPresetsChange}: {
  provider: CloudSpeechProvider;
  profile: CloudSpeechProfile;
  settings: SpeechSettings;
  active: boolean;
  onChange: (profile: CloudSpeechProfile) => void;
  invalid: InvalidVoiceInputs;
  setInvalid: (invalid: InvalidVoiceInputs) => void;
  keyBusy: boolean;
  setKeyBusy: (busy: boolean) => void;
  onKeyChange: (id: SpeechProviderId, configured: boolean) => Promise<void>;
  onPresetsChange: (items: SpeechPreset[]) => void;
}) {
  const {id, name, configured} = provider;
  const fish = id === "fish-audio";
  const automaticModel = id === "anytospeech";
  const playbackOnly = automaticModel || profile.model_id === "eleven_v3";
  const speedLabel = playbackOnly ? "Playback speed" : "Reading speed";
  const speech = useLocalSpeech();
  const [key, setKey] = useState("");
  const [editing, setEditing] = useState(false);
  const [removing, setRemoving] = useState(false);
  const [busy, setBusy] = useState<"load" | "save" | "remove" | "test">();
  const [diagnostic, setDiagnostic] = useState<SpeechDiagnostic>();
  const [status, setStatus] = useState<{error?: boolean; message: string}>();
  const [voices, setVoices] = useState<SpeechVoice[]>([]);
  const [sample, setSample] = useState("Welcome to Cove. Listen to this voice and find a pace that feels right.");
  const keyLabel = id === "anytospeech" ? "Integration key" : "API key";
  useEffect(() => {
    if (!active) { setKey(""); setEditing(false); setRemoving(false); }
  }, [active]);

  async function connect(action: "load" | "save" | "remove" | "test") {
    setStatus(undefined);
    setDiagnostic(undefined);
    setBusy(action);
    const changesKey = action === "save" || action === "remove";
    if (changesKey) setKeyBusy(true);
    try {
      if (action === "test") {
        setDiagnostic(await diagnoseSpeechProvider(id));
        return;
      }
      const result = action === "remove" ? await deleteSpeechKey(id)
        : action === "save" ? await saveSpeechKey(id, key.trim()) : await loadSpeechVoices(id);
      if (changesKey) {
        setEditing(false);
        setKey("");
        await onKeyChange(id, action === "save");
      }
      const catalog = result?.voices ?? [];
      setVoices(catalog);
      setStatus({ message: action === "remove" ? "Key removed."
        : fish && action === "save" ? "Key verified. Enter a voice model ID or load voices from Fish Audio."
        : catalog.length
        ? `Connected. ${catalog.length} ${catalog.length === 1 ? "voice" : "voices"} available.`
        : "Connected. No voices were listed for this key." });
    } catch (error) {
      setStatus({error: true, message: error instanceof Error ? error.message : "Could not update the connection."});
    } finally {
      if (changesKey) setKeyBusy(false);
      setBusy(undefined);
      setRemoving(false);
    }
  }

  const update = (patch: Partial<CloudSpeechProfile>) => onChange({...profile, ...patch});
  const ready = configured && (!provider.voice_required || !!profile.voice_id) && !Object.keys(invalid).length;
  const canPreview = configured && !!speech && !!sample.trim() && !editing && !busy && !keyBusy;
  const preview = (cloud_profile: CloudSpeechProfile) => speech?.preview({
    text: sample, provider: id, cloud_profile, volume: settings.volume,
    approval_revision: settings.approval_revisions?.[id],
  });
  function selectVoice(field: VoiceField, input: string) {
    const voice = parseSpeechVoice(id, input);
    if (voice === undefined) {
      // Keep invalid input out of the draft that can be submitted. Never echo credentials.
      setInvalid({...invalid, [field]: looksLikeSpeechKey(input) ? "sk-••••" : /https?:\/\//i.test(input) ? "" : input});
      return;
    }
    const next = {...invalid};
    delete next[field];
    setInvalid(next);
    if (field === "default") update({voice_id: voice});
    else {
      const language_voices = {...profile.language_voices};
      if (voice) language_voices[field] = voice;
      else delete language_voices[field];
      update({language_voices});
    }
  }
  return <>
    <div className="grid min-w-0 gap-3 rounded-xl border border-border p-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="flex items-center gap-2 text-sm font-semibold">
          {configured ? <CheckCircle2 aria-hidden="true" className="size-4 text-primary" /> : <KeyRound aria-hidden="true" className="size-4 text-muted-foreground" />}
          {configured ? `${name} key saved` : `Connect ${name}`}
        </h3>
        {(!configured || editing) && <TextLink href={providerDetails[id].url} target="_blank" rel="noopener noreferrer"
          className="inline-flex items-center gap-0.5 text-xs font-medium text-primary hover:underline">
          Get {keyLabel === "API key" ? "API key" : "integration key"}<ArrowUpRight aria-hidden="true" className="size-3.5"/>
        </TextLink>}
        {configured && !editing && <div className="flex flex-wrap items-center gap-1">
          <Button variant="outline" size="xs" disabled={keyBusy || !!busy} onClick={() => void connect("test")}>
            {busy === "test" ? <LoaderCircle className="animate-spin" aria-hidden="true" /> : <Activity aria-hidden="true" />}Check connection
          </Button>
          <Button variant="outline" size="xs" disabled={keyBusy || !!busy} onClick={() => void connect("load")}>
            <RefreshCw className={cn("size-3", busy === "load" && "animate-spin")} aria-hidden="true" />Test &amp; load voices
          </Button>
          <Button size="xs" variant="ghost" disabled={keyBusy || !!busy} onClick={() => {setEditing(true); setStatus(undefined); setDiagnostic(undefined);}}>Replace key</Button>
          <Button size="icon-xs" variant="ghost" disabled={keyBusy || !!busy} aria-label={`Remove ${name} key`} onClick={() => setRemoving(true)}>
            <Trash2 aria-hidden="true" />
          </Button>
        </div>}
      </div>
      {(!configured || editing) && <>
        <p className="text-xs leading-relaxed text-muted-foreground">{providerDetails[id].help} Cove tests access and saves the key in Keychain.</p>
        {editing && <p className="text-xs text-muted-foreground">Changing the key resets answer approvals and turns off automatic reading for {name}.</p>}
        <div className="flex flex-wrap items-center gap-2">
          <Input type="password" autoComplete="new-password" spellCheck={false} aria-label={`${name} ${keyLabel}`}
            className="h-9 min-w-36 flex-1" placeholder={keyLabel} value={key} disabled={!!busy} maxLength={4096}
            onChange={event => {setKey(event.target.value); setStatus(undefined);}} />
          {editing && <Button variant="ghost" size="sm" disabled={!!busy} onClick={() => {setEditing(false); setKey(""); setStatus(undefined);}}>Cancel</Button>}
          <Button size="sm" disabled={!key.trim() || keyBusy || !!busy} onClick={() => void connect("save")}>
            {busy === "save" && <LoaderCircle aria-hidden="true" className="animate-spin" />}Test &amp; save key
          </Button>
        </div>
      </>}
      {diagnostic && <div role={diagnostic.error ? "alert" : "status"} className="grid min-w-0 gap-2 rounded-lg bg-muted/50 p-3 text-xs">
        <p className={cn("font-medium", diagnostic.error && "text-destructive")}>{diagnostic.error || `${name} is reachable.`}</p>
        <dl className="flex min-w-0 flex-wrap gap-x-5 gap-y-2 leading-relaxed [overflow-wrap:anywhere]">
          <div><dt className="text-muted-foreground">Response time</dt><dd>{diagnostic.latency_ms} ms</dd></div>
          <div><dt className="text-muted-foreground">Proxy route</dt><dd>{diagnostic.route || "Unavailable"}</dd></div>
          <div><dt className="text-muted-foreground">Permissions</dt><dd>{diagnostic.access || "Unknown"}</dd></div>
        </dl>
      </div>}
      {status && <p className={cn("text-xs text-muted-foreground", status.error && "text-destructive")} role={status.error ? "alert" : "status"}>{status.message}</p>}
      <ConfirmationDialog open={removing} title={`Remove the ${name} key?`} description="Cove will stop this provider’s readings, reset its approvals and remove its key from Keychain. Your voice choices will be kept."
        destructive confirmLabel="Remove key" busy={!!busy} onCancel={() => setRemoving(false)} onConfirm={() => void connect("remove")} />
    </div>
    {configured && <label className="flex cursor-pointer items-start gap-2 text-sm">
      <Checkbox className="mt-0.5 shrink-0" checked={!profile.skip_answer_confirmation} disabled={keyBusy}
        aria-label={`Ask before sending answers to ${name}`}
        onCheckedChange={checked => update({skip_answer_confirmation: checked === false ? true : undefined})} />
      <span>Ask before sending answers to {name}
        <span className="mt-1 block text-xs leading-relaxed text-muted-foreground">
          Turn this off to send answers and selected text directly to {name} when you click Read aloud.
        </span>
      </span>
    </label>}
    <p className="text-xs leading-relaxed text-muted-foreground">Previews send your sample to {name}. Debate asks each time you enable read aloud. Charges may apply.</p>
    <div className="grid min-w-0 gap-4 rounded-xl border border-border p-4">
      {fish ? <FishOptions provider={provider} profile={profile} voices={voices} update={update}
        invalid={invalid.default} selectVoice={value => selectVoice("default", value)} /> : <>
      <div className="grid min-w-0 items-start gap-3 sm:grid-cols-2">
        <FrontSelect label="Speech model" value={profile.model_id} disabled={automaticModel}
          onValueChange={model_id => update({model_id, elevenlabs: supportsTuning(model_id) ? profile.elevenlabs : undefined})}
          options={provider.models.map(value => ({ value, label: modelLabels[value] ?? value }))} />
        <VoiceChoice label="Default voice" value={invalid.default ?? profile.voice_id} voices={voices}
          invalid={invalid.default !== undefined} onChange={value => selectVoice("default", value)}
          fallback={provider.voice_required ? "Choose a voice" : "Provider default"} />
      </div>
      {!voices.length && <p className="text-xs text-muted-foreground">
        {automaticModel && "AnyToSpeech selects the model. "}
        {configured ? <>Use <strong className="font-medium">Test &amp; load voices</strong> to browse voices or enter a voice ID from {name}.</>
          : <>Enter a voice ID now or connect {name} to browse voices.</>}
      </p>}
      </>}
      {provider.max_speed > provider.min_speed && profile.model_id !== "s3-pro-free" && <label className="grid gap-2 text-xs font-medium">
        <span className="flex justify-between">{speedLabel}<output>{profile.speed.toFixed(2)}×</output></span>
        <Slider aria-label={speedLabel} min={provider.min_speed} max={provider.max_speed} step={0.05} value={profile.speed} onValueChange={speed => update({speed})} />
      </label>}
      {playbackOnly && <p className="text-xs text-muted-foreground">Cove adjusts speed during playback. Downloads keep the original pace.</p>}
      {id === "elevenlabs" && supportsTuning(profile.model_id) &&
        <ElevenLabsTuning value={profile.elevenlabs} onChange={elevenlabs => update({elevenlabs})} />}
      <Disclosure className="min-w-0 text-xs">
        <DisclosureTrigger className="cursor-pointer font-medium">Voices by language</DisclosureTrigger>
        <DisclosureContent>
          <div className="mt-3 grid min-w-0 items-start gap-3 sm:grid-cols-3">
            {([["en","English"], ["zh","Chinese"], ["ja","Japanese"]] as const).map(([lang,label]) =>
              <VoiceChoice key={lang} label={label} value={invalid[lang] ?? profile.language_voices?.[lang] ?? ""}
                invalid={invalid[lang] !== undefined} voices={voices} fallback="Default voice" onChange={value => selectVoice(lang, value)}/>)}
          </div>
        </DisclosureContent>
      </Disclosure>
      {configured && <>
      <label className="grid gap-2 text-xs font-medium">Try this voice
        <Textarea aria-label="Voice preview text" rows={2} maxLength={400} value={sample} onChange={e => setSample(e.target.value)} />
      </label>
      <Button size="sm" className="justify-self-start" variant="outline" disabled={!ready || !canPreview}
        onClick={() => preview(profile)}>
        <Play aria-hidden="true" />Preview with {name}
      </Button>
      {speech?.playback?.kind === "preview" && <SpeechPlaybackControls />}
      </>}
    </div>
    <SpeechVoiceLibrary settings={{...settings, cloud_profiles: {...settings.cloud_profiles, [id]: profile}}}
      destination={name} valid={ready} canPreview={item => canPreview && !!item.cloud_profile}
      onChange={onPresetsChange} onPreview={item => { if (item.cloud_profile) preview(item.cloud_profile); }}
      onUse={item => {
        if (!item.cloud_profile) return;
        setInvalid({});
        onChange({...item.cloud_profile, skip_answer_confirmation: profile.skip_answer_confirmation, auto_read_approved: profile.auto_read_approved});
      }} />
  </>;
}
