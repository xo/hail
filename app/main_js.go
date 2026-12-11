//go:build js

package app

// This file is the API of the browser build for its host page (D20, W19).
// The page runs hail in a Web Worker and draws the terminal with xterm.js.
// Before it runs the WebAssembly module, the page sets a function
// globalThis.hailReady. hail calls it from the event loop of the page,
// with an object that has one method:
//
//	start({args, env, dir, files, cols, rows, output, exit}) -> session
//
// args is the command line, with $0 first, and env the environment, as
// "name=value" strings. dir is the working directory. files maps an
// absolute path to the text or the bytes of a file, which hail writes
// before the shell starts. cols and rows are the size of the terminal.
// hail calls output with a Uint8Array of what the terminal shows, and exit
// with the exit status when the shell ends. The session has four methods:
//
//	input(data)         the bytes that the user typed, a Uint8Array or a string
//	resize(cols, rows)  the new size of the terminal
//	interrupt()         Ctrl-C, as the page tells it apart from a copy
//	close()             the end of the input
//
// Every shell of one module shares one file system in memory, so a shell
// that starts after another one ended finds its files. Without
// globalThis.hailReady, hail runs as a command, with the command line and
// the environment that the runner gives, as go_js_wasm_exec gives them
// under node.

import (
	"os"
	"syscall/js"

	"github.com/xo/hail/console"
	"github.com/xo/hail/vfs"
)

// Main runs hail for the host page, or as a command under node, and does
// not return. The options opts add to hail, as WithApplets and WithFiles
// do.
func Main(opts ...Option) {
	apply(opts)
	ready := js.Global().Get("hailReady")
	if ready.Type() != js.TypeFunction {
		os.Exit(run(osHost()))
	}
	api := js.Global().Get("Object").New()
	api.Set("start", js.FuncOf(jsStart))
	// The page gets api from its event loop, and not inside a call from
	// Go. TinyGo cannot switch to another goroutine while JavaScript
	// that Go called calls Go again, and start starts a goroutine.
	js.Global().Call("setTimeout", ready.Call("bind", js.Null(), api), 0)
	// The page calls the functions of api and of each session from here
	// on. Under GOOS=js, a goroutine that waits lets the event loop of the
	// page run.
	select {}
}

// jsStart starts a shell with the options in args[0], and returns its
// session.
func jsStart(_ js.Value, args []js.Value) any {
	opts := js.Undefined()
	if len(args) > 0 {
		opts = args[0]
	}
	cfg := hostConfig{
		Args:  jsStrings(opts.Get("args")),
		Env:   jsStrings(opts.Get("env")),
		Files: files,
	}
	if d := opts.Get("dir"); d.Type() == js.TypeString {
		cfg.Dir = d.String()
	}
	cols, rows := jsInt(opts.Get("cols"), 80), jsInt(opts.Get("rows"), 24)
	out := jsWriter{fn: opts.Get("output")}
	c := console.New(out, cols, rows)
	cfg.Console = c
	// The page writes its files as root, and gives the new ones to the user
	// of the page (W136). The shell writes the files of the system again,
	// and reports a failure.
	ns, _, _ := hostedFiles(files, hostedNames())
	if err := writeFiles(ns, opts.Get("files")); err != nil {
		_, _ = c.Write([]byte("hail: " + err.Error() + "\n"))
	}
	exit := opts.Get("exit")
	go func() {
		status := runHosted(cfg)
		if exit.Type() == js.TypeFunction {
			exit.Invoke(status)
		}
	}()
	session := js.Global().Get("Object").New()
	session.Set("input", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) > 0 {
			c.Input(jsBytes(args[0]))
		}
		return nil
	}))
	session.Set("resize", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) > 1 {
			c.Resize(jsInt(args[0], cols), jsInt(args[1], rows))
		}
		return nil
	}))
	session.Set("interrupt", js.FuncOf(func(js.Value, []js.Value) any {
		// Ctrl-C goes where a typed one goes: to the line editor in raw
		// mode, and to the command that runs otherwise.
		c.Input([]byte{0x03})
		return nil
	}))
	session.Set("close", js.FuncOf(func(js.Value, []js.Value) any {
		c.Close()
		return nil
	}))
	return session
}

// writeFiles writes each file of the JavaScript object m, which maps an
// absolute path to a string or a Uint8Array, to ns, with its directories,
// through writePageFile.
func writeFiles(ns vfs.Namespace, m js.Value) error {
	if m.Type() != js.TypeObject {
		return nil
	}
	keys := js.Global().Get("Object").Call("keys", m)
	for i := range keys.Length() {
		p := keys.Index(i).String()
		if err := writePageFile(ns, p, jsBytes(m.Get(p))); err != nil {
			return err
		}
	}
	return nil
}

// jsWriter writes to a JavaScript function, which takes a Uint8Array.
type jsWriter struct {
	fn js.Value
}

// Write satisfies io.Writer. It does not call the function for an empty
// write. ghostty-web 0.4.0 throws a RangeError on an empty Uint8Array.
func (w jsWriter) Write(p []byte) (int, error) {
	if len(p) == 0 || w.fn.Type() != js.TypeFunction {
		return len(p), nil
	}
	a := js.Global().Get("Uint8Array").New(len(p))
	js.CopyBytesToJS(a, p)
	w.fn.Invoke(a)
	return len(p), nil
}

// jsBytes returns the bytes of v, a Uint8Array or a string.
func jsBytes(v js.Value) []byte {
	switch {
	case v.Type() == js.TypeString:
		return []byte(v.String())
	case v.InstanceOf(js.Global().Get("Uint8Array")):
		b := make([]byte, v.Length())
		js.CopyBytesToGo(b, v)
		return b
	}
	return nil
}

// jsStrings returns the strings of v, an array of strings, or nil.
func jsStrings(v js.Value) []string {
	if v.Type() != js.TypeObject {
		return nil
	}
	out := make([]string, v.Length())
	for i := range out {
		out[i] = v.Index(i).String()
	}
	return out
}

// jsInt returns v as an int, or def when v is not a number above 0.
func jsInt(v js.Value, def int) int {
	if v.Type() != js.TypeNumber || v.Int() <= 0 {
		return def
	}
	return v.Int()
}
