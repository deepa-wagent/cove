// @vitest-environment jsdom
import { useState } from "react";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { chooseOption, setupControlTests } from "@/test/control-helpers";
import { applicationMessages } from "@/messages";
import { useWorkspaceCopy } from "@/messages/use-application-copy";
import type { WorkspaceSettings } from "@cove/api-contract";
import { defaultWorkspaceSettings } from "./settings-model";
import { WorkspaceSettingsPanel } from "./WorkspaceSettingsPanel";

setupControlTests();
afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  document.documentElement.lang = "en";
});

test("language saves immediately without submitting drafts and survives theme and defaults saves", async () => {
  const user = userEvent.setup();
  const save = vi.fn();
  const initial = { ...defaultWorkspaceSettings, system_prompt: "Original", temperature: 0.4 };
  function Settings() {
    const [settings, setSettings] = useState<WorkspaceSettings>(initial);
    const copy = useWorkspaceCopy(settings.locale);
    return <WorkspaceSettingsPanel copy={copy} settings={settings} onSave={async next => {
      save(next);
      setSettings(next);
    }} />;
  }
  render(<Settings />);
  const prompt = screen.getByRole("textbox", { name: "System Prompt" });
  fireEvent.change(prompt, { target: { value: "Unsent" } });
  const field = screen.getByRole("combobox", { name: "Language" });
  await chooseOption(user, field, "\u7b80\u4f53\u4e2d\u6587");
  expect(save).toHaveBeenCalledExactlyOnceWith({ ...initial, locale: "zh" });
  await waitFor(() => expect(document.documentElement.lang).toBe("zh"));
  const copy = applicationMessages("zh");
  expect(screen.getByRole("combobox", { name: copy.language })).toBe(field);
  expect(prompt).toHaveProperty("value", "Unsent");
  await user.click(screen.getByRole("button", { name: copy.dark }));
  expect(save).toHaveBeenLastCalledWith({ ...initial, locale: "zh", theme: "dark" });
  await user.click(screen.getByRole("button", { name: copy.saveSettings }));
  expect(save).toHaveBeenLastCalledWith({ ...initial, locale: "zh", theme: "dark", system_prompt: "Unsent" });
  await chooseOption(user, field, "\u65e5\u672c\u8a9e");
  await waitFor(() => expect(document.documentElement.lang).toBe("ja"));
  await chooseOption(user, field, "English");
  await waitFor(() => expect(document.documentElement.lang).toBe("en"));
  const language = vi.spyOn(navigator, "language", "get").mockReturnValue("ja-JP");
  await chooseOption(user, field, "Follow system");
  expect(save).toHaveBeenLastCalledWith(expect.objectContaining({ locale: "system" }));
  await waitFor(() => expect(document.documentElement.lang).toBe("ja"));
  language.mockReturnValue("zh-CN");
  act(() => { window.dispatchEvent(new Event("languagechange")); });
  await waitFor(() => expect(document.documentElement.lang).toBe("zh"));
});

test("failed language saves retain the previous selection and report the failure", async () => {
  const user = userEvent.setup();
  const onSave = vi.fn().mockRejectedValue(new Error("Unavailable"));
  render(<WorkspaceSettingsPanel settings={defaultWorkspaceSettings} onSave={onSave} />);
  const field = screen.getByRole("combobox", { name: "Language" });
  await chooseOption(user, field, "\u65e5\u672c\u8a9e");
  expect(onSave).toHaveBeenCalledWith({ ...defaultWorkspaceSettings, locale: "ja" });
  expect((await screen.findByRole("alert")).textContent).toBe("Could not save settings");
  expect(field.textContent).toBe("English");
  expect(field).toHaveProperty("disabled", false);
});
