import { englishConversationCopy, type ApplicationCopy } from "@/messages";
import { Combobox, ComboboxInput, ComboboxOption, ComboboxOptions } from "@headlessui/react";
import { ArrowUpRight, Search, type LucideIcon } from "lucide-react";
import { useState } from "react";
import { Input } from "@/components/ui/input";
import type { SettingsTab } from "./settings-navigation";

export type SettingDestination = {
  section: SettingsTab;
  label: string;
  terms: string;
  anchor?: string;
};

// Search only navigation labels and synonyms. Never index form values.
function settingDestinations(copy: ApplicationCopy): SettingDestination[] {
  return [
    { section: "general", label: copy.theme, terms: "appearance light dark system", anchor: "theme" },
    { section: "general", label: copy.workspaceSkin, terms: "appearance colors continuum blueprint studio grove dune lagoon", anchor: "skin" },
    { section: "general", label: copy.language, terms: "language english chinese japanese system interface \u4e2d\u6587 \u65e5\u672c\u8a9e", anchor: "language" },
    { section: "general", label: "Cove Intent", terms: "offline local suggestions skills memory app model install download update uninstall", anchor: "intent-model" },
    { section: "general", label: copy.appSuggestions, terms: "mini apps chat", anchor: "suggestions" },
    { section: "general", label: copy.systemPrompt, terms: "instructions chat defaults", anchor: "prompt" },
    { section: "general", label: copy.chatAppearance, terms: "reading width narrow standard wide answer font size response text small medium large sans serif mono my messages bubbles tinted mint neutral visual replies follow up follow-up suggestions predict with the chat model predictions next prompt background plain mist dots motion animations", anchor: "chat-appearance" },
    { section: "general", label: copy.modelParameters, terms: "temperature top p tokens max defaults", anchor: "parameters" },
    { section: "general", label: copy.chromeExtension, terms: "browser pair pairing code revoke access", anchor: "chrome" },
    { section: "general", label: "Desktop apps", terms: "mac native swift sdk pair pairing code revoke access", anchor: "desktop-apps" },
    { section: "provider", label: copy.settingsProviders, terms: "connection endpoint model account test local server ollama lm studio llama.cpp gguf" },
    { section: "local-models", label: copy.settingsModels, terms: "install discover download offline memory ram image documents" },
    { section: "speech", label: copy.settingsSpeech, terms: "tts text to speech text-to-speech audio volume speed preview stability similarity style speaker boost voice id local cloud provider api key elevenlabs eleven labs anytospeech any to speech fish audio fish.audio fishaudio automatic auto read streaming continue across chats voice library presets favorites recent usage diagnostics permissions latency" },
    { section: "network", label: copy.downloadProxy, terms: "http socks connection" },
    { section: "web-search", label: copy.settingsWeb, terms: "provider api key internet results depth" },
    { section: "chat-data", label: copy.settingsExport, terms: "history backup json markdown", anchor: "export" },
    { section: "chat-data", label: copy.clearChatData, terms: "history delete remove library", anchor: "clear" },
  ];
}

export function SettingsSearch({ sections, navigate, copy = englishConversationCopy }: {
  copy?: ApplicationCopy;
  sections: { id: SettingsTab; label: string; icon: LucideIcon }[];
  navigate: (destination: SettingDestination) => void;
}) {
  const [query, setQuery] = useState("");
  const words = query.trim().toLowerCase().split(/\s+/);
  const byId = new Map(sections.map(section => [section.id, section]));
  const matches = settingDestinations(copy).filter(item => {
    const text = [byId.get(item.section)?.label, item.label, item.terms].join(" ").toLowerCase();
    return words.every(word => text.includes(word));
  });
  return (
    <Combobox immediate value={null} onChange={(item: SettingDestination | null) => {
      // Finish the option's pointer handler before scheduling destination focus.
      if (item) queueMicrotask(() => navigate(item));
    }} onClose={() => setQuery("")}>
      <div className="ml-auto min-w-0 flex-1 sm:relative sm:max-w-72">
        <div className="relative">
          <Search className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
          <ComboboxInput as={Input} data-settings-search="" aria-label={copy.searchSettings} placeholder={copy.searchSettings}
            autoComplete="off" spellCheck={false} aria-keyshortcuts="Meta+k Control+k"
            className="peer h-9 rounded-lg bg-muted/60 pl-9 text-[13px] focus:bg-background max-sm:text-xs md:pr-14"
            displayValue={() => ""} onChange={event => setQuery(event.target.value)} />
          <kbd aria-hidden="true" className="pointer-events-none absolute right-2 top-1/2 hidden -translate-y-1/2 rounded border border-border bg-card px-1.5 font-sans text-[11px] text-muted-foreground peer-focus:hidden md:block">⌘ K</kbd>
        </div>
        <ComboboxOptions modal={false}
          className="absolute inset-x-3 top-full z-30 max-h-[min(360px,50dvh)] overflow-y-auto overscroll-contain rounded-xl border border-border bg-popover p-1.5 text-popover-foreground shadow-popover outline-none sm:inset-x-auto sm:right-0 sm:mt-2 sm:w-86">
          {matches.map(item => {
            const section = byId.get(item.section);
            if (!section) return null;
            return <ComboboxOption key={item.label} value={item} aria-label={`${item.label} in ${section.label}`}
              className="group flex cursor-pointer items-center gap-2 rounded-lg px-2.5 py-2 text-[13px] data-focus:bg-accent data-focus:text-primary">
              <section.icon aria-hidden="true" className="size-4 shrink-0 text-muted-foreground group-data-focus:text-primary" />
              <span className="font-medium">{item.label}</span>
              <span className="ml-auto text-right text-xs text-muted-foreground group-data-focus:text-primary">{section.label}</span>
              <ArrowUpRight aria-hidden="true" className="size-3.5 shrink-0 opacity-0 group-data-focus:opacity-100" />
            </ComboboxOption>;
          })}
          {!matches.length && <p role="status" className="px-3 py-4 text-sm text-muted-foreground">{copy.noSettings}</p>}
        </ComboboxOptions>
      </div>
    </Combobox>
  );
}
