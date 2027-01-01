import { settingsStyles } from "@/styles/settings";
import { cn } from "@/lib/utils";
import { CoveMark } from "@/components/ui/CoveMark";
import { Button } from "@/components/ui/button";
import { type ApplicationCopy, englishConversationCopy } from "@/messages";
import {
  Dialog,
  DialogOverlay,
  DialogContent,
  DialogTitle,
} from "@/components/ui/dialog";
import { AudioLines, Cpu, Database, Globe, Network, Settings2, SlidersHorizontal, X } from "lucide-react";
import { Portal } from "@headlessui/react";
import { Children, isValidElement, cloneElement, type ReactNode, useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { SettingsSearch, type SettingDestination } from "./SettingsSearch";

import {
  LocalSettingsView, ServerModelHint, SettingsNavigation, settingsPanel,
  type SettingsSection as SettingsDialogSection, type SettingsTab,
} from "./settings-navigation";

export function SettingsDialog({
  open,
  initialSection,
  onSectionChange,
  onClose,
  children,
  copy = englishConversationCopy,
}: {
  open: boolean;
  initialSection?: SettingsDialogSection;
  onSectionChange?: (section: SettingsDialogSection) => void;
  onClose: () => void;
  children: ReactNode;
  copy?: ApplicationCopy;
}) {
  const popoverTarget = useRef<HTMLDivElement>(null);
  function focusActiveTab() {
    const tab = popoverTarget.current?.querySelector<HTMLElement>('[role="tab"][aria-selected="true"]');
    tab?.focus({ preventScroll: true });
    return Boolean(tab);
  }
  return (
    <Dialog
      className={cn(settingsStyles.settingsDialog, "settings-dialog--nearai")}
      open={open}
      onClose={onClose}
    >
      <DialogOverlay className={settingsStyles.settingsDialog_backdrop} />
      <div className={settingsStyles.settingsDialog_viewport}>
        <DialogContent
          ref={popoverTarget}
          className={settingsStyles.settingsDialog_layer}
          onOpenAutoFocus={event => {
            if (focusActiveTab()) event.preventDefault();
          }}
          onKeyDown={event => {
            if (!(event.metaKey || event.ctrlKey) || event.key.toLowerCase() !== "k" ||
              event.altKey || event.shiftKey || event.nativeEvent.isComposing ||
              event.defaultPrevented || !event.currentTarget.contains(event.target as Node)) return;
            event.preventDefault();
            event.stopPropagation();
            const search = event.currentTarget.querySelector<HTMLInputElement>("[data-settings-search]");
            search?.focus();
            search?.select();
          }}
          onEscapeKeyDown={(event) => {
            // Radix handles Escape before the nested Combobox receives it.
            if (popoverTarget.current?.querySelector('[data-settings-search][aria-expanded="true"]')) {
              event.preventDefault();
              focusActiveTab();
              return;
            }
            const toggle = popoverTarget.current?.querySelector<HTMLButtonElement>(
              '.front-select__toggle[aria-expanded="true"]',
            );
            if (toggle) {
              event.preventDefault();
              toggle.click();
            }
          }}
        >
          {/* Keep popovers inside the modal's scroll lock, outside its clipped panel. */}
          <Portal.Group target={popoverTarget}>
            <div className={settingsStyles.settingsDialog_panel}>
              <SettingsDialogContent
                initialSection={initialSection}
                onSectionChange={onSectionChange}
                copy={copy}
                onClose={onClose}
                title={<DialogTitle as="h2">{copy.settings}</DialogTitle>}
              >
                {children}
              </SettingsDialogContent>
            </div>
          </Portal.Group>
        </DialogContent>
      </div>
    </Dialog>
  );
}

export function SettingsDialogContent({
  children,
  onClose = () => {},
  copy = englishConversationCopy,
  title,
  initialSection = "general",
  onSectionChange,
}: {
  children: ReactNode;
  onClose?: () => void;
  copy?: ApplicationCopy;
  title?: ReactNode;
  initialSection?: SettingsDialogSection;
  onSectionChange?: (section: SettingsDialogSection) => void;
}) {
  const heading = title ?? <h2>{copy.settings}</h2>;
  // Keep visited forms mounted for the lifetime of this dialog so switching
  // sections preserves drafts without starting requests for unopened panels.
  const [{ activeTab, visited }, setNavigation] = useState<{
    activeTab: SettingsTab;
    visited: Set<SettingsDialogSection>;
  }>(() => ({
    activeTab: initialSection,
    visited: new Set([initialSection]),
  }));
  const activeSection = settingsPanel(activeTab);
  const setActiveTab = useCallback((tab: SettingsTab, source?: "workspace") => {
    const section = settingsPanel(tab);
    setNavigation(current => {
      // The workspace echoes the hosting section when Speech is selected.
      if (current.activeTab === tab || (source === "workspace" && settingsPanel(current.activeTab) === section)) return current;
      return {
        activeTab: tab,
        visited: current.visited.has(section) ? current.visited : new Set(current.visited).add(section),
      };
    });
  }, []);
  const tabRefs = useRef<(HTMLButtonElement | null)[]>([]);
  const contentRef = useRef<HTMLDivElement>(null);
  const [destination, setDestination] = useState<SettingDestination>();
  useEffect(() => setActiveTab(initialSection, "workspace"), [initialSection, setActiveTab]);
  const sections = [
    { id: "general" as const, icon: SlidersHorizontal, label: copy.general, hint: copy.appearanceAndChat },
    { id: "provider" as const, icon: Settings2, label: copy.providerSettings, compact: copy.providers, hint: copy.connectionsAndKeys },
    { id: "local-models" as const, icon: Cpu, label: copy.onThisMac, hint: copy.modelsAndDownloads },
    { id: "network" as const, icon: Network, label: copy.network, hint: copy.downloadProxy },
    { id: "web-search" as const, icon: Globe, label: copy.webSearch, compact: copy.search, hint: copy.providerAndLimits },
    { id: "speech" as const, icon: AudioLines, label: copy.speech, hint: copy.voicesAndReading },
    { id: "chat-data" as const, icon: Database, label: copy.chatData, hint: copy.exportOrClear },
  ];
  function focusTab(tab: SettingsTab) {
    tabRefs.current[sections.findIndex(item => item.id === tab)]?.focus();
  }
  const previousTab = useRef(activeTab);
  useLayoutEffect(() => {
    // Let the dialog attach its focus trap before it focuses the initial tab.
    if (previousTab.current === activeTab) return;
    previousTab.current = activeTab;
    if (contentRef.current) contentRef.current.scrollTop = 0;
    // A deep link or a control in the model panel can switch the selected tab.
    const focused = document.activeElement;
    if (!destination && (focused === document.body || focused?.closest("[hidden]") ||
      tabRefs.current.some(tab => tab && tab === focused))) {
      focusTab(activeTab);
    }
  }, [activeTab]);
  const [serverModelName, setServerModelName] = useState<string>();
  function selectSection(tab: SettingsTab, serverModel?: string) {
    setServerModelName(serverModel);
    setActiveTab(tab);
    onSectionChange?.(settingsPanel(tab));
  }
  function jumpTo(item: SettingDestination) {
    selectSection(item.section);
    setDestination({ ...item });
  }
  useLayoutEffect(() => {
    if (!destination) return;
    const { section, anchor } = destination;
    // Wait for the new section to mount and the combobox to return focus.
    let frame = requestAnimationFrame(() => {
      frame = requestAnimationFrame(focusDestination);
    });
    function focusDestination() {
      setDestination(undefined);
      const focused = document.activeElement;
      if (focused && focused !== document.body && !focused.matches("[data-settings-search], [role=option]")) return;
      const root = contentRef.current;
      if (!root || root.dataset.activeSettingsSection !== settingsPanel(section)) return;
      const target = anchor && root.querySelector<HTMLElement>(`[data-setting="${anchor}"]`);
      if (target) {
        target.focus({ preventScroll: true });
        // Center the match within the sections pane. Scrolling its ancestors
        // can move the dialog header and search field off screen.
        const rect = target.getBoundingClientRect();
        const center = root.getBoundingClientRect().top + root.clientHeight / 2;
        root.scrollTop += rect.top + rect.height / 2 - center;
      } else {
        root.scrollTop = 0;
        focusTab(section);
      }
    }
    return () => cancelAnimationFrame(frame);
  }, [destination]);
  const panels = Children.map(children, child => {
    if (!isValidElement<{
      "data-settings-section"?: SettingsDialogSection;
      "aria-labelledby"?: string;
      children?: ReactNode;
      hidden?: boolean;
      inert?: boolean;
    }>(child)) return child;
    const section = child.props["data-settings-section"];
    if (!section) return child;
    const inactive = section !== activeSection;
    return cloneElement(child, {
      "aria-labelledby": section === "local-models" && activeTab === "speech" ? "settings-tab-speech" : child.props["aria-labelledby"],
      hidden: inactive,
      inert: inactive,
      children: visited.has(section) ? child.props.children : null,
    });
  });
  return (
    <>
      <header className={settingsStyles.settingsDialog_header}>
        <span aria-hidden="true" className={settingsStyles.settingsDialog_mark}>
          <CoveMark />
        </span>
        {heading}
        <SettingsSearch copy={copy} sections={sections} navigate={jumpTo} />
        <Button
          variant="ghost"
          size="icon"
          aria-label={copy.closeSettings}
          className={settingsStyles.settingsDialog_close}
          onClick={onClose}
        >
          <X size={17} aria-hidden="true" />
        </Button>
      </header>
      <div className={settingsStyles.settingsDialog_content}>
        <nav
          aria-label={copy.settingsSections}
          className={settingsStyles.settingsDialog_navigation}
          role="tablist"
          aria-orientation="vertical"
        >
          {sections.map((section, index) => (
            <Button
              variant="ghost"
              ref={(node) => {
                tabRefs.current[index] = node;
              }}
              tabIndex={activeTab === section.id ? 0 : -1}
              className={index < 3 ? "max-md:col-span-4" : "max-md:col-span-3"}
              onKeyDown={(event) => {
                let next: number;
                if (event.key === "Home") next = 0;
                else if (event.key === "End") next = sections.length - 1;
                else if ((event.key === "ArrowDown" || event.key === "ArrowUp") && window.matchMedia?.("(width < 48rem)").matches) {
                  // Compact navigation wraps between rows of three and four.
                  next = index < 3 ? index + 3 : Math.min(index - 3, 2);
                } else if (event.key === "ArrowDown" || event.key === "ArrowRight") next = (index + 1) % sections.length;
                else if (event.key === "ArrowUp" || event.key === "ArrowLeft") next = (index + sections.length - 1) % sections.length;
                else return;
                event.preventDefault();
                selectSection(sections[next].id);
                tabRefs.current[next]?.focus();
              }}
              id={`settings-tab-${section.id}`}
              aria-controls={`settings-${settingsPanel(section.id)}`}
              aria-selected={activeTab === section.id}
              key={section.id}
              onClick={() => selectSection(section.id)}
              role="tab"
              aria-label={section.label}
              type="button"
            >
              <span className={settingsStyles.settingsDialog_icon}>
                <section.icon size={16} aria-hidden="true" />
              </span>
              <span className="min-w-0 md:grid md:gap-0.5 md:text-left">
                <span className={section.compact ? "hidden md:inline" : undefined}>{section.label}</span>
                {section.compact && <span className="md:hidden">{section.compact}</span>}
                <span className="hidden text-[11px] font-normal leading-4 text-muted-foreground md:block">{section.hint}</span>
              </span>
            </Button>
          ))}
        </nav>
        <div
          ref={contentRef}
          className={cn(settingsStyles.settingsDialog_sections, activeTab === "speech" && "scroll-pb-32")}
          data-active-settings-section={activeSection}
        >
          <SettingsNavigation.Provider value={(section, modelName) => {
            selectSection(section, modelName);
            focusTab(section);
          }}>
            <ServerModelHint.Provider value={serverModelName}>
              <LocalSettingsView.Provider value={{ speech: activeTab === "speech", select: setActiveTab }}>
                {panels}
              </LocalSettingsView.Provider>
            </ServerModelHint.Provider>
          </SettingsNavigation.Provider>
        </div>
      </div>
    </>
  );
}
