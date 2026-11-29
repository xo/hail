// worker.js runs the program in a Web Worker, away from the thread that
// draws the page. page.js starts it and talks to it with messages.
//
// The page sends:
//
//	{type: "start", runtime, module, options}  load the module once, then start a session
//	{type: "input", data}                      the bytes that the user typed, a Uint8Array
//	{type: "resize", cols, rows}               the new size of the terminal
//	{type: "interrupt"}                        Ctrl-C
//	{type: "close"}                            the end of the input
//
// The worker sends:
//
//	{type: "output", data}    what the terminal shows, a Uint8Array
//	{type: "exit", status}    the session ended with this exit status
//	{type: "log", text}       a line that the runtime wrote to the console, such as a panic
//	{type: "error", message}  the module did not load, or it crashed
//
// runtime is the URL of wasm_exec.js of the compiler that built the module,
// and module the URL of the module. options holds args, env, dir, files,
// cols and rows, as start of the program takes them. The program calls
// globalThis.hailReady with its API once it runs. The page can send start
// again after an exit, and the new session shares the files of the module.
"use strict";

let api = null;
let session = null;
let loading = null;

const post = (msg, transfer) => self.postMessage(msg, transfer || []);

// The runtime writes what the program writes to its own descriptors 1
// and 2, such as a panic, to console.log. The page shows it too.
for (const name of ["log", "error"]) {
  const orig = console[name].bind(console);
  console[name] = (...args) => {
    orig(...args);
    post({ type: "log", text: args.map(String).join(" ") });
  };
}

// load loads the runtime and the module, runs the program, and resolves
// with the API of the program.
function load(runtime, module) {
  return new Promise((resolve, reject) => {
    globalThis.hailReady = resolve;
    importScripts(runtime);
    const go = new Go();
    const res = fetch(module).then((r) => {
      if (!r.ok) {
        throw new Error(`${module}: ${r.status} ${r.statusText}`);
      }
      return r;
    });
    WebAssembly.instantiateStreaming(res, go.importObject)
      .then((r) => go.run(r.instance))
      .then(() => {
        api = null;
        post({ type: "error", message: "the program ended" });
      })
      .catch(reject);
  });
}

async function start(msg) {
  if (session) {
    return;
  }
  try {
    loading ??= load(msg.runtime, msg.module);
    api = await loading;
  } catch (err) {
    post({ type: "error", message: String(err && err.message ? err.message : err) });
    return;
  }
  const opts = Object.assign({}, msg.options);
  opts.output = (data) => post({ type: "output", data }, [data.buffer]);
  opts.exit = (status) => {
    session = null;
    post({ type: "exit", status });
  };
  // start runs from this handler, and not from inside a call that came from
  // the program, which TinyGo does not allow.
  session = api.start(opts);
}

// call runs a method of the session, and reports a crash of the module.
function call(fn) {
  if (!session) {
    return;
  }
  try {
    fn(session);
  } catch (err) {
    session = null;
    post({ type: "error", message: String(err && err.message ? err.message : err) });
  }
}

self.onmessage = (e) => {
  const msg = e.data;
  switch (msg.type) {
    case "start":
      start(msg);
      break;
    case "input":
      call((s) => s.input(msg.data));
      break;
    case "resize":
      call((s) => s.resize(msg.cols, msg.rows));
      break;
    case "interrupt":
      call((s) => s.interrupt());
      break;
    case "close":
      call((s) => s.close());
      break;
  }
};

self.onerror = (e) => {
  post({ type: "error", message: e.message || String(e) });
};
