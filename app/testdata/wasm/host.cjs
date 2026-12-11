// host.cjs plays the host page of the browser build of hail under node,
// without a browser (W19). It loads the support file of a compiler, starts
// one shell through globalThis.hailReady, types each input into it, and
// prints what the terminal showed, without escape sequences, as JSON, and
// then the exit status.
//
//	node host.cjs WASM_EXEC_JS HAIL_WASM INPUT...
//
// WASM_EXEC_JS is wasm_exec.js of Go, in $(go env GOROOT)/lib/wasm, or of
// TinyGo, in $(tinygo env TINYGOROOT)/targets. Each INPUT is what the user
// types at once, where the two characters \r stand for Enter. host.cjs
// waits 300 ms after each one. An INPUT of "^C" calls the interrupt of the
// session, as a page does for Ctrl-C.
"use strict";

const fs = require("fs");
const [execJs, wasmFile, ...inputs] = process.argv.slice(2);

// The support file of Go reads these from the global object.
globalThis.require = require;
globalThis.fs = fs;
globalThis.crypto ??= require("crypto").webcrypto;
globalThis.performance ??= require("perf_hooks").performance;
require(execJs);

let screen = "";
let session;
const plain = (s) => s.replace(/\x1b\[[0-9;?]*[a-zA-Z]/g, "");

globalThis.hailReady = (api) => {
  session = api.start({
    args: ["hail"],
    env: ["HOME=/home/user", "PS1=$ ", "TERM=xterm-256color", "PATH=/bin", "NO_COLOR=1"],
    files: { "/home/user/hello.sh": 'echo "hi from a file"\n', "/bin/prog": "\x7fELF" },
    cols: 100,
    rows: 30,
    output: (b) => {
      screen += Buffer.from(b).toString("utf8");
    },
    exit: (status) => {
      console.log(JSON.stringify(plain(screen)));
      console.log(status);
      process.exit(0);
    },
  });
  typeNext();
};

let i = 0;
function typeNext() {
  if (i >= inputs.length) {
    session.close();
    return;
  }
  const s = inputs[i++];
  if (s === "^C") {
    session.interrupt();
  } else {
    session.input(s.replace(/\\r/g, "\r"));
  }
  setTimeout(typeNext, 300);
}

// A shell that never ends fails here. The timer runs only while hail lets
// the event loop run.
setTimeout(() => {
  console.log(JSON.stringify(plain(screen)));
  console.log("timeout");
  process.exit(1);
}, 60000);

const go = new Go();
WebAssembly.instantiate(fs.readFileSync(wasmFile), go.importObject).then((r) => {
  go.run(r.instance);
});
