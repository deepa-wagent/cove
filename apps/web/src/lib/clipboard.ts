export async function copyText(
  value: string,
  clipboard: Pick<Clipboard, "writeText"> | undefined = typeof navigator ===
  "undefined"
    ? undefined
    : navigator.clipboard,
): Promise<boolean> {
  if (!value) return false;
  if (!clipboard?.writeText) return copyWithEvent(value);
  try {
    await clipboard.writeText(value);
    return true;
  } catch {
    return false;
  }
}

// Older web views may expose copy events without the async Clipboard API.
// Supply only the requested text and leave focus and the current selection intact.
function copyWithEvent(value: string): boolean {
  if (typeof document === "undefined" || !document.execCommand) return false;
  let written = false;
  function onCopy(event: ClipboardEvent) {
    event.preventDefault();
    if (!event.clipboardData) return;
    event.clipboardData.setData("text/plain", value);
    written = true;
  }
  document.addEventListener("copy", onCopy, true);
  try {
    return document.execCommand("copy") && written;
  } catch {
    return false;
  } finally {
    document.removeEventListener("copy", onCopy, true);
  }
}
