import { createContext, useContext, useEffect, useState, useSyncExternalStore } from "react";
import type { LocalePreference } from "@cove/api-contract";
import { applicationMessages, englishConversationCopy, loadApplicationMessages, resolveLanguage } from "./index";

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
  const [copy, setCopy] = useState(() => applicationMessages(language));
  useEffect(() => {
    let current = true;
    function apply(next: typeof copy) {
      if (!current) return;
      document.documentElement.lang = next === englishConversationCopy ? "en" : language;
      setCopy(next);
    }
    void loadApplicationMessages(language).then(apply, () => apply(englishConversationCopy));
    return () => { current = false; };
  }, [language]);
  return copy;
}
