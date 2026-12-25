package wget

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"time"

	"github.com/xo/hail/applet"
)

// This file sends the requests of wget through the function fetch of a
// browser, in the browser build (D80). The browser follows the redirects,
// and hides the connections and most headers of another site.

// The reasons that a flag does not work in a browser.
const (
	whyTLS     = "it checks the certificate of a server itself"
	whyConnect = "it opens the connections itself"
	whyHeader  = "it sets this header itself, or sends none"
)

// errIdle ends a request that waits longer than --read-timeout.
var errIdle = fmt.Errorf("no data: %w", context.DeadlineExceeded)

// browserAttempt makes one try of the job through the browser.
func (j *job) browserAttempt() outcome {
	w := j.w
	o := &w.o
	t := j.cur
	if p := w.proxyFor(t); p != nil {
		w.log.errorf("%s: a browser cannot use the proxy %s of the environment\n", w.inv.ShortName(), p.hostPort())
		j.status = exitGeneric
		return outDone
	}
	if t.scheme == "https" && (w.inv.Env.Get("SSL_CERT_FILE") != "" || w.inv.Env.Get("SSL_CERT_DIR") != "") {
		w.log.errorf("%s: a browser cannot use the authorities of SSL_CERT_FILE or SSL_CERT_DIR\n", w.inv.ShortName())
		j.status = exitGeneric
		return outDone
	}
	target, rangeFrom, since := j.localState()
	req := j.request(t, false, rangeFrom, since)
	fr := &applet.FetchRequest{
		Method: req.method, URL: t.origin() + t.path, Follow: o.maxRedirect != 0,
		Body: req.body, HasBody: req.body != nil,
	}
	if fr.HasBody && (fr.Method == "GET" || fr.Method == "HEAD") {
		w.log.errorf("%s: a browser sends no body with the method %s\n", w.inv.ShortName(), fr.Method)
		j.status = exitGeneric
		return outDone
	}
	for _, h := range req.head {
		// the browser writes its own Host, User-Agent and so on
		if !applet.FetchKeepsHeader(h.name) {
			fr.Header = append(fr.Header, applet.FetchField{Name: h.name, Value: h.value})
		}
	}
	w.log.verbosef("HTTP request sent, awaiting response... ")
	ctx, cancel := context.WithCancelCause(w.ctx)
	idle := &watch{inv: w.inv}
	idle.reset()
	task := applet.Go(func() {
		if o.readTimeout > 0 {
			idle.run(ctx, o.readTimeout, func() { cancel(errIdle) })
		}
	})
	defer func() {
		cancel(nil)
		_ = task.Wait()
	}()
	resp, err := w.inv.Host.Fetch.Fetch(ctx, fr)
	if err != nil {
		if w.ctx.Err() != nil {
			return outDone
		}
		j.status = exitNetwork
		if errors.Is(context.Cause(ctx), errIdle) {
			w.log.errorf("Read error (%s) in headers.\n", netText(errIdle))
			return outRetry
		}
		// The browser does not say if a new try can help, and a site that
		// does not allow the request refuses it each time.
		w.log.verbosef("failed.\n")
		w.log.errorf("%s: %s\n", w.inv.ShortName(), err)
		return outDone
	}
	defer resp.Body.Close()
	if resp.Hidden {
		w.log.verbosef("a redirect\n")
		w.log.errorf("%d redirections exceeded.\n", o.maxRedirect)
		j.status = exitServer
		return outDone
	}
	r := browserResponse(resp)
	r.reason = w.inv.QuoteEscape(r.reason)
	r.body = &watchedBody{ctx: ctx, r: resp.Body, watch: idle}
	if o.response {
		w.log.verbosef("\n")
		for _, l := range r.lines {
			w.log.nvf("  %s\n", w.inv.QuoteEscape(l))
		}
	} else {
		w.log.verbosef("%d %s\n", r.code, r.reason)
	}
	if resp.Redirected {
		if next, _, err := parseURL(resp.URL); err == nil {
			w.log.verbosef("The browser followed a redirect to %s\n", next)
			j.cur, t = next, next
		}
	}
	if r.code == 206 && rangeFrom > 0 && r.head.get("Content-Range") == "" {
		w.log.errorf("%s: the browser hides the header Content-Range of this site, so -c cannot go on with the file\n", w.inv.ShortName())
		j.status = exitGeneric
		return outDone
	}
	return j.respond(r, t, target, rangeFrom)
}

// browserResponse returns the head of the answer resp as the applet reads it
// from a server. The browser does not tell the version of HTTP.
func browserResponse(resp *applet.FetchResponse) *response {
	r := &response{proto: "HTTP/1.1", code: resp.Status, reason: resp.Reason, length: resp.Length()}
	r.lines = append(r.lines, strings.TrimSuffix(fmt.Sprintf("%s %d %s", r.proto, r.code, r.reason), " "))
	if r.reason == "" {
		// wget writes this for a server that gives no text
		r.reason = "(no description)"
	}
	for _, h := range resp.Header {
		r.lines = append(r.lines, h.Name+": "+h.Value)
		r.head = append(r.head, header{h.Name, h.Value})
	}
	return r
}

// watch ends the request of a job when the server sends nothing for a time.
type watch struct {
	inv *applet.Invocation
	// last is the time when data came last, in nanoseconds since 1970.
	last atomic.Int64
}

// reset starts the time again.
func (w *watch) reset() {
	w.last.Store(w.inv.Now().UnixNano())
}

// run waits until nothing came for d, and then calls f. It returns when ctx
// ends. One task watches all the reads, because each goroutine of a build by
// TinyGo for WebAssembly takes a whole stack from the heap.
func (w *watch) run(ctx context.Context, d time.Duration, f func()) {
	for left := d; left > 0; {
		if w.inv.Sleep(ctx, left) != nil {
			return
		}
		left = d - w.inv.Now().Sub(time.Unix(0, w.last.Load()))
	}
	f()
}

// watchedBody reads the body r of the request with the context ctx, and
// fails with errIdle when the server sends nothing for too long.
type watchedBody struct {
	ctx   context.Context
	r     io.Reader
	watch *watch
}

func (r *watchedBody) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if err != nil && errors.Is(context.Cause(r.ctx), errIdle) {
		return n, errIdle
	}
	r.watch.reset()
	return n, err
}
