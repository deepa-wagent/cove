// @vitest-environment jsdom
import { expect, test, vi } from "vitest";
import { copyText } from "./clipboard";

test("legacy copy writes only requested plain text and removes its listener", async () => {
  const setData = vi.fn();
  const copy = () => {
    const event = new Event("copy", { cancelable: true });
    Object.defineProperty(event, "clipboardData", { value: { setData } });
    document.dispatchEvent(event);
    return event.defaultPrevented;
  };
  const command = vi.fn(copy);
  Object.defineProperty(document, "execCommand", { value: command, configurable: true });
  try {
    expect(await copyText("one")).toBe(true);
    expect(command).toHaveBeenCalledWith("copy");
    expect(setData).toHaveBeenCalledExactlyOnceWith("text/plain", "one");
    expect(copy()).toBe(false);
    command.mockReturnValueOnce(false);
    expect(await copyText("two")).toBe(false);
    expect(copy()).toBe(false);
  } finally {
    Reflect.deleteProperty(document, "execCommand");
  }
});
