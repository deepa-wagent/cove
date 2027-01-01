import { afterEach, expect, test, vi } from "vitest";
import * as client from "./client";
import { searchLocalDocuments, searchProjectDocuments } from "./local-models";

afterEach(() => vi.restoreAllMocks());

test("semantic document searches keep the existing request format", async () => {
  const request = vi.spyOn(client, "request").mockResolvedValue({});
  await searchLocalDocuments(["a"], "budget");
  await searchProjectDocuments("project-1", ["a"], "budget", undefined, 0, "bge-small-zh", false, "semantic");
  for (const [, init] of request.mock.calls) {
    expect(JSON.parse(String(init?.body))).toEqual({ document_ids: ["a"], query: "budget", minimum_similarity: 0 });
  }
});

test("hybrid document search keeps scope, embedding model, cutoff, reranking and cancellation", async () => {
  const request = vi.spyOn(client, "request").mockResolvedValue({});
  const signal = new AbortController().signal;
  await searchLocalDocuments(["a"], "COVE-128", signal, 0.25, "bge-small-zh", true, "hybrid");
  await searchProjectDocuments("project-1", ["a"], "COVE-128", signal, 0.25, "other-model", true, "hybrid");
  expect(request.mock.calls.map(([url]) => url)).toEqual([
    "/api/local-documents/search",
    "/api/local-documents/search?project_id=project-1&embedding_model=other-model",
  ]);
  for (const [, init] of request.mock.calls) {
    expect(init?.method).toBe("POST");
    expect(init?.signal).toBe(signal);
    expect(JSON.parse(String(init?.body))).toEqual({
      document_ids: ["a"], query: "COVE-128", minimum_similarity: 0.25, rerank: true, mode: "hybrid",
    });
  }
});

test("approximate mode is explicit for both search scopes", async () => {
  const request = vi.spyOn(client, "request").mockResolvedValue({});
  await searchLocalDocuments(["a"], "orchard", undefined, 0, undefined, false, "approximate");
  await searchProjectDocuments("p", ["b"], "orchard", undefined, 0, undefined, false, "approximate");
  expect(request.mock.calls.map(([, init]) => JSON.parse(String(init?.body)).mode)).toEqual(["approximate", "approximate"]);
});
