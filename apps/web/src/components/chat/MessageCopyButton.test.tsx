// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, test, vi } from "vitest";
import { AnswerActions, AnswerToolsContext } from "./AnswerActions";
import { MessageCopyButton } from "./MessageCopyButton";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

test("copies the exact user message and reports failures", async () => {
  const writeText = vi.fn().mockResolvedValue(undefined);
  vi.stubGlobal("navigator", { clipboard: { writeText } });
  const text = "  \u4f60\u597d\n**question**  ";
  render(<MessageCopyButton kind="message" text={text} />);
  const button = screen.getByRole("button", { name: "Copy message" });
  fireEvent.click(button);
  expect((await screen.findByRole("status")).textContent).toBe("Copied");
  expect(writeText).toHaveBeenCalledExactlyOnceWith(text);
  writeText.mockRejectedValueOnce(new Error("denied"));
  fireEvent.click(button);
  expect((await screen.findByRole("alert")).textContent).toBe("Could not copy");
});

test("answer copying works without editing tools and excludes reasoning and card data", async () => {
  const writeText = vi.fn().mockResolvedValue(undefined);
  vi.stubGlobal("navigator", { clipboard: { writeText } });
  const body = '<think>Private</think>**Answer** $x_1$\n```cove-ui\n{"cove_ui":1,"children":[]}\n```';
  const source = { messageId: "answer", conversationId: "main", body };
  const { rerender } = render(
    <AnswerActions source={source} copyMode="interactive">Answer</AnswerActions>,
  );
  fireEvent.click(screen.getByRole("button", { name: "Copy answer" }));
  await screen.findByRole("status");
  expect(writeText).toHaveBeenCalledExactlyOnceWith("**Answer** $x_1$\n");
  rerender(<AnswerActions source={source} copyMode="app">App</AnswerActions>);
  expect(screen.queryByRole("button", { name: "Copy answer" })).toBeNull();
});

test("copy selection preserves indentation without opening a side conversation", async () => {
  const writeText = vi.fn().mockResolvedValue(undefined);
  vi.stubGlobal("navigator", { clipboard: { writeText } });
  const source = { messageId: "answer", conversationId: "main", body: "  example  " };
  const ask = vi.fn();
  render(
    <AnswerToolsContext.Provider value={{ ask, edit: vi.fn(), busy: false }}>
      <AnswerActions source={source}><pre>{source.body}</pre></AnswerActions>
    </AnswerToolsContext.Provider>,
  );
  const pre = screen.getByText("example");
  const range = document.createRange();
  range.selectNodeContents(pre);
  Object.defineProperty(range, "getBoundingClientRect", { value: () => ({ left: 20, bottom: 30 }) });
  window.getSelection()?.addRange(range);
  fireEvent.pointerUp(pre);
  fireEvent.click(screen.getByRole("button", { name: "Copy selection" }));
  await screen.findByRole("status");
  expect(writeText).toHaveBeenCalledExactlyOnceWith(source.body);
  expect(ask).not.toHaveBeenCalled();
});
