import { expect, test } from "vitest";
import { recordingSegments } from "./studio-audio";

test("managed speech keeps nonempty reviewed passages and their exact boundaries", () => {
  const segments = [
    { start: 0, end: 1, text: "  First" },
    { start: 1, end: 1.2, text: " Second\n" },
    { start: 1.2, end: 2, text: "\t" },
    { start: 2, end: 3 },
  ];
  expect(recordingSegments(segments, false)).toEqual(segments.slice(0, 2));
});

test("word passages respect punctuation, length and time without changing the editor's source", () => {
  const segments = [
    { start: 0, end: 4, text: "one" },
    { start: 4, end: 8, text: " two" },
    { start: 8, end: 9, text: " three\u3002" },
    { start: 9, end: 9.5, text: "a".repeat(200) },
    { start: 9.5, end: 10, text: "b" },
  ];
  expect(recordingSegments(segments, true)).toEqual([{ start: 0, end: 8, text: "one two" }, ...segments.slice(2)]);
  expect(segments[0]).toEqual({ start: 0, end: 4, text: "one" });
});
