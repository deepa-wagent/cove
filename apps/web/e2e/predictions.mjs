import assert from "node:assert/strict";

export async function runPredictions({ cdp, evaluate, until, click, fill, snapshot, reloadPage, requests, pause }) {
  const field = "#generation-input";
  const suggestion = "Show the weekly coffee budget.";
  async function checkSource(label, name) {
    const point = await evaluate(`(() => {
      const rect = document.querySelector('[aria-label="Insert suggested reply"]').getBoundingClientRect();
      return { x: rect.left + rect.width / 2, y: rect.top + rect.height / 2 };
    })()`);
    await cdp("Input.dispatchMouseEvent", { type: "mouseMoved", ...point });
    await until(`[...document.querySelectorAll('[role="tooltip"]')].some(el => el.textContent === ${JSON.stringify(label)})`);
    await snapshot(name);
    for (const offset of [30, 80, 120]) {
      await cdp("Input.dispatchMouseEvent", { type: "mouseMoved", x: point.x - offset, y: point.y });
    }
    await until(`!document.querySelector('[role="tooltip"]')`);
  }
  async function appearance() {
    await click('button[aria-label="Settings"]');
    await until("!!document.querySelector('#settings-general')");
    await click('[data-setting="chat-appearance"]');
    await until("!!document.querySelector('#modelPredictions')");
  }
  async function state(master, model) {
    await until(`document.querySelector('#followUpSuggestions')?.getAttribute('aria-checked') === '${master}' &&
      document.querySelector('#modelPredictions')?.getAttribute('aria-checked') === '${model}' &&
      document.querySelector('#modelPredictions')?.disabled === ${!master}`);
  }
  const closeSettings = () => click('button[aria-label="Close settings"]');
  async function toggle(expected) {
    await appearance();
    await state(true, !expected);
    await click("#modelPredictions");
    await until(`document.querySelector('#modelPredictions')?.getAttribute('aria-checked') === '${expected}'`);
    if (expected) {
      await evaluate("document.querySelector('#modelPredictions').scrollIntoView({block:'center'})");
      assert(await evaluate(`document.querySelector('label[for="modelPredictions"]').getBoundingClientRect().left >
        document.querySelector('label[for="followUpSuggestions"]').getBoundingClientRect().left`));
      await snapshot("predictions-setting");
      await click("#followUpSuggestions");
      await until('document.querySelector("#modelPredictions").disabled');
      await snapshot("predictions-setting-disabled");
      await click("#followUpSuggestions");
      await until(`document.querySelector('#modelPredictions').getAttribute('aria-checked') === 'false'`);
      await click("#modelPredictions");
      await until(`document.querySelector('#modelPredictions').getAttribute('aria-checked') === 'true'`);
    }
    await click('button[aria-label="Close settings"]');
  }
  async function sendOne(text, count) {
    await fill(field, text);
    await click('button[aria-label="Send message"]');
    await until(`document.body.innerText.split("Browser answer from model-one").length === ${count + 1}
      && !document.querySelector('button[aria-label="Stop generation"]')`);
  }
  async function switchToOtherChat(answers) {
    await click("button.conversation:not(.conversation--selected)");
    await until(`document.body.innerText.split("Browser answer from model-one").length === ${answers + 1}
      && !document.querySelector('#generation-input')?.disabled`);
  }
  await appearance();
  await state(true, false);
  await closeSettings();
  if (process.env.COVE_BROWSER_SCENARIO === "prediction-controls") {
    return runControls({ cdp, evaluate, until, click, fill, snapshot, reloadPage, requests, pause,
      appearance, closeSettings, state, sendOne, toggle });
  }
  await sendOne("I buy a coffee every morning.", 1);
  await pause(500);
  assert.equal(requests.length, 1);
  await toggle(true);
  assert.equal(requests.length, 1);
  await sendOne("Budget for five workdays.", 2);
  await until(`document.querySelector('#generation-input')?.placeholder === "${suggestion}"`);
  assert.equal(requests.length, 3);
  assert.equal(requests[2].model, requests[1].model);
  assert.equal(requests[2].tools, undefined);
  assert.deepEqual(requests[2].messages.slice(1, -1).map(m => m.content), [
    "I buy a coffee every morning.", "Browser answer from model-one",
    "Budget for five workdays.", "Browser answer from model-one",
  ]);
  await click(field);
  await snapshot("predictions-composer");
  await checkSource("AI prediction · Model One", "suggestion-model");
  for (const type of ["keyDown", "keyUp"])
    await cdp("Input.dispatchKeyEvent", { type, key: "Tab", code: "Tab", windowsVirtualKeyCode: 9 });
  await until(`document.querySelector('#generation-input').value === "${suggestion}"`);
  assert.equal(requests.length, 3);
  await fill(field, "");
  await reloadPage();
  await until("!!document.querySelector('#generation-input')");
  await pause(500);
  assert.equal(requests.length, 3);
  await sendOne("Try a different cup.", 3);
  for (let i = 0; i < 80 && requests.length < 5; ++i) await pause(50);
  assert.equal(requests.length, 5);
  await fill(field, "Typing my own next message.");
  await pause(850);
  assert.equal(await evaluate("document.querySelector('#generation-input').value"), "Typing my own next message.");
  await fill(field, "");
  await pause(350);
  assert.equal(await evaluate("!!document.querySelector('[aria-label=\"Insert suggested reply\"]')"), false);
  assert.equal(requests.length, 5);
  await click('button[aria-label="New conversation"]');
  await until('!document.body.innerText.includes("Browser answer from model-one")');
  await sendOne("Compare coffee and tea.", 1);
  await until('!!document.querySelector(\'[aria-label="Insert suggested reply"]\')');
  assert.equal(requests.length, 7);
  assert.equal(requests[6].messages.length, 4);
  await switchToOtherChat(3);
  assert.equal(await evaluate(`!!document.querySelector('[aria-label="Insert suggested reply"]')`), false);
  await switchToOtherChat(1);
  await until(`document.querySelector('#generation-input')?.placeholder === "${suggestion}"`);
  await checkSource("AI prediction · Model One", "suggestion-restored");
  assert.equal(requests.length, 7);
  await click(field);
  for (const type of ["keyDown", "keyUp"])
    await cdp("Input.dispatchKeyEvent", { type, key: "Escape", code: "Escape", windowsVirtualKeyCode: 27 });
  await until('!document.querySelector(\'[aria-label="Insert suggested reply"]\')');
  await switchToOtherChat(3);
  await switchToOtherChat(1);
  await pause(350);
  assert.equal(await evaluate(`!!document.querySelector('[aria-label="Insert suggested reply"]')`), false);
  assert.equal(requests.length, 7);
  await click('button[title="Edit prompt and branch"]');
  await until(`!!document.querySelector('[role="dialog"] textarea')`);
  await fill('[role="dialog"] textarea', "How about a cup of tea?");
  await evaluate(`[...document.querySelectorAll('[role="dialog"] button')].find(e => e.textContent.includes('Send in new branch')).click()`);
  await until(`document.body.innerText.includes("How about a cup of tea?") &&
    document.querySelector('#generation-input')?.placeholder === "${suggestion}"`);
  assert.equal(requests.length, 9);
  assert.equal(requests[8].messages.at(-3).content, "How about a cup of tea?");
  assert.equal(requests[8].messages.length, 4);
  assert.equal(requests[8].stream_options, undefined);
  const local = "Which would you choose and why?";
  await sendOne("Compare espresso and tea.", 2);
  await until(`document.querySelector('#generation-input')?.placeholder === "${local}"`);
  await checkSource("Local suggestion", "suggestion-fallback");
  assert.equal(requests.length, 11);
  await sendOne("My laptop is slow.\nShould I upgrade?", 3);
  await until("document.querySelector('#generation-input')?.placeholder.includes('hold off on upgrading')");
  await checkSource("Local suggestion", "suggestion-reasoning-fallback");
  assert.equal(requests.length, 13);
  await toggle(false);
  await sendOne("Compare espresso and tea.", 4);
  await until(`document.querySelector('#generation-input')?.placeholder === "${local}"`);
  await checkSource("Local suggestion", "suggestion-local");
  await click('[aria-label="Insert suggested reply"]');
  await until(`document.querySelector('#generation-input').value === "${local}"`);
  assert.equal(requests.length, 14);
  await fill(field, "");
  await click('button[aria-label="New conversation"]');
  await until('!document.body.innerText.includes("Browser answer from model-one")');
  await toggle(true);
  await fill(field, "Interactive fixture story");
  await click('button[aria-label="Send message"]');
  await until('document.body.innerText.includes("Continue story") && !document.querySelector(\'button[aria-label="Stop generation"]\')');
  const storyDraft = "document.querySelector('#generation-input')?.placeholder === 'Start with a mysterious visitor.'";
  await until(storyDraft);
  await checkSource("AI prediction · Model One", "suggestion-story");
  assert.equal(requests.length, 16);
  const recentText = () => requests.at(-1).messages.slice(1, -1).map(m => m.content.replace(/\s+/g, " "));
  const storyText = ["Interactive fixture story", "Let us explore together. Which direction would you like?"];
  assert.deepEqual(recentText(), storyText);
  for (let turn = 1; turn <= 4; turn++) {
    await sendOne("Continue with plain text " + turn, turn);
    await until(`document.querySelector('#generation-input')?.placeholder === "${suggestion}"`);
    assert.equal(requests.length, 16 + turn * 2);
    if (turn < 4) assert.deepEqual(recentText().slice(0, 2), storyText);
    else assert.equal(recentText()[0], "Continue with plain text 1");
    assert.doesNotMatch(JSON.stringify(requests.at(-1).messages), /footprints|cove-card|next_action/);
  }
  console.log("PASS: only prose before and after the card reaches predictions across four turns");
  await toggle(false);
  const absent = `!document.querySelector('[aria-label="Insert suggested reply"]')`;
  await until(absent);
  await appearance();
  await click("#modelPredictions");
  await state(true, true);
  await closeSettings();
  await pause(500);
  assert(await evaluate(absent));
  assert.equal(requests.length, 24);
  await sendOne("Another plain text turn", 5);
  await until(`document.querySelector('#generation-input')?.placeholder === "${suggestion}"`);
  await appearance();
  await evaluate(`[...document.querySelectorAll('button')].find(b => b.textContent.trim() === "Reset chat appearance").click()`);
  await state(true, false);
  await closeSettings();
  await until(absent);
  await sendOne("Compare espresso and tea.", 6);
  await until(`document.querySelector('#generation-input')?.placeholder === "${local}"`);
  await pause(350);
  assert.equal(requests.length, 27);
  console.log("PASS: revoking visible predictions, re-enabling without stale results, reset returns to local only");

  await click('button[aria-label="New conversation"]');
  await until('!document.body.innerText.includes("Browser answer from model-one")');
  await toggle(true);
  const submit = async (text) => {
    await fill(field, text);
    await click('button[aria-label="Send message"]');
  };
  await submit("hello");
  await until("document.querySelector('#generation-input')?.placeholder === 'What can you help me with?'");
  assert.equal(requests.length, 29);
  assert.deepEqual(recentText(), ["hello", "Hello! How can I help you today?"]);
  await checkSource("AI prediction · Model One", "suggestion-hello");
  await submit("hello");
  await until('document.body.innerText.split("Hello! How can I help you today?").length === 3');
  await pause(700);
  assert.equal(requests.length, 31);
  assert.equal(requests.at(-1).messages.at(-3).content, "hello");
  assert(await evaluate(absent));
  console.log("PASS: short greetings trigger prediction and an explicit NONE leaves no stale draft");

  await click('button[aria-label="New conversation"]');
  await until('!document.body.innerText.includes("Hello! How can I help you today?")');
  await submit("Interactive fixture story");
  await until(storyDraft);
  await click('section[aria-label="Interactive reply"] [role=radio]');
  await evaluate(`[...document.querySelectorAll("button")].find(e => e.textContent.trim() === "Continue story").click()`);
  await until(`document.querySelectorAll('section[aria-label="Interactive reply"]').length === 2 &&
    !document.querySelector('button[aria-label="Stop generation"]')`);
  await pause(550);
  assert.equal(requests.length, 34);
  assert.match(requests.at(-1).messages.at(-1).content, /interaction-v1/);
  assert(await evaluate(absent));
  await sendOne("Continue in prose.", 1);
  await until(`document.querySelector('#generation-input')?.placeholder === "${suggestion}"`);
  assert.equal(requests.length, 36);
  assert.deepEqual(recentText(), [...storyText, "Continue in prose.", "Browser answer from model-one"]);
  console.log("PASS: no prediction on submission and no card selection or summary in subsequent predictions");

  await sendOne("Tell me about black holes.", 2);
  const chips = `[aria-label="Suggested follow-ups"] button`;
  await until(`document.querySelector('${chips}')?.textContent.includes("Key takeaways")`);
  assert(await evaluate(absent));
  assert.equal(requests.length, 38);
  await snapshot("suggestion-buttons-fallback");
  await click(chips);
  await until(`document.querySelector('#generation-input').value === "Summarize the three things most worth remembering."`);
  assert.equal(requests.length, 38);
  await fill(field, "");
  await sendOne("Back to the story.", 3);
  await until(`document.querySelector('#generation-input')?.placeholder === "${suggestion}"`);
  assert.equal(await evaluate(`!!document.querySelector('${chips}')`), false);
  assert.equal(requests.length, 40);
  console.log("PASS: failed prediction restores working local buttons and the next turn can predict again");
}

async function runControls({ cdp, evaluate, until, click, fill, snapshot, reloadPage, requests, pause,
  appearance, closeSettings, state, sendOne, toggle }) {
  const field = "#generation-input";
  const hasTab = "!!document.querySelector('[aria-label=\"Insert suggested reply\"]')";
  const isLocal = "document.querySelector('#generation-input')?.placeholder === 'Which would you choose and why?'";
  const isModel = "document.querySelector('#generation-input')?.placeholder === 'Show the weekly coffee budget.'";
  async function noTab(expectedRequests) {
    await pause(500);
    assert.equal(await evaluate(hasTab), false);
    assert.equal(requests.length, expectedRequests);
  }
  async function change(selector, master, model) {
    await appearance();
    await click(selector);
    await state(master, model);
    await closeSettings();
  }
  await change("#modelPredictions", true, true);
  await change("#followUpSuggestions", false, false);
  await reloadPage();
  await until("!!document.querySelector('#generation-input')");
  await appearance();
  await state(false, false);
  await closeSettings();
  await sendOne("Compare espresso and tea.", 1);
  await noTab(1);
  assert.equal(await evaluate("!!document.querySelector('[aria-label=\"Suggested follow-ups\"]')"), false);
  await change("#followUpSuggestions", true, false);
  await until(isLocal);
  await change("#modelPredictions", true, true);
  await until(isLocal);
  await pause(350);
  assert.equal(requests.length, 1);
  console.log("PASS: master off, reload, child disabled and reset, local only, no retrospective provider calls");

  await sendOne("Compare the routes.", 2);
  await noTab(3);
  await sendOne("Compare two prices.", 3);
  await until(isLocal);
  assert.equal(requests.length, 5);
  await sendOne("Compare two jackets.", 4);
  for (let i = 0; i < 60 && requests.length < 7; i++) await pause(50);
  assert.equal(requests.length, 7);
  assert.equal(await evaluate(hasTab), false);
  await toggle(false);
  await until(isLocal);
  await change("#modelPredictions", true, true);
  await until(isLocal);
  await pause(350);
  assert.equal(requests.length, 7);
  console.log("PASS: explicit abstention, malformed output, disable while predicting, no retry");

  await sendOne("Tell me about a coffee budget.", 5);
  await until(isModel);
  assert.equal(requests.length, 9);
  assert.equal(requests.at(-1).messages.length, 10);
  await cdp("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 1, mobile: true });
  await until(hasTab);
  await pause(300);
  assert(await evaluate("(() => {" +
    "const rect = document.querySelector('[aria-label=\"Insert suggested reply\"]').getBoundingClientRect();" +
    "return rect.left > 0 && rect.right <= innerWidth && rect.bottom <= innerHeight && rect.width > 0;" +
  "})()"));
  await snapshot("suggestion-narrow");
  await cdp("Emulation.setDeviceMetricsOverride", { width: 1440, height: 900, deviceScaleFactor: 1, mobile: false });
  await until(isModel);
  await click(field);
  await cdp("Input.imeSetComposition", { text: "ka", selectionStart: 2, selectionEnd: 2 });
  await until("document.querySelector('#generation-input')?.value === 'ka'");
  assert.equal(await evaluate(hasTab), false);
  await cdp("Input.insertText", { text: "\u5496" });
  await until("document.querySelector('#generation-input')?.value === '\u5496'");
  await fill(field, "");
  await noTab(9);
  console.log("PASS: four-turn context limit, narrow viewport, IME composition, no draft overwrite");

  await sendOne("A second budget.", 6);
  await until(isModel);
  await reloadPage();
  await until("document.body.innerText.includes('A second budget.')");
  await noTab(11);
  await appearance();
  await state(true, true);
  await closeSettings();
  await click('button[aria-label="Enter Focus mode"]');
  await until("document.querySelector('main').dataset.focusMode === 'true'");
  await sendOne("Compare espresso and tea.", 7);
  await noTab(12);
  for (const type of ["keyDown", "keyUp"])
    await cdp("Input.dispatchKeyEvent", { type, key: "Escape", code: "Escape", windowsVirtualKeyCode: 27 });
  await until("document.querySelector('main').dataset.focusMode !== 'true'");
  await fill(field, "Slow fixture");
  await click('button[aria-label="Send message"]');
  await until("document.body.innerText.split('Browser answer from model-one').length === 9");
  await click('button[aria-label="Stop generation"]');
  await until("!document.querySelector('button[aria-label=\"Stop generation\"]')");
  await noTab(13);
  console.log("PASS: reload with active suggestion, no history charges, Focus mode, stopped reply");
}
