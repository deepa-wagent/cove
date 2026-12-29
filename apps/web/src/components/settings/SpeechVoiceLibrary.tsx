import { useState } from "react";
import { BookOpen, Clock3, Play, Plus, Search, Star, Trash2 } from "lucide-react";
import type { SpeechPreset, SpeechSettings } from "@cove/api-contract";
import { Button } from "@/components/ui/button";
import { Disclosure, DisclosureTrigger, DisclosureContent } from "@/components/ui/disclosure";
import { FrontSelect } from "@/components/ui/front-select";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";
import { presetVoice, rememberSpeechPreset, speechPresetsForDestination, useRecentSpeechPresets } from "@/lib/speech-presets";
import { looksLikeSpeechKey } from "./speech-voice-id";

function voiceDetails(preset: SpeechPreset) {
  const voice = preset.cloud_profile ?? preset.profile;
  return [preset.model_id, voice?.voice_id || "Default voice", voice && `${voice.speed.toFixed(2)}×`].filter(Boolean).join(" · ");
}

function sortPresets(items: SpeechPreset[], recent: string[]) {
  const rank = (item: SpeechPreset) => {
    const index = recent.indexOf(item.id);
    return (item.favorite ? 0 : recent.length + 1) + (index < 0 ? recent.length : index);
  };
  return items.sort((a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name));
}

export function SpeechPresetPicker({settings, value, onChange, label, disabled}: {
  settings: SpeechSettings;
  value: string;
  onChange: (id: string) => void;
  label: string;
  disabled?: boolean;
}) {
  const recent = useRecentSpeechPresets();
  const presets = sortPresets(speechPresetsForDestination(settings), recent);
  return <FrontSelect label={label} value={presets.some(item => item.id === value) ? value : ""}
    searchable={presets.length > 8} disabled={disabled || !presets.length} onValueChange={onChange}
    searchPlaceholder="Search voice presets" emptyText="No matching presets"
    options={[{value: "", label: "Default voice"}, ...presets.map(item => ({
      value: item.id, label: item.name, keywords: [voiceDetails(item)],
      group: item.favorite ? "Favorites" : recent.includes(item.id) ? "Recent" : "Saved voices",
    }))]} />;
}

export function SpeechVoiceLibrary({settings, modelId, destination, valid, canPreview, onChange, onUse, onPreview}: {
  settings: SpeechSettings;
  modelId?: string;
  destination: string;
  valid: boolean;
  canPreview: (preset: SpeechPreset) => boolean;
  onChange: (presets: SpeechPreset[]) => void;
  onUse: (preset: SpeechPreset) => void;
  onPreview: (preset: SpeechPreset) => void;
}) {
  const [name, setName] = useState("");
  const [query, setQuery] = useState("");
  const [filter, setFilter] = useState("All");
  const recent = useRecentSpeechPresets();
  const all = settings.presets ?? [];
  const items = speechPresetsForDestination(settings);
  const duplicate = items.some(item => item.name.toLowerCase() === name.trim().toLowerCase());
  const voice = presetVoice(settings, modelId);
  const atLimit = all.length >= 48;
  const invalidName = looksLikeSpeechKey(name) || /\p{Cc}/u.test(name);
  const canAdd = valid && !!name.trim() && !invalidName && !duplicate && !atLimit && !!voice;
  const visible = items.filter(item =>
    (filter === "All" || (filter === "Favorites" ? item.favorite : recent.includes(item.id))) &&
    `${item.name} ${voiceDetails(item)}`.toLowerCase().includes(query.trim().toLowerCase()));
  if (filter === "Recent") visible.sort((a, b) => recent.indexOf(a.id) - recent.indexOf(b.id));
  else sortPresets(visible, recent);

  function add() {
    if (!canAdd || !voice) return;
    onChange([...all, {...voice, id: crypto.randomUUID(), name: name.trim()}]);
    setName("");
    setQuery("");
    setFilter("All");
  }

  return <Disclosure className="min-w-0 rounded-xl border border-border p-3">
    <DisclosureTrigger aria-label="Voice library" className="text-sm font-medium">
      <BookOpen aria-hidden="true" className="size-4 text-muted-foreground" />
      Voice library
      <span className="ml-auto text-xs font-normal text-muted-foreground">{items.length} {items.length === 1 ? "preset" : "presets"}</span>
    </DisclosureTrigger>
    <DisclosureContent>
      <div className="mt-3 grid min-w-0 gap-3">
        <p className="text-xs leading-relaxed text-muted-foreground">
          Name the current voice and its settings for use in Chat and Debate. Save speech settings to keep changes.
        </p>
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <Input aria-label="Preset name" placeholder="Preset name" className="h-8 min-w-28 flex-1 text-sm"
            autoComplete="off" aria-invalid={invalidName} value={name} onChange={e => setName(Array.from(e.target.value).slice(0, 64).join(""))}
            onKeyDown={e => { if (e.key === "Enter" && !e.nativeEvent.isComposing) { e.preventDefault(); add(); } }} />
          <Button size="sm" variant="outline" disabled={!canAdd} onClick={add}><Plus aria-hidden="true" />Add preset</Button>
        </div>
        {(invalidName || duplicate || atLimit) && <p role="status" className="text-xs text-muted-foreground">
          {invalidName ? "Choose a name without credentials or control characters." :
            atLimit ? "Remove a preset to add another. The library holds up to 48." : "This name is already in use. Choose another."}
        </p>}
        {items.length > 0 && <>
          <div className="relative">
            <Search aria-hidden="true" className="absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-muted-foreground" />
            <Input role="searchbox" aria-label="Search voice presets" placeholder="Search by name, voice or model"
              autoComplete="off" value={query} onChange={e => setQuery(e.target.value)} className="h-8 pl-8 text-xs" />
          </div>
          <div role="group" aria-label="Filter voice presets" className="flex flex-wrap gap-1">
            {["All", "Favorites", "Recent"].map(label => <Button key={label} size="xs"
              aria-pressed={filter === label} variant={filter === label ? "secondary" : "ghost"} onClick={() => setFilter(label)}>
              {label === "Recent" && <Clock3 aria-hidden="true" />}{label}
            </Button>)}
          </div>
          <ul className="grid max-h-56 min-w-0 divide-y divide-border overflow-y-auto overscroll-contain" aria-label={`${destination} voice presets`}>
            {visible.map(item => <li key={item.id} className="flex min-w-0 items-center gap-1 py-2">
              <Button variant="ghost" size="icon-xs" aria-label={`Favorite ${item.name}`} aria-pressed={!!item.favorite}
                onClick={() => onChange(all.map(p => p.id === item.id ? {...p, favorite: !p.favorite || undefined} : p))}>
                <Star aria-hidden="true" className={cn("size-3.5", item.favorite && "fill-current text-primary")} />
              </Button>
              <div className="min-w-0 flex-1 px-1">
                <p className="truncate text-sm font-medium" title={item.name}>{item.name}</p>
                <p className="truncate text-xs text-muted-foreground" title={voiceDetails(item)}>{voiceDetails(item)}</p>
              </div>
              <Button variant="ghost" size="icon-xs" disabled={!valid || !canPreview(item)}
                aria-label={`Preview ${item.name} · ${destination}`} title={`Preview ${item.name} · ${destination}`}
                onClick={() => {rememberSpeechPreset(item.id); onPreview(item);}}><Play aria-hidden="true" /></Button>
              <Button variant="outline" size="xs" aria-label={`Use ${item.name}`}
                onClick={() => {rememberSpeechPreset(item.id); onUse(item);}}>Use</Button>
              <Button variant="ghost" size="icon-xs" aria-label={`Remove ${item.name}`}
                onClick={() => onChange(all.filter(p => p.id !== item.id))}><Trash2 aria-hidden="true" /></Button>
            </li>)}
          </ul>
          {!visible.length && <p className="text-xs text-muted-foreground">
            {query ? "No matching presets." : filter === "Recent" ? "No presets used in this window yet." : "Star a preset to add it to Favorites."}
          </p>}
        </>}
      </div>
    </DisclosureContent>
  </Disclosure>;
}
