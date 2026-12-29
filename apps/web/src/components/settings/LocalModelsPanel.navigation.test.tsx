// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, expect, test, vi } from "vitest";
import { setupControlTests } from "@/test/control-helpers";
import { LocalModelsPanel } from "./LocalModelsPanel";
import { SettingsDialogContent } from "./SettingsDialog";
import type { SettingsSection } from "./settings-navigation";

setupControlTests();
afterEach(cleanup);

vi.mock("@/api/hooks/useLocalModels", () => ({ useLocalModels: () => ({ isError: true }) }));
vi.mock("@/api/hooks/useIntentModel", () => ({ useIntentModel: () => ({}) }));
vi.mock("./LocalModelDiscovery", () => ({
  LocalModelDiscovery: ({ request }: { request?: { purpose?: string } }) =>
    <input aria-label="Discover filter" defaultValue={request?.purpose} />,
}));
vi.mock("./SpeechSettingsPanel", () => ({
  SpeechSettingsPanel: ({ active, initialModelId, onDiscover }: {
    active: boolean; initialModelId?: string; onDiscover: () => void;
  }) => <>
    <input aria-label="Voice draft" defaultValue={initialModelId} disabled={!active} />
    <button onClick={onDiscover}>Find voice models</button>
  </>,
}));

function Settings({ modelId }: { modelId?: string }) {
  const [section, setSection] = useState<SettingsSection>(modelId ? "local-models" : "general");
  return <SettingsDialogContent initialSection={section} onSectionChange={setSection}>
    <section data-settings-section="general">General content</section>
    <section data-settings-section="local-models" id="settings-local-models" role="tabpanel" aria-labelledby="settings-tab-local-models">
      <LocalModelsPanel manage entry={modelId ? { tab: "speech", modelId } : undefined} />
    </section>
  </SettingsDialogContent>;
}

test("Speech works without model inventory and keeps one draft across both entry points", async () => {
  const user = userEvent.setup();
  render(<Settings />);
  await user.click(screen.getByRole("tab", { name: "Speech" }));
  expect(screen.getByRole("tabpanel", { name: "Speech" })).toBeTruthy();
  expect(screen.queryByRole("heading", { name: "On this Mac" })).toBeNull();
  expect(screen.queryByRole("alert")).toBeNull();
  const draft = screen.getByRole("textbox", { name: "Voice draft" });
  await user.type(draft, "unsaved");
  await user.click(screen.getByRole("tab", { name: "General" }));
  expect(draft).toHaveProperty("disabled", true);
  await user.click(screen.getByRole("tab", { name: "On this Mac" }));
  expect(screen.getByRole("tabpanel", { name: "On this Mac" })).toBeTruthy();
  expect(screen.getByRole("alert").textContent).toMatch(/could not be loaded/);
  await user.click(screen.getByRole("button", { name: "Speech" }));
  expect(document.activeElement).toBe(screen.getByRole("tab", { name: "Speech", selected: true }));
  expect(screen.getByRole("textbox", { name: "Voice draft" })).toBe(draft);
  expect(draft).toHaveProperty("value", "unsaved");
  expect(draft).toHaveProperty("disabled", false);
});

test("a model deep link opens Speech and Discover returns to the previous model filters", async () => {
  const user = userEvent.setup();
  render(<Settings modelId="voice-model" />);
  const speech = screen.getByRole("tab", { name: "Speech", selected: true });
  expect(screen.getByRole("textbox", { name: "Voice draft" })).toHaveProperty("value", "voice-model");
  await user.click(screen.getByRole("button", { name: "Find voice models" }));
  const local = screen.getByRole("tab", { name: "On this Mac", selected: true });
  expect(document.activeElement).toBe(local);
  const filter = screen.getByRole("textbox", { name: "Discover filter" });
  expect(filter).toHaveProperty("value", "speak");
  await user.type(filter, " query");
  await user.click(speech);
  await user.click(local);
  expect(screen.getByRole("textbox", { name: "Discover filter" })).toHaveProperty("value", "speak query");
});
