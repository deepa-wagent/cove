// Opt-in integration test using an existing loopback Ollama model. Only these
// synthetic prompts and temporary App profiles are used.
import assert from "node:assert/strict";
import { once } from "node:events";
import { readFile, writeFile } from "node:fs/promises";
import http from "node:http";
import path from "node:path";
import { callBrowserFunction, waitForBrowserState } from "./browser-test-transport.mjs";

const generation = {
  java: ["src/main/java/App.java", 'Cove.onRunAsync(input -> Cove.generate(input).then(Cove::encodeText));'],
  kotlin: ["src/main/kotlin/App.kt", "Cove.onRunAsync { input -> Cove.encodeText(Cove.generate(input)) }"],
  go: ["main.go", "cove.Generate(input, cove.Finish)"],
  dart: ["main.dart", "cove.onRunAsync((text) => cove.generateAsync(text));"],
  swift: ["Sources/App.swift", "Cove.task { await Cove.generate(input) }"],
  python: ["main.py", "return await cove.generate_async(text)"],
  rust: ["app.rs", "cove::generate(&input, cove::finish);"],
};

export async function useGeneration(project, lang) {
  const [entry, statement] = generation[lang];
  const filename = path.join(project, entry);
  let source = await readFile(filename, "utf8");
  if (lang === "python") source = source.replace("def run(text):", "async def run(text):").replace("cove.on_run(run)", "cove.on_run_async(run)");
  const example = lang === "dart" ? /cove\.onRun\([\s\S]+?\n  \}\);/ : /\S[^\n]*SELECT \? AS message[^\n]*/;
  assert.match(source, example, "Update the language test for the new starter");
  await writeFile(filename, source.replace(example, statement));
  const manifest = path.join(project, "web/manifest.json");
  const value = JSON.parse(await readFile(manifest, "utf8"));
  value.capabilities = ["ai.generate"];
  await writeFile(manifest, JSON.stringify(value));
}

// Forward only catalog and generation calls. Count actual requests to the
// model independently of whether an App callback ran or displayed a result.
export async function startModel(model, port) {
  assert.ok(Number.isInteger(port) && port > 0 && port <= 65535);
  const url = "http://127.0.0.1:" + port;
  const version = await fetch(url + "/api/version", {redirect:"error", signal: AbortSignal.timeout(5000)});
  assert.ok(version.ok, "Start Ollama before running model acceptance");
  assert.equal(typeof (await version.json()).version, "string", "Expected the Ollama version endpoint");
  // The report contains fixture values and measurements only. Keep arbitrary
  // server metadata and raw model output out of the report file.
  const report = {model, engine: "Ollama", endpoint:"loopback",
    simulation:false, sdkMethod:"ai.generate", started:new Date().toISOString(), cases:[]};
  let requests = 0, modelAnswer;
  const server = http.createServer((req, res) => {
    if (req.method === "POST" && req.url === "/v1/chat/completions") requests++;
    else if (req.method !== "GET" || req.url !== "/v1/models") return res.writeHead(404).end();
    const upstream = http.request(url + req.url, {method:req.method, headers:{"Content-Type":"application/json"}}, reply => {
      if (reply.statusCode !== 200) {
        reply.resume();
        return res.writeHead(502).end();
      }
      res.setHeader("Content-Type", reply.headers["content-type"] ?? "application/json");
      if (req.method === "POST") {
        const chunks = [];
        reply.on("data", chunk => chunks.push(chunk));
        reply.on("end", () => {
          const raw = Buffer.concat(chunks).toString("utf8");
          try {
            modelAnswer = raw.startsWith("data:")
              ? raw.split("\n").filter(line => line.startsWith("data:") && !line.includes("[DONE]"))
                .map(line => JSON.parse(line.slice(5)).choices[0]?.delta?.content ?? "").join("")
              : JSON.parse(raw).choices[0].message.content;
          } catch { modelAnswer = undefined; }
        });
      }
      reply.pipe(res);
    });
    upstream.on("error", () => res.destroy());
    res.on("close", () => upstream.destroy());
    req.pipe(upstream);
  });
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  const endpoint = "http://127.0.0.1:" + server.address().port + "/v1";
  return {
    model, endpoint,
    async configure(url, headers) {
      async function api(route, method, body) {
        const response = await fetch(url + "/api/" + route, {
          headers: {...headers,"Content-Type":"application/json"}, method, body: JSON.stringify(body),
        });
        assert.ok(response.ok, "Could not configure temporary model " + route);
        return response.json();
      }
      const profile = await api("models", "POST", {kind:"openai_compatible", name:"Language acceptance", endpoint, auth_method:"none"});
      const settings = await api("settings", "GET");
      await api("settings", "PATCH", {...settings,active_model_set:[{provider_id:profile.id,model_id:model}]});
    },
    async exercise(language, surface, page, frame) {
      const [prompt, expected] = surface === "preview"
        ? ["What is 12 + 23? Reply with just the integer, no other text.", "35"]
        : ["What is the capital of France? Reply with just the English name of the city, no other text.", "Paris"];
      for (const approve of [false, true]) {
        modelAnswer = undefined;
        const before = requests;
        await callBrowserFunction(frame, text => {
          document.querySelector("#message").value = text;
          document.querySelector("#run").click();
        }, [prompt]);
        await waitForBrowserState(() => callBrowserFunction(page, text => {
          const dialog = document.querySelector("#review[open], .confirmation-dialog__panel");
          return dialog?.textContent.includes(text);
        }, [prompt]), "Model prompt review");
        const start = performance.now();
        const clicked = await callBrowserFunction(page, yes => {
          const dialog = document.querySelector("#review[open], .confirmation-dialog__panel");
          const button = [...dialog.querySelectorAll("button")].find(el =>
            el.value === (yes ? "approve" : "cancel") || el.textContent.trim() === (yes ? "Send prompt" : "Cancel"));
          button?.click();
          return Boolean(button);
        }, [approve]);
        assert.ok(clicked, "Missing model review button");
        await waitForBrowserState(() => callBrowserFunction(frame, () => !document.querySelector("#run").disabled),
          "Model result", 120000);
        const {output, code} = await callBrowserFunction(frame, () => {
          const result = document.querySelector("#result");
          return {output: result.textContent, code: result.dataset.errorCode};
        });
        assert.equal(requests - before, Number(approve), "Unexpected inference count");
        if (!approve) {
          assert.match(output, /declined|cancelled/i);
          assert.equal(code, "cancelled", language + " lost the cancellation code in " + surface);
          continue;
        }
        assert.equal(code, undefined);
        const answer = JSON.parse(output);
        assert.equal(answer.trim(), modelAnswer?.trim(), "The binding changed the model response");
        assert.equal(answer.trim().replace(/\.$/, ""), expected, "Unexpected model answer");
        report.cases.push({language, surface, prompt, expected, exact: answer.trim() === expected, matchesModel: true,
          elapsedMs: Math.round(performance.now() - start),
          declinedRequestPosts:0, approvedRequestPosts:requests-before});
        console.log("PASS", language, surface, model, answer, "and declined request");
      }
    },
    async finish(file) {
      const n = report.cases.length;
      assert.equal(requests, n);
      report.finished = new Date().toISOString();
      report.summary = {languages: new Set(report.cases.map(row => row.language)).size, approved:n, matchesModel:n, correct:n, exactAnswers: report.cases.filter(row => row.exact).length,
        declined:n, declinedInferenceRequests:0};
      if (file) await writeFile(file, JSON.stringify(report, null, 2) + "\n");
    },
    close() { server.close(); server.closeAllConnections(); },
  };
}
