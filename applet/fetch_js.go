package applet

import (
	"context"
	"errors"
	"io"
	"syscall/js"
)

// systemFetcher returns the part Fetcher on the function fetch of the
// browser, or nil when the runtime has none.
func systemFetcher() Fetcher {
	if js.Global().Get("fetch").Type() != js.TypeFunction {
		return nil
	}
	return browser{}
}

// browser is the part Fetcher on the function fetch. It does not use
// net/http, which hides the redirects and the text of an error, and has a
// transport that the browser build does not need.
type browser struct{}

// Fetch sends req with fetch.
func (browser) Fetch(ctx context.Context, req *FetchRequest) (*FetchResponse, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	object := js.Global().Get("Object")
	abort := js.Global().Get("AbortController").New()
	init := object.New()
	init.Set("method", req.Method)
	init.Set("signal", abort.Get("signal"))
	// The cookies and the logins of the page are not those of the shell.
	init.Set("credentials", "omit")
	init.Set("referrerPolicy", "no-referrer")
	// curl and wget keep no copy of an answer.
	init.Set("cache", "no-store")
	init.Set("redirect", "manual")
	if req.Follow {
		init.Set("redirect", "follow")
	}
	// fetch reads the headers itself and rejects its promise for a bad one.
	// A constructor such as Headers throws, and TinyGo cannot recover.
	headers := js.Global().Get("Array").New()
	for _, f := range req.Header {
		headers.Call("push", []any{byteString(f.Name), byteString(f.Value)})
	}
	init.Set("headers", headers)
	if req.HasBody {
		body := js.Global().Get("Uint8Array").New(len(req.Body))
		js.CopyBytesToJS(body, req.Body)
		init.Set("body", body)
	}
	res, err := await(ctx, abort, js.Global().Call("fetch", req.URL, init))
	if err != nil {
		var re *rejection
		if errors.As(err, &re) {
			return nil, &FetchError{Page: pageOrigin(), Request: req, Text: re.text}
		}
		return nil, err
	}
	kind := res.Get("type").String()
	r := &FetchResponse{
		Hidden:      kind == "opaqueredirect",
		Status:      res.Get("status").Int(),
		Reason:      goBytes(res.Get("statusText").String()),
		URL:         res.Get("url").String(),
		Redirected:  res.Get("redirected").Truthy(),
		CrossOrigin: kind == "cors",
	}
	fields := js.Global().Get("Array").Call("from", res.Get("headers"))
	for i := range fields.Length() {
		f := fields.Index(i)
		r.Header = append(r.Header, FetchField{Name: goBytes(f.Index(0).String()), Value: goBytes(f.Index(1).String())})
	}
	b := &fetchBody{ctx: ctx, abort: abort}
	if stream := res.Get("body"); stream.Truthy() {
		b.reader = stream.Call("getReader")
	} else {
		b.err = io.EOF
	}
	r.Body = b
	return r, nil
}

// pageOrigin returns the origin of the page, or "" for a runtime without
// one, such as node.
func pageOrigin() string {
	loc := js.Global().Get("location")
	if loc.Type() != js.TypeObject {
		return ""
	}
	origin := loc.Get("origin")
	if origin.Type() != js.TypeString || origin.String() == "null" {
		return ""
	}
	return origin.String()
}

// fetchBody reads the body of an answer, as the parts come.
type fetchBody struct {
	// ctx is the context of the request, which also ends the reads.
	ctx    context.Context
	abort  js.Value
	reader js.Value
	// part is the part that came last, and off is the number of its bytes
	// that Read gave.
	part js.Value
	off  int
	size int
	err  error
}

func (b *fetchBody) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for b.off == b.size {
		if b.err != nil {
			return 0, b.err
		}
		res, err := await(b.ctx, b.abort, b.reader.Call("read"))
		switch {
		case err != nil:
			b.err = err
		case res.Get("done").Truthy():
			b.err = io.EOF
		default:
			b.part, b.off = res.Get("value"), 0
			b.size = b.part.Get("length").Int()
		}
	}
	n := js.CopyBytesToGo(p, b.part.Call("subarray", b.off))
	b.off += n
	return n, nil
}

// Close ends the request, when the body did not end yet.
func (b *fetchBody) Close() error {
	if b.err == nil {
		b.err = io.ErrClosedPipe
		b.abort.Call("abort")
	}
	return nil
}

// rejection is a promise that failed, with the text of its error.
type rejection struct {
	text string
}

func (r *rejection) Error() string { return r.text }

// await waits until the promise p settles, and returns its value, or a
// *rejection. When ctx ends first, it stops the request through abort, and
// returns the error of ctx.
func await(ctx context.Context, abort, p js.Value) (js.Value, error) {
	type outcome struct {
		v  js.Value
		ok bool
	}
	// The functions never wait, because the event loop calls them.
	settled := make(chan outcome, 1)
	settle := func(ok bool) js.Func {
		return js.FuncOf(func(_ js.Value, args []js.Value) any {
			settled <- outcome{args[0], ok}
			return nil
		})
	}
	good, bad := settle(true), settle(false)
	defer good.Release()
	defer bad.Release()
	p.Call("then", good, bad)
	var o outcome
	select {
	case o = <-settled:
	case <-ctx.Done():
		// The promise then fails at once, and calls no function later.
		abort.Call("abort")
		<-settled
		return js.Undefined(), ctx.Err()
	}
	if !o.ok {
		text := "the request failed"
		if o.v.Type() == js.TypeObject && o.v.Get("message").Type() == js.TypeString {
			text = o.v.Get("message").String()
		}
		return js.Undefined(), &rejection{text}
	}
	return o.v, nil
}

// byteString returns the string of JavaScript that fetch sends as the bytes
// of s. fetch takes one character for each byte.
func byteString(s string) string {
	r := make([]rune, len(s))
	for i := range len(s) {
		r[i] = rune(s[i])
	}
	return string(r)
}

// goBytes returns the bytes that the characters of s stand for, where fetch
// gives one character for each byte.
func goBytes(s string) string {
	b := make([]byte, 0, len(s))
	for _, r := range s {
		b = append(b, byte(r))
	}
	return string(b)
}
