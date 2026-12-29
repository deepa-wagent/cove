import assert from "node:assert/strict";
import {cp, mkdir, readdir, readFile} from "node:fs/promises";
import path from "node:path";

export async function prepareVoiceModels(temp) {
  const root = process.env.COVE_TEST_SPEECH_MODELS;
  assert(root, "Set COVE_TEST_SPEECH_MODELS to a directory of installed test models.");
  for (const id of ["kitten-nano-en","melo-zh-en"]) {
    await cp(path.join(root,id),path.join(temp,"models",id),{recursive:true});
  }
}

// Use actual native voices and a local chat fixture. No cloud key or external
// synthesis is required. The browser and every export stay in the test profile.
export async function runSpeechPlayback({api,cdp,evaluate,until,click,fill,snapshot,pause,temp}) {
  const button = name => 'button[aria-label="'+name+'"]';
  const visible = name => '!!document.querySelector('+JSON.stringify(button(name))+')';
  const usage = async () => (await api("/api/speech/settings")).usage.local;
  const dir=path.join(temp,"exports");
  await mkdir(dir);
  await cdp("Browser.setDownloadBehavior",{behavior:"allow",downloadPath:dir});
  await evaluate(`(() => {
    const send = window.fetch.bind(window);
    window.spokenRanges = [];
    window.fetch = (path,options) => {
      if (path === "/api/speech" && options?.method === "POST") {
        const input = JSON.parse(options.body);
        window.spokenRanges.push([input.automatic, input.streaming, input.read_start, input.read_end]);
      }
      return send(path,options);
    };
  })()`);
  await fill("#generation-input","An introduction to Cove");
  await click(".generation-composer__send");
  await until('!!document.querySelector(\'[aria-label="Read aloud player"]\')');
  await until('!!document.querySelector(\'[aria-label="Playback position"]\')',30000);
  await snapshot("reader");
  await until("window.spokenRanges.length === 2");
  await until(visible("Replay")+" && "+visible("Read aloud"),35000);
  const ranges=await evaluate("window.spokenRanges");
  assert.deepEqual(ranges,[[true,true,0,16],[true,true,16,null]],"Expected live prefix and final tail");
  const before=await usage();
  assert(before.requests>=3,"Expected separate streaming and mixed-language passages.");
  await click(button("Replay"));
  await click(button("Pause"));
  await until(visible("Resume"));
  await until("CSS.highlights.get('cove-read-aloud')?.size > 0");
  await snapshot("paused");
  assert.deepEqual(await usage(),before);
  for (const format of ["wav","mp3","m4a"]) {
    await click(button("Download audio"));
    const label="Download "+format.toUpperCase();
    await until(`!![...document.querySelectorAll('button')].find(b=>b.textContent.trim()===${JSON.stringify(label)})`);
    await evaluate(`[...document.querySelectorAll('button')].find(b=>b.textContent.trim()===${JSON.stringify(label)}).click()`);
    // Chrome can reserve the final name before the download is complete.
    let file, audio;
    for(let i=0;i<150;i++) {
      await pause(100);
      const files=await readdir(dir);
      file=files.find(name=>name.endsWith("."+format));
      if(!file || files.some(name=>name.endsWith(".crdownload"))) continue;
      audio=await readFile(path.join(dir,file));
      if(audio.length>4096) break;
    }
    assert(file,"Download failed for "+format);
    assert(!file.startsWith("cove-reading."),"Expected a title-based filename");
    assert(audio?.length>4096,"Incomplete "+format+" download");
    if(format==="wav") assert.equal(audio.toString("ascii",0,4),"RIFF");
    if(format==="mp3") assert.equal(audio.readUInt16BE() & 0xffe0,0xffe0);
    if(format==="m4a") assert.equal(audio.toString("ascii",4,8),"ftyp");
  }
  await click(button("Stop reading"));
  await click(button("Read aloud"));
  await until(visible("Replay"),30000);
  const one=await usage();
  // Closing drops player buffers, forcing the next click through the service cache.
  await click(button("Close read aloud"));
  await click(button("Read aloud"));
  await until(visible("Pause"),10000);
  await until(visible("Replay"),30000);
  const two=await usage();
  assert.equal(two.requests,one.requests);
  assert(two.cache_hits>one.cache_hits);
}
