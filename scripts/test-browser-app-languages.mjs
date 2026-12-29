// Build with the selected author toolchains, then exercise the real, isolated
// developer preview. Set COVE_TEST_SERVICE to a built Local Service to also
// import and open every package as an installed app.
// Set COVE_TEST_MODEL=llama3.2:3b to test AI and approval against local Ollama.
// Set COVE_TEST_UNGRANTED=1 to exercise the compiled AI error paths without a model.
// Usage: node scripts/test-browser-app-languages.mjs BINARY [go rust ...]
import assert from "node:assert/strict";
import { execFileSync, spawn } from "node:child_process";
import { once } from "node:events";
import { mkdtemp, readFile, rm } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { createInterface } from "node:readline";
import { boundedCDP, callBrowserFunction, debuggerSocket, debugPort, waitForBrowserState } from "./browser-test-transport.mjs";
import { startModel, useGeneration } from "./browser-app-language-model.mjs";
import { stopTestProcess } from "./test-process.mjs";

const ungranted = process.env.COVE_TEST_UNGRANTED === "1";
assert.ok(!ungranted || !process.env.COVE_TEST_MODEL, "Use only one AI test mode");
const binary = path.resolve(process.argv[2] ?? ".artifacts/coveapp");
const languages = process.argv.length > 3 ? process.argv.slice(3) :
  ["go", "java", "kotlin", "python", "dart", "rust", "swift"];
const root = await mkdtemp(path.join(os.tmpdir(), "cove-languages-"));
const profile = path.join(root, "chrome");
const chrome = spawn(process.env.COVE_BROWSER_BIN ?? "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
  ["--headless=new", "--no-first-run", "--no-default-browser-check", "--disable-sync",
   "--remote-debugging-port=0", "--user-data-dir=" + profile, "about:blank"], { stdio: "ignore" });
let port;
async function connect(match) {
  let target;
  await waitForBrowserState(async signal => {
    const list = await (await fetch("http://127.0.0.1:" + port + "/json/list", {signal})).json();
    target = list.find(match);
    return target;
  }, "Preview frame");
  const socket = new WebSocket(debuggerSocket(target.webSocketDebuggerUrl, port));
  await once(socket, "open", {signal: AbortSignal.timeout(5000)});
  return socket;
}
// The normal service enforces startup migrations and instance grants.
let service, ai;
async function startInstaller() {
  const data = path.join(root, "service");
  service = spawn(process.env.COVE_TEST_SERVICE,
    ["--data-dir", data, "--port", "19632", "--control-token", crypto.randomUUID()],
    { stdio: ["ignore", "pipe", "ignore"], env: {...process.env, COVE_DATA_DIR: data} });
  const lines = createInterface({input: service.stdout});
  const [line] = await once(lines, "line", {signal: AbortSignal.timeout(15000)});
  const {url, launch_token} = JSON.parse(line);
  const launch = await fetch(url + "/launch?token=" + encodeURIComponent(launch_token), {redirect: "manual"});
  assert.equal(launch.status, 303);
  const token = new URLSearchParams(launch.headers.get("location").split("#")[1]).get("cove-session");
  const headers = {"X-Cove-Session-Token": token};
  const session = await (await fetch(url + "/api/session", {headers})).json();
  headers["X-Cove-CSRF-Token"] = session.csrf_token;
  headers.Origin = url;
  await ai?.configure(url, headers);
  async function post(route, body) {
    const form = body instanceof FormData;
    const response = await fetch(url + "/api/browser-apps/" + route, {
      method: "POST", headers: form ? headers : {...headers, "Content-Type": "application/json"},
      body: form ? body : JSON.stringify(body),
    });
    assert.equal(response.status, 200, "App installation request failed");
    return response.json();
  }
  return async (lang, archive) => {
    const form = new FormData();
    form.set("archive", new Blob([await readFile(archive)]), lang + ".coveapp");
    const preview = await post("import", form);
    const app = await post("install", {preview: preview.id, name: "Demo " + lang, grants: ai ? ["ai.generate"] : [], cloud: Boolean(ai)});
    const assets = url + "/browser-app-assets/" + app.releaseId + "/";
    const policy = (await fetch(assets + "index.html")).headers.get("content-security-policy");
    assert.match(policy, /connect-src 'none'/);
    assert.equal(policy.includes("'wasm-unsafe-eval'"), ["go", "swift", "rust"].includes(lang));
    const open = await post("instances/" + app.id + "/open", {});
    return {url: url + open.url, assets};
  };
}

async function testLanguage(lang, page, install) {
  assert.match(lang, /^[a-z]+$/);
  const project = path.join(root, "demo-" + lang);
  const dist = path.join(project, "dist");
  const archive = project + ".coveapp";
  const env = { ...process.env, COVE_DATA_DIR: project + "-data" };
  const cli = (...args) => execFileSync(binary, args, {env, stdio: "inherit"});
  cli("init", project, "--lang", lang);
  if (ai || ungranted) await useGeneration(project, lang);
  cli("build", project);
  cli("pack", dist, archive);
  cli("validate", archive);
  const descriptor = project + "-launch.json";
  const modelArgs = ai ? ["--model-endpoint", ai.endpoint, "--model-id", ai.model] : [];
  const preview = spawn(binary, ["dev", dist, "--no-open", "--launch-file", descriptor, ...modelArgs],
    {env, stdio: ["ignore", "ignore", "inherit"]});
  try {
    let launch;
    await waitForBrowserState(async () => {
      launch = JSON.parse(await readFile(descriptor, "utf8"));
      return true;
    }, "Private preview launch");
    await exercise(lang, page, {url: launch.url, assets: launch.address + "/app-assets/"}, "preview");
  } finally {
    await stopTestProcess(preview);
  }
  if (install) await exercise(lang, page, await install(lang, archive), "installed");
}

async function exercise(lang, page, launch, surface) {
  await page("Page.navigate", {url: launch.url});
  const child = await connect(t => t.type === "iframe" && t.url.startsWith(launch.assets));
  try {
    const frame = boundedCDP(child);
    await waitForBrowserState(() => callBrowserFunction(frame, () => document.readyState === "complete"), "Document load");
    await waitForBrowserState(() => callBrowserFunction(frame, () => {
      if (document.querySelector("#run")?.disabled === false) return true;
      throw new Error(document.querySelector("#result")?.textContent || "Starting app");
    }), "App startup and SQL migration");
    if (ai) return await ai.exercise(lang, surface, page, frame);
    if (ungranted) {
      // Preview has no endpoint. The installed copy declares AI but lacks its
      // grant. Both errors must travel through the compiled language twice.
      for (let i = 0; i < 2; i++) {
        await callBrowserFunction(frame, () => document.querySelector("#run").click());
        await waitForBrowserState(() => callBrowserFunction(frame, () => !document.querySelector("#run").disabled),
          "Compiled app did not recover after denial");
        const code = await callBrowserFunction(frame, () => document.querySelector("#result").dataset.errorCode);
        assert.equal(code, surface === "preview" ? "model_unavailable" : "permission_denied");
      }
      console.log("PASS", lang, surface, "AI failure and retry without inference");
      return;
    }
    const actual = await callBrowserFunction(frame, async inputs => {
      const results = [];
      for (const input of inputs) {
        document.querySelector("#message").value = input;
        const button = document.querySelector("#run");
        button.click();
        while (button.disabled) await new Promise(resolve => setTimeout(resolve, 20));
        results.push(JSON.parse(document.querySelector("#result").textContent));
      }
      const denied = await new Promise(resolve => {
        CoveBridge.call("chat.addToDraft", '["test"]', (result, error) => resolve(error));
      });
      return { results, denied, origin: globalThis.origin };
    }, [samples]);
    assert.equal(actual.origin, "null");
    assert.deepEqual(actual.results, samples.map(message => [{message}]));
    assert.ok(actual.denied, "chat.addToDraft must fail without an app grant");
    console.log("PASS", lang, surface, "SQLite round trips and permission check");
  } finally {
    child.close();
  }
}
const samples = ["Cove \\ \" ' \u4e16\u754c \u{1F30A}", "", "second run"];
let main;
try {
  await waitForBrowserState(async () => {
    port = debugPort(await readFile(path.join(profile, "DevToolsActivePort"), "utf8"));
    return port;
  }, "Chrome start");
  main = await connect(target => target.type === "page");
  const page = boundedCDP(main);
  if (process.env.COVE_TEST_MODEL) ai = await startModel(process.env.COVE_TEST_MODEL, Number(process.env.COVE_TEST_OLLAMA_PORT ?? 11434));
  const install = process.env.COVE_TEST_SERVICE ? await startInstaller() : null;
  for (const lang of languages) await testLanguage(lang, page, install);
  await ai?.finish(process.env.COVE_TEST_MODEL_REPORT);
} finally {
  ai?.close();
  main?.close();
  await stopTestProcess(service);
  await stopTestProcess(chrome);
  await rm(root, {recursive:true, force:true, maxRetries:3});
}
