// page.js draws the terminal with ghostty-web and runs the program in a Web
// Worker, through worker.js. It reads session.json for the title, a line
// to show first, and the options of the session: args, env, dir and files.
// It reads theme.json, which the tool in web/ writes from the style of
// session.json, for the background, the foreground and the cursor.
//
// ghostty-web is the terminal of Ghostty built to WebAssembly, with the API
// of xterm.js. index.html maps the name "ghostty-web" to a pinned release.

const status = document.getElementById("status");
const fail = (text) => {
  status.textContent = text;
  status.hidden = false;
};

let ghostty;
try {
  ghostty = await import("ghostty-web");
  await ghostty.init();
} catch (err) {
  fail(`ghostty-web did not load: ${err.message}`);
  throw err;
}

let session = {};
try {
  const r = await fetch("session.json");
  if (r.ok) {
    session = await r.json();
  }
} catch (err) {
  console.warn("session.json:", err);
}
if (session.title) {
  document.title = session.title;
}

// The shell gets the time zone of the browser in TZ, such as Asia/Tokyo,
// when session.json sets no TZ. The browser gives hail no /etc/localtime,
// and without TZ hail shows the time in UTC. hail has the database of time
// zones built in, so the name gives the rules of the zone.
const withZone = (env) => {
  let zone = "";
  try {
    zone = Intl.DateTimeFormat().resolvedOptions().timeZone || "";
  } catch (err) {
    console.warn("time zone:", err);
  }
  if (zone === "" || env.some((v) => v.startsWith("TZ="))) {
    return env;
  }
  return env.concat(`TZ=${zone}`);
};

// The colors of onedark, the default style of hail, stay where theme.json
// gives no color.
const theme = { background: "#282c34", foreground: "#abb2bf", cursor: "#abb2bf", cursorAccent: "#282c34" };
try {
  const r = await fetch("theme.json");
  if (r.ok) {
    const t = await r.json();
    for (const key of Object.keys(theme)) {
      if (typeof t[key] === "string") {
        theme[key] = t[key];
      }
    }
  }
} catch (err) {
  console.warn("theme.json:", err);
}
document.body.style.background = theme.background;
document.body.style.color = theme.foreground;

const element = document.getElementById("terminal");
const term = new ghostty.Terminal({
  cursorBlink: true,
  fontFamily: 'ui-monospace, "SF Mono", Menlo, Consolas, "DejaVu Sans Mono", monospace',
  fontSize: 14,
  scrollback: 5000,
  theme,
});
const fit = new ghostty.FitAddon();
term.loadAddon(fit);
term.open(element);
fit.fit();
fit.observeResize();
// The tests and a person at the console of the browser reach the terminal
// here.
window.hail = { term };

const worker = new Worker("worker.js");
let running = false;

const startSession = () => {
  running = true;
  worker.postMessage({
    type: "start",
    runtime: "wasm_exec.js",
    module: "main.wasm",
    options: Object.assign({}, session.options, {
      env: withZone(session.options?.env ?? []),
      cols: term.cols,
      rows: term.rows,
    }),
  });
};

worker.onmessage = (e) => {
  const msg = e.data;
  switch (msg.type) {
    case "output":
      status.hidden = true;
      // ghostty-web 0.4.0 throws a RangeError on an empty write.
      if (msg.data.length > 0) {
        term.write(msg.data);
      }
      break;
    case "exit":
      running = false;
      term.write(`\r\n[exit status ${msg.status}. Press a key for a new shell.]\r\n`);
      break;
    case "log":
      term.write(`\x1b[31m${msg.text.replace(/\n/g, "\r\n")}\x1b[0m\r\n`);
      break;
    case "error":
      running = false;
      status.hidden = true;
      term.write(`\r\n\x1b[31m[${msg.message}]\x1b[0m\r\n`);
      break;
  }
};
worker.onerror = (e) => fail(`The worker failed: ${e.message}`);

// ghostty-web copies a selection when the mouse lets it go. Ctrl-C with a
// selection only clears it, as in a terminal emulator. Otherwise Ctrl-C
// goes to the shell as an interrupt. Unlike xterm.js, ghostty-web takes
// true from this handler to mean that the page handled the key.
term.attachCustomKeyEventHandler((e) => {
  const c = e.code === "KeyC" || e.key === "c" || e.key === "C";
  if (e.type === "keydown" && e.ctrlKey && !e.altKey && c && term.hasSelection()) {
    navigator.clipboard?.writeText(term.getSelection()).catch(() => {});
    term.clearSelection();
    return true;
  }
  return false;
});

// typed sends what the user typed to the shell, or starts a new shell after
// the last one ended.
const typed = (data) => {
  if (!running) {
    startSession();
    return;
  }
  if (data === "\x03") {
    worker.postMessage({ type: "interrupt" });
  } else {
    worker.postMessage({ type: "input", data });
  }
};
term.onData(typed);

// ghostty-web 0.4.0 reads text only from keydown and from the end of a
// composition. Text that comes with no key it handled is lost otherwise:
// an on-screen keyboard, dictation, some input methods, a drop, and
// Input.insertText of the DevTools protocol. So the page sends the text of
// such an insertion itself. ghostty-web cancels each keydown that it
// sends, and a browser fires no beforeinput for a cancelled key. On a slow
// machine, Chrome can still fire it, after the keydown and before the
// keyup. keyTexts holds the text of each key that ghostty-web sent, by its
// code, from its keydown to its keyup, so that the page never sends that
// text a second time. A composition and a paste have input types of their
// own, which ghostty-web handles.
const keyTexts = new Map();
window.addEventListener("keydown", (e) => {
  if (e.defaultPrevented && e.key.length === 1) {
    keyTexts.set(e.code || e.key, e.key);
  }
});
window.addEventListener("keyup", (e) => {
  keyTexts.delete(e.code || e.key);
});
// A key that is down when the page loses the focus sends no keyup.
window.addEventListener("blur", () => keyTexts.clear());
// sentByKey reports whether a key that is down sent text, and forgets
// that key.
const sentByKey = (text) => {
  for (const [code, t] of keyTexts) {
    if (t === text) {
      keyTexts.delete(code);
      return true;
    }
  }
  return false;
};
// insertReplacementText is left out: the terminal holds no text for an
// autocorrect to replace, so the corrected word would follow the typed one.
const insertions = new Set(["insertText", "insertFromDrop"]);
element.addEventListener("beforeinput", (e) => {
  if (!insertions.has(e.inputType) || e.isComposing) {
    return;
  }
  e.preventDefault();
  const text = e.data ?? e.dataTransfer?.getData("text/plain") ?? "";
  if (text === "" || sentByKey(text)) {
    return;
  }
  typed(text);
});
term.onResize(({ cols, rows }) => {
  worker.postMessage({ type: "resize", cols, rows });
});

if (session.banner) {
  term.write(session.banner.replace(/\r?\n/g, "\r\n"));
}
startSession();
term.focus();
