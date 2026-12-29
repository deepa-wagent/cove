import { useEffect, useRef, type RefObject } from "react";
import type { AnswerSource } from "./AnswerActions";
import { readingAnswer, useLocalSpeech } from "./LocalSpeech";

const name = "cove-read-aloud";

// The service's normalized sentences omit Markdown. Match against rendered
// text nodes, in order, without changing the DOM or user text selections.
export function speechRanges(root: HTMLElement, sentences: string[], includeCode: boolean) {
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  const points: { node: Node; offset: number }[] = [];
  let text = "";
  let node;
  while ((node = walker.nextNode())) {
    const parent = node.parentElement;
    if (parent?.closest('[data-reasoning],[data-visual-content],button,[role=alert],[aria-hidden=true],[hidden],script,style') ||
        !includeCode && parent?.closest("code,pre")) continue;
    const content = node.textContent ?? "";
    for (let i = 0; i < content.length; i++) {
      if (/\s/.test(content[i])) continue;
      text += content[i];
      points.push({node, offset: i});
    }
  }
  let cursor = 0;
  return sentences.map(sentence => {
    const compact = sentence.replace(/\s/g, "");
    if (!compact) return;
    const index = text.indexOf(compact, cursor);
    if (index < 0) return;
    cursor = index + compact.length;
    const range = document.createRange();
    range.setStart(points[index].node, points[index].offset);
    range.setEnd(points[cursor - 1].node, points[cursor - 1].offset + 1);
    return range;
  });
}

export function useSpeechHighlight(source: AnswerSource, root: RefObject<HTMLElement | null>) {
  const speech = useLocalSpeech();
  const state = speech?.playback;
  const active = readingAnswer(state, source);
  const sentences = active ? state?.job?.sentences : undefined;
  const current = active ? state?.sentence : undefined;
  const includeCode = !!speech?.settings?.include_code || !!state?.selection;
  const seek = useRef(speech?.seekSentence);
  seek.current = speech?.seekSentence;
  useEffect(() => {
    const element = root.current;
    if (!element || !sentences?.length) return;
    let ranges: ReturnType<typeof speechRanges>;
    const registry = globalThis.CSS?.highlights;
    const paint = registry && typeof Highlight !== "undefined" ? registry.get(name) ?? new Highlight() : undefined;
    if (paint) registry.set(name, paint);
    let highlighted: Range | undefined;
    function refresh() {
      if (highlighted) paint?.delete(highlighted);
      ranges = speechRanges(element!, sentences!, includeCode);
      highlighted = current === undefined ? undefined : ranges[current];
      if (highlighted) paint?.add(highlighted);
    }
    function click(event: MouseEvent) {
      if (!event.detail || event.defaultPrevented || event.button || event.metaKey ||
          event.altKey || event.ctrlKey || event.shiftKey || window.getSelection()?.isCollapsed === false ||
          (event.target instanceof Element && event.target.closest("a,button,input,[role=button],[contenteditable]"))) return;
      const caret = document.caretPositionFromPoint?.(event.clientX, event.clientY);
      const point = !caret && document.caretRangeFromPoint?.(event.clientX, event.clientY);
      const node = caret?.offsetNode ?? (point && point.startContainer);
      const offset = caret?.offset ?? (point && point.startOffset);
      if (!node || typeof offset !== "number") return;
      const index = ranges.findIndex(range => range?.isPointInRange(node, offset) &&
        !(node === range.endContainer && offset === range.endOffset));
      if (index >= 0) seek.current?.(index);
    }
    refresh();
    const observer = new MutationObserver(refresh);
    observer.observe(element, { childList: true, subtree: true, characterData: true, attributeFilter: ["hidden"] });
    element.addEventListener("click", click);
    return () => {
      element.removeEventListener("click", click);
      observer.disconnect();
      if (highlighted) paint?.delete(highlighted);
      if (paint && !paint.size) registry.delete(name);
    };
  }, [root, sentences, current, includeCode]);
}
