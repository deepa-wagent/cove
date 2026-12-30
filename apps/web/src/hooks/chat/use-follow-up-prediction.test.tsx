// @vitest-environment jsdom
import { act, cleanup, renderHook } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { StrictMode } from "react";
import { requestFollowUpPrediction } from "@/api/generations";
import { createWorkspaceFixture } from "@/test/workspace-fixture";
import { FollowUpMemory, useFollowUpPrediction } from "./use-follow-up-prediction";

vi.mock("@/api/generations", () => ({ requestFollowUpPrediction: vi.fn() }));
const predict = vi.mocked(requestFollowUpPrediction);
afterEach(() => {
  cleanup();
  vi.resetAllMocks();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

test("coalesces renders, drops interrupted responses and never retries the same generation", async () => {
  vi.useFakeTimers();
  const { completedBatch } = createWorkspaceFixture();
  let complete!: (value: { text: string }) => void;
  predict.mockImplementation(() => new Promise(resolve => { complete = resolve; }));
  const { result, rerender } = renderHook((ready: boolean) =>
    useFollowUpPrediction(ready ? { ...completedBatch } : undefined, false, "Local template"),
    { initialProps: true, wrapper: StrictMode });
  expect(result.current).toBeUndefined();
  await act(() => vi.advanceTimersByTimeAsync(200));
  rerender(true);
  expect(predict).toHaveBeenCalledTimes(1);
  const signal = predict.mock.calls[0]![4];
  expect(signal.aborted).toBe(false);
  rerender(false);
  expect(signal.aborted).toBe(true);
  await act(async () => complete({ text: "Too late" }));
  rerender(true);
  await act(() => vi.advanceTimersByTimeAsync(500));
  expect(result.current).toEqual({ source: "local", text: "Local template" });
  expect(predict).toHaveBeenCalledTimes(1);
});

test("a draft change inside the debounce window costs nothing", async () => {
  vi.useFakeTimers();
  const { completedBatch } = createWorkspaceFixture();
  const hook = renderHook(() => useFollowUpPrediction(completedBatch, false));
  await act(() => vi.advanceTimersByTimeAsync(150));
  hook.unmount();
  await act(() => vi.advanceTimersByTimeAsync(12_500));
  expect(predict).not.toHaveBeenCalled();
});

test.each(["hidden at start", "tab hidden", "timeout"])("cancels cleanly on %s", async scenario => {
  vi.useFakeTimers();
  const { completedBatch } = createWorkspaceFixture();
  const memory = new FollowUpMemory();
  const hidden = vi.spyOn(document, "hidden", "get").mockReturnValue(scenario === "hidden at start");
  let resolve!: (result: { text: string }) => void;
  predict.mockImplementation(() => new Promise(done => { resolve = done; }));
  const { result } = renderHook(() => useFollowUpPrediction(completedBatch, false, "Local", memory));
  await act(() => vi.advanceTimersByTimeAsync(200));
  if (scenario !== "hidden at start") {
    expect(predict).toHaveBeenCalledOnce();
    expect(result.current).toBeUndefined();
    if (scenario === "timeout") {
      await act(() => vi.advanceTimersByTimeAsync(11_800));
    } else {
      hidden.mockReturnValue(true);
      act(() => { document.dispatchEvent(new Event("visibilitychange")); });
    }
    expect(predict.mock.calls[0]![4].aborted).toBe(true);
    await act(async () => resolve({ text: "Late answer" }));
  }
  hidden.mockReturnValue(false);
  act(() => { document.dispatchEvent(new Event("visibilitychange")); });
  await act(() => vi.advanceTimersByTimeAsync(500));
  expect(result.current).toEqual({ source: "local", text: "Local" });
  expect(memory.prediction(completedBatch)).toBeUndefined();
  expect(predict).toHaveBeenCalledTimes(scenario === "hidden at start" ? 0 : 1);
});

test("attributes a prediction to its model even when it matches the local template", async () => {
  vi.useFakeTimers();
  const { completedBatch } = createWorkspaceFixture();
  const target = completedBatch.targets[0]!;
  predict.mockResolvedValueOnce({ text: "Template" });
  const { result } = renderHook(() => useFollowUpPrediction(completedBatch, false, "Template"));
  expect(result.current).toBeUndefined();
  await act(() => vi.advanceTimersByTimeAsync(200));
  expect(result.current).toEqual({
    source: "model", text: "Template", providerId: target.provider_id, modelId: target.model_id,
  });
});

test("a remounted composer restores the exact prediction without another provider request", async () => {
  vi.useFakeTimers();
  const { completedBatch } = createWorkspaceFixture();
  const memory = new FollowUpMemory();
  predict.mockResolvedValueOnce({ text: "Compare the prices." });
  const open = () => renderHook(() => useFollowUpPrediction({ ...completedBatch }, false, "Template", memory));
  const first = open();
  await act(() => vi.advanceTimersByTimeAsync(200));
  const hint = first.result.current;
  expect(hint).toMatchObject({ source: "model", text: "Compare the prices." });
  first.unmount();
  expect(memory.prediction({ ...completedBatch, conversation_id: "other" })).toBeUndefined();
  expect(memory.prediction({
    ...completedBatch,
    targets: completedBatch.targets.map(t => ({ ...t, generation: { ...t.generation, id: "retry" } })),
  })).toBeUndefined();
  const second = open();
  expect(second.result.current).toEqual(hint);
  await act(() => vi.advanceTimersByTimeAsync(12_500));
  expect(predict).toHaveBeenCalledOnce();
  expect(second.result.current).toEqual(hint);
  second.unmount();
  memory.forget(completedBatch.conversation_id);
  expect(memory.prediction(completedBatch)).toBeUndefined();
});

test("dismissal and explicit abstention only apply to the same reply", async () => {
  vi.useFakeTimers();
  const { completedBatch } = createWorkspaceFixture();
  const memory = new FollowUpMemory();
  predict.mockResolvedValueOnce({ text: "NONE" });
  const first = renderHook(() => useFollowUpPrediction(completedBatch, false, "Template", memory));
  await act(() => vi.advanceTimersByTimeAsync(200));
  first.unmount();
  const second = renderHook(() => useFollowUpPrediction(completedBatch, false, "Template", memory));
  await act(() => vi.advanceTimersByTimeAsync(200));
  expect(second.result.current).toBeUndefined();
  expect(predict).toHaveBeenCalledOnce();
  second.unmount();
  memory.save(completedBatch.conversation_id, { dismissedReplyId: "reply" });
  expect(memory.prediction(completedBatch)).toBeUndefined();
  expect(memory.dismissed(completedBatch.conversation_id, "reply")).toBe(true);
  expect(memory.dismissed(completedBatch.conversation_id, "new")).toBe(false);
  memory.clear();
  expect(memory.dismissed(completedBatch.conversation_id, "reply")).toBeFalsy();
});

test("failure falls back to a local template, an explicit abstention stays quiet", async () => {
  vi.useFakeTimers();
  const { completedBatch } = createWorkspaceFixture();
  predict.mockRejectedValueOnce(new Error("offline")).mockResolvedValueOnce({ text: "NONE" });
  const { result, rerender } = renderHook((id: string) => useFollowUpPrediction({
    ...completedBatch,
    targets: completedBatch.targets.map(target => ({ ...target, generation: { ...target.generation, id } })),
  }, true, "Template"), { initialProps: "first" });
  await act(() => vi.advanceTimersByTimeAsync(200));
  expect(result.current).toEqual({ source: "local", text: "Template" });
  rerender("second");
  await act(() => vi.advanceTimersByTimeAsync(200));
  expect(result.current).toBeUndefined();
  expect(predict.mock.calls[1]![3]).toBe(true);
});
