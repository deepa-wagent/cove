import { createContext, useContext } from "react";

export type SettingsSection = "general" | "provider" | "chat-data" | "web-search" | "local-models" | "network";
// Speech shares the retained model panel so existing deep links, model
// selection and unsaved voice settings all use the same instance.
export type SettingsTab = SettingsSection | "speech";
export function settingsPanel(tab: SettingsTab): SettingsSection {
  return tab === "speech" ? "local-models" : tab;
}
export const LocalSettingsView = createContext<{
  speech: boolean;
  select: (tab: "speech" | "local-models") => void;
} | undefined>(undefined);
export const SettingsNavigation = createContext<((section: SettingsSection, serverModelName?: string) => void) | undefined>(undefined);
export const useSettingsNavigation = () => useContext(SettingsNavigation);
export const ServerModelHint = createContext<string | undefined>(undefined);
