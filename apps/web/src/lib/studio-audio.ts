import type { LocalToolResult, StudioAudioSegment } from "@cove/api-contract";

export const audioTypes = new Map([
  ["wav", "audio/wav"], ["m4a", "audio/mp4"], ["mp3", "audio/mpeg"],
  ["aac", "audio/aac"], ["aiff", "audio/aiff"], ["caf", "audio/x-caf"], ["flac", "audio/flac"],
]);

// System speech returns individual words with their original separators. Group them for
// phrase search without inserting spaces or changing the source intervals in the editor.
export function recordingSegments(source: NonNullable<LocalToolResult["segments"]>, wordTiming: boolean) {
  const segments: StudioAudioSegment[] = [];
  for (const { start, end, text } of source) {
    if (!text?.trim()) continue;
    const previous = segments.at(-1);
    if (wordTiming && previous && start - previous.end <= 1 && end - previous.start <= 8 &&
        previous.text.length + text.length <= 200 && !/[.!?\u3002\uff01\uff1f]\s*$/u.test(previous.text)) {
      previous.end = end;
      previous.text += text;
    } else {
      segments.push({ start, end, text });
    }
  }
  return segments;
}
