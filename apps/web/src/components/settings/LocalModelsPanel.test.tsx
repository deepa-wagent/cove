// @vitest-environment jsdom
import { setupControlTests, chooseOption } from "@/test/control-helpers";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { replaceBrowserSession } from "@/api/client";
import { localSuggestions } from "@/api/local-suggestions";
import * as localModels from "@/api/local-models";

import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, test, vi } from "vitest";
import { LocalModelsPanel } from "./LocalModelsPanel";
import { localModelCatalog } from "@/lib/local-model-catalog";

setupControlTests();

const abliteratedVariants = [
  ["qwen3-4b-abliterated-chat", "Qwen3 4B Abliterated Q4_K_M", 2497280544, "2.50 GB", 8],
  ["huihui-qwen35-4b-abliterated-chat", "Huihui Qwen3.5 4B Abliterated Q4_K_M", 2707514688, "2.71 GB", 8],
  ["qwen3-8b-abliterated-chat", "Qwen3 8B Abliterated Q4_K_M", 5027784288, "5.03 GB", 16],
  ["huihui-qwen35-9b-abliterated-chat", "Huihui Qwen3.5 9B Abliterated Q4_K_M", 5627045248, "5.63 GB", 16],
] as const;

afterEach(() => { cleanup(); replaceBrowserSession(""); vi.restoreAllMocks(); vi.unstubAllGlobals(); });

test("Cove Intent is visible before any search and shares one opt-in installation across views", async () => {
  replaceBrowserSession("fixture");
  const user = userEvent.setup();
  const fetch = vi.fn();
  vi.stubGlobal("fetch", fetch);
  vi.spyOn(localModels, "getLocalModels").mockResolvedValue([]);
  const actions = vi.spyOn(localSuggestions, "intentModel").mockImplementation(async action => {
    const installed = action === "install" || action === "update";
    return { installed, revision: installed ? 2 : 0 };
  });
  const client = new QueryClient();
  render(<QueryClientProvider client={client}><LocalModelsPanel manage /></QueryClientProvider>);
  const card = () => within(screen.getByRole("article", { name: "Cove Intent" }));
  expect(card().getByText("Suggested Mac memory · 8 GB+")).toBeTruthy();
  expect(await card().findByRole("button", { name: "Install Cove Intent" })).toBeTruthy();
  expect(card().getByText(/Optional · ~292 KB/)).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "Discover" }));
  expect((screen.getByRole("searchbox") as HTMLInputElement).value).toBe("");
  const first = within(screen.getAllByRole("article")[0]);
  expect(first.getByText("Cove Intent")).toBeTruthy();
  expect(actions.mock.calls).toEqual([["status"]]);
  await user.click(first.getByRole("button", { name: "Install Cove Intent" }));
  expect(await first.findByText("Installed · Revision 2")).toBeTruthy();
  expect(first.queryByRole("button", { name: "Uninstall" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "Installed" }));
  expect(card().getByText("Installed · Revision 2")).toBeTruthy();
  expect(screen.queryByText("More local models")).toBeNull();
  await user.click(card().getByRole("button", { name: "Uninstall" }));
  expect(await card().findByRole("button", { name: "Install Cove Intent" })).toBeTruthy();
  expect(actions.mock.calls).toEqual([["status"], ["install"], ["remove"]]);
  expect(fetch).not.toHaveBeenCalled();
});

test("larger integrated chat models appear by default and respect file-size filters", async () => {
  const user = userEvent.setup();
  render(<LocalModelsPanel />);
  const abliterated = abliteratedVariants.map(([, name]) => name);
  const larger = [
    "Qwen3.5 2B", "LFM2 2.6B", "Ministral 3 3B Instruct",
    "Qwen3.5 4B", "Gemma 3 4B IT", "Phi-4 Mini Instruct", "SmolLM3 3B",
  ];
  for (const name of ["Qwen2.5 1.5B Instruct", "Qwen2.5 Coder 1.5B Instruct", "Gemma 3 1B IT", ...larger, ...abliterated]) {
    expect(screen.getByText(name)).toBeTruthy();
  }
  expect(screen.getByText(/Model downloads up to 6 GB/)).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "Filters" }));
  await chooseOption(user, screen.getByRole("combobox", { name: "Model file size" }), "Up to 3 GB");
  for (const name of abliterated.slice(0, 2)) expect(screen.getByText(name)).toBeTruthy();
  for (const name of abliterated.slice(2)) expect(screen.queryByText(name)).toBeNull();
  await chooseOption(user, screen.getByRole("combobox", { name: "Model file size" }), "Up to 2.5 GB");
  expect(screen.getByText(abliterated[0])).toBeTruthy();
  expect(screen.queryByText(abliterated[1])).toBeNull();
  await chooseOption(user, screen.getByRole("combobox", { name: "Model file size" }), "Up to 1.5 GB");
  for (const name of [...larger, ...abliterated]) expect(screen.queryByText(name)).toBeNull();
  expect(screen.getByText("Qwen2.5 1.5B Instruct")).toBeTruthy();
  await chooseOption(user, screen.getByRole("combobox", { name: "Model file size" }), "Up to 1 GB");
  expect(screen.getByText("Gemma 3 1B IT")).toBeTruthy();
  expect(screen.queryByText("Qwen2.5 1.5B Instruct")).toBeNull();
  expect(screen.queryByText("Qwen2.5 Coder 1.5B Instruct")).toBeNull();
  await chooseOption(user, screen.getByRole("combobox", { name: "Model file size" }), "Up to 500 MB");
  expect(screen.queryByText("Gemma 3 1B IT")).toBeNull();
  await user.click(screen.getAllByRole("button", { name: "Reset filters" })[0]);
  expect(screen.getByText("Qwen2.5 Coder 1.5B Instruct")).toBeTruthy();
  expect(screen.getByRole("combobox", { name: "Model file size" }).textContent).toBe("Up to 6 GB");
  expect(screen.getByText(abliterated[3])).toBeTruthy();
});

test("Discover shows suggested Mac memory separately from download size on the four larger variants", () => {
  render(<LocalModelsPanel />);
  expect(screen.getAllByText(/Suggested Mac memory/)).toHaveLength(screen.getAllByRole("article").length);
  for (const [, name, , size, gb] of abliteratedVariants) {
    const card = within(screen.getByText(name).closest("article")!);
    expect(card.getByText(`~${size}`)).toBeTruthy();
    expect(card.getByText(`Suggested Mac memory · ${gb} GB+`).matches(`.model-memory[data-gb="${gb}"]`)).toBe(true);
  }
});

test("Mac memory filters models locally, keeps counts and survives tab changes until reset", async () => {
  const user = userEvent.setup();
  const fetch = vi.fn();
  vi.stubGlobal("fetch", fetch);
  vi.spyOn(localSuggestions, "intentModel").mockResolvedValue({ installed: false, revision: 0 });
  const inventory = vi.spyOn(localModels, "getLocalModels").mockResolvedValue([{
    id: "pixel-party-xl", name: "Pixel Party XL", role: "text_to_image", sprite_size: 128,
    state: "installed", bytes: 7105319326, downloaded_bytes: 7105319326, runtime_ready: true,
    revision: "fixture", sha256: "a".repeat(64), runtime_version: "fixture",
    filename: "fixture.safetensors", source_url: "https://example.test/model",
  }]);
  render(<QueryClientProvider client={new QueryClient()}><LocalModelsPanel manage entry={{ tab: "discover" }} /></QueryClientProvider>);
  const filters = screen.getByRole("button", { name: "Filters" });
  await user.click(filters);
  const memory = screen.getByRole("combobox", { name: "Mac memory" });
  expect(memory.textContent).toBe("Any memory");
  await chooseOption(user, memory, "8 GB");
  expect(screen.getByText("Qwen3 4B Abliterated Q4_K_M")).toBeTruthy();
  expect(screen.queryByText("Qwen3 8B Abliterated Q4_K_M")).toBeNull();
  expect(screen.queryByText("SD-Turbo")).toBeNull();
  const small = localModelCatalog.filter(model => model.recommendedMemoryGB <= 8);
  expect(screen.getByText(`${small.length} of ${localModelCatalog.length} models`)).toBeTruthy();
  expect(screen.getByRole("button", { name: "Available in Cove" }).textContent)
    .toBe(`Available in Cove${small.filter(model => model.availability === "ready").length}`);
  await user.click(filters);
  expect(screen.getByText("8 GB Mac")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "Installed" }));
  const pixel = (await screen.findByRole("heading", { name: "Pixel Party XL" })).closest("article")!;
  expect(within(pixel).getByText("Suggested Mac memory · 24 GB+")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "Discover" }));
  expect(screen.getByText("8 GB Mac")).toBeTruthy();
  await user.click(filters);
  await chooseOption(user, memory, "16 GB+");
  expect(screen.getByText("Qwen3 4B Abliterated Q4_K_M")).toBeTruthy();
  expect(screen.getByText("Qwen3 8B Abliterated Q4_K_M")).toBeTruthy();
  expect(screen.getByText("SD-Turbo")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "Reset filters" }));
  expect(memory.textContent).toBe("Any memory");
  expect(inventory).toHaveBeenCalledTimes(1);
  expect(fetch).not.toHaveBeenCalled();
});

test("Installed and Discover share one retry after a failed status request", async () => {
  const user = userEvent.setup();
  vi.spyOn(localSuggestions, "intentModel").mockResolvedValue({ installed: false, revision: 0 });
  const [id, name, bytes, size] = abliteratedVariants[0];
  const inventory = vi.spyOn(localModels, "getLocalModels")
    .mockRejectedValueOnce(new Error("Temporary service failure"))
    .mockResolvedValue([{
      id, name, bytes, role: "chat", runtime_ready: true, state: "not_installed", downloaded_bytes: 0,
      revision: "fixture", sha256: "a".repeat(64), runtime_version: "fixture",
      filename: "fixture.gguf", source_url: "https://example.test/model",
    }]);
  render(<QueryClientProvider client={new QueryClient()}><LocalModelsPanel manage /></QueryClientProvider>);
  expect(await screen.findByRole("alert")).toBeTruthy();
  const retry = () => screen.getByRole("button", { name: "Retry loading models" });
  expect(retry()).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "Discover" }));
  await user.type(screen.getByRole("searchbox"), "Abliterated");
  expect(screen.getAllByRole("alert")).toHaveLength(1);
  expect(inventory).toHaveBeenCalledTimes(1);
  await user.click(retry());
  expect(await screen.findByRole("button", { name: `Download and install · ${size}` })).toBeTruthy();
  expect(screen.queryByRole("alert")).toBeNull();
  expect((screen.getByRole("searchbox") as HTMLInputElement).value).toBe("Abliterated");
  await user.click(screen.getByRole("button", { name: "Installed" }));
  expect(screen.getByText("More local models")).toBeTruthy();
  expect(inventory).toHaveBeenCalledTimes(2);
});

test("resetting memory and file size before a search reveals all Abliterated variants", async () => {
  const user = userEvent.setup();
  render(<LocalModelsPanel />);
  await user.click(screen.getByRole("button", { name: "Filters" }));
  await chooseOption(user, screen.getByRole("combobox", { name: "Mac memory" }), "8 GB");
  const search = screen.getByRole("searchbox");
  await user.type(search, "Abliterated");
  expect(screen.getAllByRole("article")).toHaveLength(3);
  await chooseOption(user, screen.getByRole("combobox", { name: "Model file size" }), "Up to 2.5 GB");
  expect(screen.getAllByRole("article")).toHaveLength(2);
  await user.click(screen.getByRole("button", { name: "Reset filters" }));
  expect((search as HTMLInputElement).value).toBe("");
  await user.type(search, "Abliterated");
  expect(screen.getAllByRole("article")).toHaveLength(5);
  await user.type(search, " Q4_K_M");
  expect(screen.getAllByRole("article")).toHaveLength(4);
});

test.each(abliteratedVariants)("Discover installs %s and waits for explicit use", async (id, name, bytes, size, memory) => {
  replaceBrowserSession("fixture");
  const user = userEvent.setup();
  const onUseChat = vi.fn().mockResolvedValue(true);
  let installed = false;
  vi.spyOn(localSuggestions, "intentModel").mockResolvedValue({ installed: false, revision: 0 });
  vi.spyOn(localModels, "getLocalModels").mockImplementation(async () => [{
    id, name, role: "chat", runtime_ready: true,
    state: installed ? "installed" : "not_installed", bytes, downloaded_bytes: installed ? bytes : 0,
    revision: "fixture", sha256: "a".repeat(64), runtime_version: "fixture",
    filename: "fixture.gguf", source_url: "https://example.test/model",
  }]);
  const install = vi.spyOn(localModels, "installLocalModel").mockImplementation(async () => { installed = true; });
  const client = new QueryClient();
  render(<QueryClientProvider client={client}><LocalModelsPanel manage entry={{ tab: "discover" }} onUseChat={onUseChat} /></QueryClientProvider>);
  await user.type(screen.getByRole("searchbox"), "uncensored");
  const card = within(screen.getByText(name).closest("article")!);
  expect(card.getByText(`~${size}`)).toBeTruthy();
  expect(install).not.toHaveBeenCalled();
  await user.click(await card.findByRole("button", { name: `Download and install · ${size}` }));
  expect(install).toHaveBeenCalledWith(id);
  const use = await card.findByRole("button", { name: "Use in this chat" });
  expect(onUseChat).not.toHaveBeenCalled();
  await user.click(use);
  expect(onUseChat).toHaveBeenCalledWith(id);
  await user.click(screen.getByRole("button", { name: "Installed" }));
  const installedCard = (await screen.findByRole("heading", { name })).closest("article")!;
  expect(within(installedCard).getByText(`Suggested Mac memory · ${memory} GB+`)).toBeTruthy();
});

test("task, language, size, and search filters combine and can be reset", async () => {
  const user = userEvent.setup();
  render(<LocalModelsPanel />);
  await user.click(screen.getByRole("button", { name: "Filters" }));
  expect(screen.getAllByRole("article")).toHaveLength(localModelCatalog.filter(model=>model.availability==="ready").length+6);
  await chooseOption(user, screen.getByRole("combobox", { name: "Task" }), "Find documents");
  await chooseOption(user, screen.getByRole("combobox", { name: "Language" }), "Chinese");
  await chooseOption(user, screen.getByRole("combobox", { name: "Model file size" }), "Up to 50 MB");
  expect(screen.getAllByRole("article")).toHaveLength(1);
  expect(screen.getByRole("article", { name: "Find Chinese documents by meaning" })).toBeTruthy();
  await user.type(screen.getByRole("searchbox"), "whisper");
  expect(screen.queryAllByRole("article")).toHaveLength(0);
  expect(screen.getByRole("heading", { name: "No models match these filters." })).toBeTruthy();
  await user.click(screen.getAllByRole("button", { name: "Reset filters" })[0]);
  expect(screen.getAllByRole("article")).toHaveLength(localModelCatalog.filter(model=>model.availability==="ready").length+6);
  expect((screen.getByRole("searchbox") as HTMLInputElement).value).toBe("");
  await user.type(screen.getByRole("searchbox"), "QWEN gguf");
  expect(screen.getAllByRole("article")).toHaveLength(14);
  await user.click(screen.getByRole("button", { name: "Available in Cove" }));
  expect(screen.getAllByRole("article")).toHaveLength(12);
  expect(screen.getByText("Qwen2.5 0.5B Instruct")).toBeTruthy();
  await user.clear(screen.getByRole("searchbox"));
  await user.click(screen.getByRole("button", { name: "All models" }));
  await user.type(screen.getByRole("searchbox"), "rerank");
  expect(screen.getAllByRole("article")).toHaveLength(3);
  expect(screen.getByText("MS MARCO MiniLM L6 v2")).toBeTruthy();
});

test("discovery stays offline and distinguishes source files from installed capabilities", async () => {
  const fetch = vi.fn();
  vi.stubGlobal("fetch", fetch);
  const user = userEvent.setup();
  render(<LocalModelsPanel />);
  await user.click(screen.getByRole("button", { name: "Filters" }));
  expect(screen.getByText(/Explore-only entries link to source files/)).toBeTruthy();
  const chinese = screen.getByRole("article", { name: "Find Chinese documents by meaning" });
  await user.click(within(chinese).getByText("Files and requirements"));
  expect(within(chinese).getByText("Community conversion")).toBeTruthy();
  expect(within(chinese).getByText("bge-small-zh-v1.5-q8_0.gguf")).toBeTruthy();
  const files = within(chinese).getByRole("link", { name: /View files/ });
  expect(files.getAttribute("href")).toContain("CompendiumLabs/bge-small-zh-v1.5-gguf/tree/5bf683e6");
  expect(files.getAttribute("target")).toBe("_blank");
  expect(files.getAttribute("rel")).toContain("noreferrer");
  await chooseOption(user, screen.getByRole("combobox", { name: "Task" }), "Write offline");
  expect(screen.getAllByRole("article")).toHaveLength(18);
  expect(fetch).not.toHaveBeenCalled();
});

test("new task families combine with language, size, and integration filters", async () => {
  const user = userEvent.setup();
  render(<LocalModelsPanel />);
  await user.click(screen.getByRole("button", { name: "Filters" }));
  await chooseOption(user, screen.getByRole("combobox", { name: "Task" }), "Translate");
  expect(screen.getAllByRole("article")).toHaveLength(2);
  expect(screen.getByText("OPUS-MT EN-ZH")).toBeTruthy();
  expect(screen.getByText("OPUS-MT ZH-EN")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "Available in Cove" }));
  expect(screen.queryAllByRole("article")).toHaveLength(0);
  await user.click(screen.getByRole("button", { name: "Available in Cove" }));
  await chooseOption(user, screen.getByRole("combobox", { name: "Task" }), "Speak text");
  await chooseOption(user, screen.getByRole("combobox", { name: "Language" }), "Chinese");
  expect(screen.getByText("Kokoro 82M v1.1 \u00b7 Chinese",{exact:true})).toBeTruthy();
  await chooseOption(user, screen.getByRole("combobox", { name: "Model file size" }), "Up to 10 MB");
  const mili = screen.getByRole("article");
  expect(within(mili).getByText("Mili TTS v0.3.0")).toBeTruthy();
  expect(within(mili).getByText("~7.4 MB")).toBeTruthy();
  await chooseOption(user, screen.getByRole("combobox", { name: "Model file size" }), "Up to 250 MB");
  const chineseSpeech = screen.getByRole("article", {name:"Read Chinese text aloud"});
  expect(screen.getAllByRole("article")).toHaveLength(3);
  await user.click(within(chineseSpeech).getByText("Files and requirements"));
  expect(within(chineseSpeech).getByText("voices.bin")).toBeTruthy();
  expect(within(chineseSpeech).getByText("model.int8.onnx")).toBeTruthy();
});

test("tiny image tools and text-language detection remain discoverable without network calls", async () => {
  const fetch = vi.fn(); vi.stubGlobal("fetch", fetch);
  const user = userEvent.setup(); render(<LocalModelsPanel />);
  await user.click(screen.getByRole("button", { name: "Filters" }));
  await chooseOption(user, screen.getByRole("combobox", { name: "Model file size" }), "Up to 10 MB");
  await chooseOption(user, screen.getByRole("combobox", { name: "Task" }), "Work with images");
  expect(screen.getByText("MobileNetV4 Conv Small")).toBeTruthy();
  expect(screen.getByText("MODNet")).toBeTruthy();
  expect(screen.queryByText("DETR ResNet 50")).toBeNull();
  await chooseOption(user, screen.getByRole("combobox", { name: "Task" }), "Classify text");
  expect(screen.getByText("fastText Language ID 176")).toBeTruthy();
  expect(screen.getByText("~917 KB")).toBeTruthy();
  expect(fetch).not.toHaveBeenCalled();
});

test("discovery separates integrated models and reveals more candidates without losing the result count", async () => {
  const user = userEvent.setup();
  render(<LocalModelsPanel />);
  expect(screen.getByRole("button", { name: "Filters" }).getAttribute("aria-expanded")).toBe("false");
  expect(screen.queryByRole("combobox", { name: "Language" })).toBeNull();
  const ready = screen.getByRole("region", { name: /Ready to use in Cove/ });
  const explore = screen.getByRole("region", { name: /Explore other models/ });
  expect(within(ready).getAllByRole("article")).toHaveLength(localModelCatalog.filter(model=>model.availability==="ready").length);
  expect(within(explore).getAllByRole("article")).toHaveLength(6);
  expect(within(explore).queryByRole("button", { name: /Download/ })).toBeNull();
  await user.click(within(explore).getByRole("button", { name: "Show 6 more models" }));
  expect(within(explore).getAllByRole("article")).toHaveLength(12);
  expect(screen.getByRole("status").textContent).toBe(`${localModelCatalog.length} of ${localModelCatalog.length} models`);
  await user.click(screen.getByRole("button", { name: "Filters" }));
  await chooseOption(user, screen.getByRole("combobox", { name: "Sort models" }), "Smallest files first");
  expect(within(explore).getAllByRole("article")).toHaveLength(6);
  expect(within(explore).getAllByRole("article")[0].getAttribute("aria-labelledby")).toBe("local-model-fasttext-language");
  await chooseOption(user, screen.getByRole("combobox", { name: "Task" }), "Transcribe speech");
  expect(within(ready).getByText("Whisper Small INT8")).toBeTruthy();
  await chooseOption(user, screen.getByRole("combobox", { name: "Task" }), "Improve search");
  expect(within(ready).getByText("Qwen3 Reranker 0.6B Q8_0")).toBeTruthy();
  await chooseOption(user, screen.getByRole("combobox", { name: "Task" }), "Classify text");
  expect(within(ready).getByText("Cove Intent")).toBeTruthy();
  await chooseOption(user, screen.getByRole("combobox", { name: "Task" }), "Translate");
  expect(screen.queryByRole("region", { name: /Ready to use in Cove/ })).toBeNull();
  expect(screen.getByText("No integrated model matches these filters yet.")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "See available models" }));
  expect(screen.getAllByRole("article")).toHaveLength(localModelCatalog.filter(model=>model.availability==="ready").length);
  expect(screen.queryByRole("region", { name: /Explore other models/ })).toBeNull();
});


test("Discover keeps all three sprite generators in the smaller image download tier", async () => {
  const user = userEvent.setup();
  render(<LocalModelsPanel />);
  await chooseOption(user, screen.getByRole("combobox", {name:"Task"}), "Generate images");
  expect(screen.getByText("SD-Turbo")).toBeTruthy();
  expect(screen.getByText("LCM DreamShaper v7")).toBeTruthy();
  await user.click(screen.getByRole("button", {name:"Filters"}));
  await chooseOption(user, screen.getByRole("combobox", {name:"Model file size"}), "Up to 1.5 GB");
  expect(screen.queryAllByRole("article")).toHaveLength(3);
  for (const name of ["mini-pixel-art M-P1", "UbaNova-32", "Pixel32 Bilingual v3 Reflow"]) {
    expect(screen.getByText(name)).toBeTruthy();
  }
  expect(screen.queryByText("SD-Turbo")).toBeNull();
  expect(screen.queryByText("LCM DreamShaper v7")).toBeNull();
  await chooseOption(user, screen.getByRole("combobox", {name:"Task"}), "Work with images");
  expect(screen.getByText("InternVL3 1B")).toBeTruthy();
  expect(screen.getByText("SmolVLM2 500M")).toBeTruthy();
});
