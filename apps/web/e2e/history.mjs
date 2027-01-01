import { markVisibleAction } from "./visible-action.mjs";
import assert from "node:assert/strict";
import path from "node:path";
import { DatabaseSync } from "node:sqlite";

function silentWav() {
  const data = Buffer.alloc(44 + 3 * 8000 * 2);
  data.write("RIFF");
  data.writeUInt32LE(data.length - 8, 4);
  data.write("WAVEfmt ", 8);
  data.writeUInt32LE(16, 16);
  data.writeUInt16LE(1, 20);
  data.writeUInt16LE(1, 22);
  data.writeUInt32LE(8000, 24);
  data.writeUInt32LE(16000, 28);
  data.writeUInt16LE(2, 32);
  data.writeUInt16LE(16, 34);
  data.write("data", 36);
  data.writeUInt32LE(data.length - 44, 40);
  return data.toString("base64");
}

/** Runs only against the harness's temporary database, fake Provider, and isolated browser. */
export async function runHistoryAcceptance({ api, cdp, evaluate, until, click, snapshot, reloadPage, profile, dataDir }) {
  const pause = ms => new Promise(resolve => setTimeout(resolve, ms));
  async function button(text, selector = "button") {
    const found = await markVisibleAction(cdp, selector, text, "data-history-action");
    assert(found, "History action is unavailable: " + text);
    await click('[data-history-action="true"]');
    await evaluate(`document.querySelector('[data-history-action]')?.removeAttribute('data-history-action')`);
  }
  async function choose(label, value) {
    await click(`[role="combobox"][aria-label="${label}"]`);
    await until(`!![...document.querySelectorAll('[role="option"]')].find(e=>e.textContent.trim()===${JSON.stringify(value)})`);
    await button(value, '[role="option"]');
  }
  async function escape() {
    await cdp("Input.dispatchKeyEvent", { type: "keyDown", key: "Escape", code: "Escape" });
    await cdp("Input.dispatchKeyEvent", { type: "keyUp", key: "Escape", code: "Escape" });
  }
  async function setSearch(value) {
    await click('input[aria-label="Search conversations"]');
    await evaluate(`document.querySelector('input[aria-label="Search conversations"]').select()`);
    await cdp("Input.insertText", { text: value });
  }
  async function waitPaused(id) {
    for (let i = 0; i < 80; i++) {
      const view = await api("/api/debates/" + id);
      if (view.session.status === "paused" && view.turns.every(turn => turn.state !== "streaming")) return;
      await pause(100);
    }
    throw new Error("History fixture did not pause");
  }
  async function debate(id, topic, status) {
    const created = await api("/api/debates", "POST", {
      client_request_id: id, topic,
      seats: ["model-one", "model-two"].map((model_id, index) => ({ provider_id: profile.id, model_id, role: index ? "Challenger" : "Advocate" })),
      rules: { version: 1, text: "State a concise public argument and a counterexample.", max_tokens: 512, checkpoint_every: 1, rotate: true },
    });
    if (status === "paused") {
      await api("/api/debates/" + created.id + "/control", "POST", { action: "pause" });
      await waitPaused(created.id);
    } else if (status === "stopped") await api("/api/debates/" + created.id + "/control", "POST", { action: "stop" });
    return created;
  }
  // Keep the fixture's accessible names independent of the host Mac's locale.
  await api("/api/settings", "PATCH", { ...await api("/api/settings"), locale: "en" });
  const recent = await api("/api/conversations", "POST", { title: "History recent chat" });
  const browser = await api("/api/conversations", "POST", { title: "Ask Cove in Chrome" });
  const older = await api("/api/conversations", "POST", { title: "History older pinned chat" });
  await api("/api/conversations/" + older.id, "PATCH", { pinned: true });
  const oldDebate = await debate("history-older", "History older debate", "paused");
  await debate("history-stopped", "History stopped debate", "stopped");
  const archived = await debate("history-archived", "History archived debate", "stopped");
  await api("/api/conversations/" + archived.id, "PATCH", { archived: true });
  const db = new DatabaseSync(path.join(dataDir, "cove.sqlite"));
  try {
    db.exec("PRAGMA busy_timeout=3000");
    db.prepare("UPDATE conversations SET kind='browser' WHERE id=?").run(browser.id);
    const oldTime = BigInt(Date.now() - 40 * 86400_000) * 1_000_000n;
    const update = db.prepare("UPDATE conversations SET updated_at=? WHERE id=?");
    for (const id of [older.id, oldDebate.id]) update.run(oldTime, id);
  } finally { db.close(); }
  const active = await debate("history-running", "History running debate", "running");
  await reloadPage();
  await until(`!!document.querySelector('.history-toolbar') && !![...document.querySelectorAll('.conversation')].find(e=>e.title==='History running debate'&&e.textContent.includes('Running'))`);
  assert(await evaluate(`parseFloat(getComputedStyle(document.querySelector('.history-toolbar h2')).fontSize)<=14`), "History toolbar heading must stay compact");
  await button(recent.title, '.conversation');
  await until(`!!document.querySelector('#generation-input')`);
  await click("#generation-input");
  await cdp("Input.insertText", { text: "Preserve this open chat draft." });
  await evaluate(`void(globalThis.historyDraft=document.querySelector('#generation-input'))`);
  // Studio reaches current library text without submitting or replacing a draft.
  await api("/api/chat-library", "POST", { kind: "memory", title: "Release label", body: "Use COVE-5120 for the old release." });
  await api("/api/chat-library", "POST", { kind: "canvas", title: "Launch notes", body: "Review COVE-512 for the next release." });
  for (const type of ["keyDown", "keyUp"]) {
    await cdp("Input.dispatchKeyEvent", { type, key: "k", code: "KeyK", modifiers: 4 });
  }
  await until(`document.activeElement?.getAttribute("aria-label")==="Search Cove"`);
  await cdp("Input.insertText", { text: "COVE-512" });
  await until(`document.querySelectorAll('[data-result]').length===2 && document.querySelector('[data-result]').textContent.includes("Exact match")`);
  await snapshot("studio-search");
  await button("Memory", '[aria-label="Search sources"] button');
  await until(`document.querySelectorAll('[data-result]').length===1 && document.querySelector('[data-result]').textContent.includes("Release label")`);
  await click("[data-result]");
  await until(`document.querySelector('[aria-label="Memory text"]')?.value.includes("COVE-5120")`);
  await click('button[aria-label="Close Studio"]');
  await until(`!document.querySelector('[aria-label="Memory text"]')`);
  // Exercise real media seeking without a model download or microphone access.
  await api("/api/studio/audio", "POST", {
    file: { name: "Design review.wav", data: silentWav() },
    segments: [
      { start: 0, end: 1, text: "Welcome to the design review." },
      { start: 1.5, end: 2.9, text: "Confirm the launch window with engineering." },
    ],
  });
  for (const [kind, title, body] of [
    ["memory", "Engineering handoff", "Include acceptance criteria in the launch checklist."],
    ["canvas", "QA checklist", "Test the launch build in English, Chinese and Japanese."],
    ["memory", "Release communications", "Send the launch notes to support before the rollout."],
    ["canvas", "Rollback procedure", "Restore the last stable build if the launch checks fail."],
    ["memory", "Approval process", "The launch needs approval from design and engineering."],
    ["canvas", "Launch review · January", [
      "We agreed to launch the new search experience in two steps. The first release covers personal recordings, saved conversations and the document library.",
      "Decisions",
      "1. Keep exact document search as the default. Show the optional ranking modes next to the search field.",
      "2. Open a matched recording at the start of the passage and wait for the listener to press Play.",
      "3. Preserve the active chat draft while reviewing a result.",
      "Next review",
      "Engineering will confirm the rollout window after QA checks the mobile layout and keyboard navigation.",
    ].join("\n\n")],
  ]) await api("/api/chat-library", "POST", { kind, title, body });
  await click('a[aria-label="Cove Search"]');
  await until(`location.pathname==="/search" && !!document.querySelector('[data-search-row]')`);
  await click('input[aria-label="Search Cove"]');
  await cdp("Input.insertText", { text: "launch" });
  async function previewResult(title) {
    await until(`document.querySelectorAll("[data-search-row]").length===8`);
    const index = await evaluate(`[...document.querySelectorAll("[data-search-row]")].findIndex(row=>row.textContent.includes(${JSON.stringify(title)}))`);
    assert(index >= 0, "Missing search fixture");
    await click(`[data-search-row]:nth-child(${index + 1})`);
  }
  await previewResult("Launch review");
  await until(`document.querySelector('[aria-label="Search preview"]')?.textContent.includes("two steps")`);
  assert(await evaluate(`!location.search && !location.hash && document.querySelector("main[aria-hidden=true]").inert`), "Search must keep the draft inert and the query private");
  await snapshot("search-page");
  await previewResult("Design review.wav");
  await until(`Math.abs(document.querySelector('[aria-label="Saved recording"] audio')?.currentTime - 1.5)<0.01`);
  await snapshot("search-audio");
  await button("Documents", '[aria-label="Search sources"] button');
  await until(`document.querySelector('[aria-label="What are you looking for?"]')?.value==="launch"`);
  await snapshot("search-documents");
  await button("All", '[aria-label="Search sources"] button');
  await until(`document.querySelectorAll("[data-search-row]").length===8`);
  await cdp("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 1, mobile: true });
  await until(`!document.querySelector('[aria-label="Search preview"]')`);
  await snapshot("search-mobile");
  await previewResult("Launch review");
  await until(`document.querySelector('[aria-label="Search preview"]')?.textContent.includes("two steps")`);
  assert(await evaluate(`document.documentElement.scrollWidth<=innerWidth`), "Search overflowed the mobile viewport");
  await click('[aria-label="Back to results"]');
  await until(`document.querySelector("[data-search-row]")?.getClientRects().length>0`);
  await cdp("Emulation.setDeviceMetricsOverride", { width: 1440, height: 900, mobile: false, deviceScaleFactor: 1 });
  await click('[aria-label="Back to workspace"]');
  await until(`location.pathname==="/" && !document.querySelector('main[aria-label="Cove Search"]')`);
  assert(await evaluate(`document.querySelector('#generation-input')===historyDraft && historyDraft.value==='Preserve this open chat draft.'`), "The search page changed the open chat draft");
  for (const type of ["keyDown", "keyUp"]) {
    await cdp("Input.dispatchKeyEvent", { type, key: "k", code: "KeyK", modifiers: 4 });
  }
  await until(`document.activeElement?.getAttribute("aria-label")==="Search Cove"`);
  await cdp("Input.insertText", { text: "launch" });
  await button("Memory", '[aria-label="Search sources"] button');
  await click('[aria-label="Open search page"]');
  await until(`location.pathname==="/search" && document.querySelector('input[aria-label="Search Cove"]')?.value==="launch" && document.querySelectorAll("[data-search-row]").length===3`);
  await click('[aria-label="Back to workspace"]');
  await until(`location.pathname==="/" && !document.querySelector('main[aria-label="Cove Search"]')`);
  for (const type of ["keyDown", "keyUp"]) {
    await cdp("Input.dispatchKeyEvent", { type, key: "k", code: "KeyK", modifiers: 4 });
  }
  await until(`document.activeElement?.getAttribute("aria-label")==="Search Cove"`);
  await button("Audio", '[aria-label="Search sources"] button');
  await until(`document.querySelector('[data-result]')?.textContent.includes("Design review.wav")`);
  await click('input[aria-label="Search Cove"]');
  await cdp("Input.insertText", { text: "engineering" });
  await until(`document.querySelector('[data-result]')?.textContent.includes("launch window")`);
  await click("[data-result]");
  const player = `document.querySelector('[aria-label="Saved recording"] audio')`;
  await until(`Math.abs(${player}?.currentTime - 1.5)<0.01 && ${player}.paused`);
  await snapshot("studio-audio");
  await click('[aria-label="Seek in transcript"] button');
  await until(`${player}?.currentTime===0 && ${player}.paused`);
  await click('button[aria-label="Delete recording"]');
  await button("Delete", '[aria-label="Recording timeline"] button');
  await until(`!document.querySelector('[aria-label="Recording timeline"]') && !document.querySelector("[data-result]")`);
  assert.equal((await api("/api/studio/audio")).length, 0);
  await click('button[aria-label="Close Studio"]');
  await until(`!document.querySelector('input[aria-label="Search Cove"]')`);
  assert(await evaluate(`document.querySelector('#generation-input')===historyDraft && historyDraft.value==='Preserve this open chat draft.'`), "Opening a search result changed the draft");
  await snapshot("history-desktop");
  await click('button[aria-label="Filter history"]');
  await until(`!!document.querySelector('[data-slot="popover-content"]')`);
  await snapshot("history-filter-menu");
  await click('[role="radio"][aria-label="Browser"]');
  await escape();
  await until(`document.querySelectorAll('.conversation-row').length===1 && !!document.querySelector('.conversation-row[data-kind="browser"] time')`);
  await snapshot("history-browser");
  await click(".conversation-list__section-label");
  await until(`!!document.querySelector('.conversation-list__section-label[aria-expanded="false"]') && document.querySelector('.conversation').getClientRects().length===0`);
  await setSearch("Chrome");
  await until(`document.querySelectorAll('.conversation-row').length===1 && document.querySelector('.conversation').title==='Ask Cove in Chrome' && document.querySelector('.conversation').getClientRects().length>0`);
  await click('button[aria-label="Clear search"]');
  await until(`document.querySelector('input[aria-label="Search conversations"]').value===''`);
  await click('button[aria-label="Filter history"]');
  await click('[role="radio"][aria-label="Debate"]');
  await choose("Last activity", "Last 7 days");
  await escape();
  await until(`!document.querySelector('[data-slot="popover-content"]')`);
  const titles = await evaluate(`[...document.querySelectorAll('.conversation')].map(e=>e.title)`);
  assert(titles.includes("History running debate") && titles.includes("History stopped debate"));
  assert(!titles.includes(older.title) && !titles.includes(oldDebate.topic) && !titles.includes(recent.title), "Type and activity must compose for pinned and ordinary history");
  assert(await evaluate(`document.querySelector('#generation-input')===historyDraft && historyDraft.value==='Preserve this open chat draft.'`), "History filtering navigated away from the draft");
  await snapshot("history-filtered");
  await setSearch("History running");
  await until(`document.querySelectorAll('.conversation-row').length===1 && document.querySelector('.conversation').title==='History running debate'`);
  await snapshot("history-filtered-search");
  await api("/api/debates/" + active.id + "/control", "POST", { action: "pause" });
  await waitPaused(active.id);
  await until(`document.querySelector('.conversation').textContent.includes('Paused')`);
  await setSearch("");
  await until(`document.querySelectorAll('.conversation-row').length===2`);
  await click("#generation-input");
  await evaluate(`document.querySelector('#generation-input').select()`);
  await cdp("Input.insertText", { text: "" });
  await until(`document.querySelector('#generation-input').value===''`);
  await reloadPage();
  await until(`!!document.querySelector('button[aria-label="Clear type filter"]') && document.querySelectorAll('.conversation-row').length===2`);
  await click('button[aria-label="Archived chats"]');
  await until(`document.querySelectorAll('.conversation-row').length===1 && document.querySelector('.conversation').title==='History archived debate'`);
  await snapshot("history-archived");
  await click('button[aria-label="All chats"]');
  await until(`document.querySelectorAll('.conversation-row').length===2`);
  await setSearch("no matching history fixture");
  await until(`document.body.textContent.includes('No conversations match these filters.')`);
  await snapshot("history-filter-empty");
  await setSearch("");
  await until(`document.querySelectorAll('.conversation-row').length===2`);
  await cdp("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 1, mobile: true });
  await until(`!!document.querySelector('button[aria-label="Expand sidebar"]')`);
  await click('button[aria-label="Expand sidebar"]');
  await until(`!!document.querySelector('#conversation-sidebar .history-toolbar')`);
  await click('button[aria-label="Filter history"]');
  await click('[role="radio"][aria-label="Chat"]');
  await snapshot("history-mobile-menu");
  await escape();
  await until(`!document.querySelector('[data-slot="popover-content"]')`);
  assert(await evaluate(`!!document.querySelector('#conversation-sidebar') && document.querySelector('.conversation').title==='History recent chat'`), "Mobile filtering dismissed its sidebar or lost its scope");
  await snapshot("history-mobile");
  assert(await evaluate(`document.documentElement.scrollWidth<=innerWidth`), "History overflowed the mobile viewport");
  await click('button[aria-label="Filter history"]');
  await button("Reset filters", '[data-slot="popover-content"] button');
  await escape();
  await until(`!document.querySelector('[data-slot="popover-content"]')`);
  assert(await evaluate(`!document.querySelector('button[aria-label="Clear type filter"]') && [...document.querySelectorAll('.conversation')].some(e=>e.title==='History older pinned chat')`), "Reset must restore older pinned history");

  // Exercise a second page and DOM window on the same production sidebar.
  await cdp("Emulation.setDeviceMetricsOverride", { width: 1440, height: 900, mobile: false, deviceScaleFactor: 1 });
  for (let i = 0; i < 145; i++) {
    await api("/api/conversations", "POST", { title: "Paged chat " + i });
  }
  await reloadPage();
  const nav = "document.querySelector('nav.conversation-list')";
  await until(`${nav}?.textContent.includes("Load more chats") && !!document.querySelector('[title="Paged chat 144"]')`);
  assert(await evaluate(`${nav}.querySelectorAll('.conversation').length < 95`), "The sidebar must window a long group");
  await evaluate(`${nav}.scrollTop = ${nav}.scrollHeight`);
  await button("Load more chats", "nav.conversation-list button");
  await until(`!${nav}.textContent.includes("Load more chats")`);
  await until(`(() => { const n = ${nav}; n.scrollTop = n.scrollHeight; return !!n.querySelector('[title="Paged chat 0"]'); })()`);
  assert(await evaluate(`${nav}.querySelectorAll('.conversation').length < 100`), "Old pages stayed mounted");
}
