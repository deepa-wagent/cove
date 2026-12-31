import { createContext, useContext, useEffect, useSyncExternalStore } from "react";
import type { LocalePreference } from "@cove/api-contract";
import { applicationMessages, englishConversationCopy, resolveLanguage } from "./index";

export const ApplicationCopyContext = createContext(englishConversationCopy);
export const useApplicationCopy = () => useContext(ApplicationCopyContext);

function subscribe(onChange: () => void) {
  window.addEventListener("languagechange", onChange);
  return () => window.removeEventListener("languagechange", onChange);
}

export function useWorkspaceCopy(preference: LocalePreference) {
  const language = useSyncExternalStore(
    subscribe,
    () => resolveLanguage(preference),
    () => resolveLanguage(preference),
  );
  useEffect(() => {
    document.documentElement.lang = language;
  }, [language]);
  return applicationMessages(language);
}
