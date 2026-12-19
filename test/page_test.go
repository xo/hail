// Package test holds the tests of hail that need modules that hail does not
// need. It is a module of its own, so that those modules stay out of the
// go.mod of hail.
package test

// TestPage packs the browser build of hail and its host page with the tool
// in web/, serves the folder, and drives the page in a headless Chrome
// through chromedp, as a person types into it (W19). It reads the screen
// from the buffer of ghostty-web, and not from pixels.
//
// The builds take minutes, so the test runs only when HAIL_WASM_TEST is
// set. It skips when no Chrome is found, and each subtest skips when its
// compiler is not on the path. HAIL_CPU_THROTTLE slows down the page by
// its factor, as a slow runner of CI does. CONTRIBUTING.md says how to run
// it.

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// findChrome returns the path of Chrome. HAIL_CHROME names Chrome when it
// has another name or is not on the path.
func findChrome() string {
	if p := os.Getenv("HAIL_CHROME"); p != "" {
		return p
	}
	for _, name := range []string{"google-chrome-stable", "google-chrome", "chromium", "chromium-browser", "chrome"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return ""
}

func TestPage(t *testing.T) {
	if os.Getenv("HAIL_WASM_TEST") == "" {
		t.Skip("HAIL_WASM_TEST is not set")
	}
	chrome := findChrome()
	if chrome == "" {
		t.Skip("no Chrome is on the path, and HAIL_CHROME is not set")
	}
	for _, compiler := range []string{"tinygo", "go"} {
		t.Run(compiler, func(t *testing.T) {
			url := servePage(t, compiler)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
			defer cancel()
			opts := append(chromedp.DefaultExecAllocatorOptions[:],
				chromedp.ExecPath(chrome),
				chromedp.WindowSize(1000, 700),
			)
			ctx, cancel = chromedp.NewExecAllocator(ctx, opts...)
			defer cancel()
			ctx, cancel = chromedp.NewContext(ctx)
			defer cancel()
			if rate := os.Getenv("HAIL_CPU_THROTTLE"); rate != "" {
				r, err := strconv.ParseFloat(rate, 64)
				if err != nil {
					t.Fatalf("HAIL_CPU_THROTTLE: %v", err)
				}
				err = chromedp.Do(ctx, chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
					_, err := cdp.Call(ctx, tg, emulation.SetCPUThrottlingRate, emulation.SetCPUThrottlingRateParams{Rate: r})
					return err
				}))
				if err != nil {
					t.Fatal(err)
				}
			}
			// The page gives the shell the time zone of the browser in TZ.
			err := chromedp.Do(ctx, chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
				_, err := cdp.Call(ctx, tg, emulation.SetTimezoneOverride, emulation.SetTimezoneOverrideParams{TimezoneID: zone})
				return err
			}))
			if err != nil {
				t.Fatal(err)
			}
			if err := chromedp.Do(ctx, chromedp.Navigate(url)); err != nil {
				t.Fatal(err)
			}
			drive(t, &page{t: t, ctx: ctx})
			t.Run("insertText", func(t *testing.T) {
				insert(t, &page{t: t, ctx: ctx})
			})
		})
	}
}

// insert gives the shell text with no key press, as an on-screen keyboard,
// dictation or an input method does, and checks that the shell gets it
// once. It also checks that a composition and a paste arrive once.
func insert(t *testing.T, p *page) {
	insertText := func(text string) {
		t.Helper()
		err := chromedp.Do(p.ctx, chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
			_, err := cdp.Call(ctx, tg, input.InsertText, input.InsertTextParams{Text: text})
			return err
		}))
		if err != nil {
			t.Fatalf("inserting %q: %v", text, err)
		}
	}
	once := func(name, line string, want *regexp.Regexp, enter func()) {
		t.Helper()
		before := p.count(want)
		enter()
		p.keys(kb.Enter)
		p.check(name, p.waitMore(want, before, wait))
		time.Sleep(300 * time.Millisecond)
		if n := p.count(want); n != before+1 {
			t.Errorf("%s: the screen shows %s %d times, want %d:\n%s", name, want, n, before+1, p.screen())
		}
		if strings.Contains(p.screen(), line+line[:4]) {
			t.Errorf("%s: the shell got the text twice:\n%s", name, p.screen())
		}
	}

	once("Input.insertText", "echo inserted", regexp.MustCompile(`(?m)^inserted$`), func() {
		insertText("echo inserted")
	})
	once("Input.insertText of a character at a time", "echo héllo", regexp.MustCompile(`(?m)^héllo$`), func() {
		for _, r := range "echo héllo" {
			insertText(string(r))
		}
	})
	once("keys and Input.insertText", "echo mixed", regexp.MustCompile(`(?m)^mixed$`), func() {
		p.keys("echo mi")
		insertText("xed")
	})
	once("a composition", "echo 日本語", regexp.MustCompile(`(?m)^日本語$`), func() {
		p.keys("echo ")
		err := chromedp.Do(p.ctx, chromedp.Func(func(ctx context.Context, tg *chromedp.Target) error {
			if _, err := cdp.Call(ctx, tg, input.ImeSetComposition, input.ImeSetCompositionParams{Text: "にほんご", SelectionStart: 4, SelectionEnd: 4}); err != nil {
				return err
			}
			_, err := cdp.Call(ctx, tg, input.InsertText, input.InsertTextParams{Text: "日本語"})
			return err
		}))
		if err != nil {
			t.Fatalf("composing: %v", err)
		}
	})
	// On a slow machine, Chrome can fire beforeinput for a key whose
	// keydown ghostty-web cancelled, in a later task. The shell gets the
	// key once.
	once("a key whose beforeinput comes late", "echo late", regexp.MustCompile(`(?m)^late$`), func() {
		p.keys("echo lat")
		err := chromedp.Do(p.ctx, chromedp.Evaluate[chromedp.Void](`(() => {
			const t = document.activeElement;
			const key = {key: "e", code: "KeyE", bubbles: true, cancelable: true};
			t.dispatchEvent(new KeyboardEvent("keydown", key));
			setTimeout(() => {
				t.dispatchEvent(new InputEvent("beforeinput", {inputType: "insertText", data: "e", bubbles: true, cancelable: true}));
				t.dispatchEvent(new KeyboardEvent("keyup", key));
			}, 50);
		})()`))
		if err != nil {
			t.Fatalf("typing a late key: %v", err)
		}
		time.Sleep(300 * time.Millisecond)
	})
	once("a paste", "echo pasted", regexp.MustCompile(`(?m)^pasted$`), func() {
		err := chromedp.Do(p.ctx, chromedp.Evaluate[chromedp.Void](`(() => {
			const dt = new DataTransfer();
			dt.setData("text/plain", "echo pasted");
			document.activeElement.dispatchEvent(new ClipboardEvent("paste", {clipboardData: dt, bubbles: true, cancelable: true}));
		})()`))
		if err != nil {
			t.Fatalf("pasting: %v", err)
		}
	})
}

// servePage packs the page with a build of hail by the compiler, "go" or
// "tinygo", serves it, and returns its address. It skips the test when the
// compiler is not on the path.
func servePage(t *testing.T, compiler string) string {
	t.Helper()
	if _, err := exec.LookPath(compiler); err != nil {
		t.Skipf("%s is not on the path", compiler)
	}
	dir := t.TempDir()
	args := []string{"run", "./web", "-o", dir}
	if compiler == "go" {
		args = append(args, "-go")
	}
	// The tool is a command of the module of hail, in the folder above.
	cmd := exec.CommandContext(t.Context(), "go", args...)
	cmd.Dir = ".."
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("packing the page with %s: %v\n%s", compiler, err, out)
	}
	files := http.FileServer(http.Dir(dir))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if filepath.Ext(r.URL.Path) == ".wasm" {
			w.Header().Set("Content-Type", "application/wasm")
		}
		files.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/"
}

// zone is the time zone that the test gives the browser. Japan has no
// summer time, so its name is JST all year.
const zone = "Asia/Tokyo"

// wait is how long a check waits for the screen to show what it wants. A
// runner of CI is several times slower than a desktop.
const wait = 30 * time.Second

// page is the page in a tab of Chrome.
type page struct {
	t   *testing.T
	ctx context.Context
}

// screenJS returns the text of the buffer of the terminal, with the lines
// of its scrollback, and with no blank lines at the end.
const screenJS = `(() => {
	if (!window.hail) return "";
	const b = hail.term.buffer.active, out = [];
	for (let i = 0; i < b.length; i++) out.push(b.getLine(i).translateToString(true));
	return out.join("\n").replace(/\n+$/, "");
})()`

// screen returns the text of the terminal.
func (p *page) screen() string {
	p.t.Helper()
	s, err := chromedp.Run(p.ctx, chromedp.Evaluate[string](screenJS))
	if err != nil {
		p.t.Fatalf("reading the screen: %v", err)
	}
	return s
}

// cols returns the width of the terminal.
func (p *page) cols() int {
	p.t.Helper()
	n, err := chromedp.Run(p.ctx, chromedp.Evaluate[int]("hail.term.cols"))
	if err != nil {
		p.t.Fatalf("reading the width: %v", err)
	}
	return n
}

// count returns how many times the screen holds re.
func (p *page) count(re *regexp.Regexp) int {
	p.t.Helper()
	return len(re.FindAllStringIndex(p.screen(), -1))
}

// waitMore waits until the screen holds re more often than before.
func (p *page) waitMore(re *regexp.Regexp, before int, d time.Duration) bool {
	p.t.Helper()
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if p.count(re) > before {
			return true
		}
	}
	return false
}

// keys types keys, as kb encodes them.
func (p *page) keys(keys string, opts ...chromedp.KeyOption) {
	p.t.Helper()
	if err := chromedp.Do(p.ctx, chromedp.KeyEvent(keys, opts...)); err != nil {
		p.t.Fatalf("typing %q: %v", keys, err)
	}
}

// check reports a check that failed, with the screen.
func (p *page) check(name string, ok bool) {
	p.t.Helper()
	if !ok {
		p.t.Errorf("%s: the screen does not show it:\n%s", name, p.screen())
	}
}

// run types a line and Enter, and checks that the screen then holds want
// once more.
func (p *page) run(name, line string, want *regexp.Regexp) {
	p.t.Helper()
	before := p.count(want)
	p.keys(line + kb.Enter)
	p.check(name, p.waitMore(want, before, wait))
}

// drive types into the shell, and checks what the terminal shows.
func drive(t *testing.T, p *page) {
	// translateToString trims the space after the prompt.
	prompt := regexp.MustCompile(`(?m)\$ ?$`)
	// A runner of CI loads and compiles the module of TinyGo slowly.
	if !p.waitMore(prompt, 0, 3*time.Minute) {
		t.Fatalf("the shell shows no prompt:\n%s", p.screen())
	}
	if err := chromedp.Do(p.ctx, chromedp.Evaluate[chromedp.Void]("hail.term.focus()")); err != nil {
		t.Fatal(err)
	}

	// The tool in web/ writes theme.json from the style of session.json,
	// onedark, and the page gives its colors to the terminal and the page.
	colors, err := chromedp.Run(p.ctx, chromedp.Evaluate[string](
		`hail.term.options.theme.background + " " + hail.term.options.theme.foreground + " " + getComputedStyle(document.body).backgroundColor`))
	if want := "#282c34 #abb2bf rgb(40, 44, 52)"; err != nil || colors != want {
		t.Errorf("the colors of the page: %q, %v, want %q", colors, err, want)
	}

	p.run("a file of the home directory", `echo "$(<welcome.txt)"`, regexp.MustCompile(`(?m)^Welcome to hail\.$`))
	p.run("echo", "echo hi", regexp.MustCompile(`(?m)^hi$`))
	p.run("the time zone of the browser", `echo "<$TZ> $(printf '%(%Z)T' -1)"`, regexp.MustCompile(`(?m)^<`+zone+`> JST$`))
	p.run("a pipeline", `echo a b c | while read x y z; do echo "$z-$y-$x"; done`, regexp.MustCompile(`(?m)^c-b-a$`))

	got := regexp.MustCompile(`(?m)^got <typed text>$`)
	before := p.count(got)
	p.keys("read x" + kb.Enter)
	time.Sleep(300 * time.Millisecond)
	p.keys("typed text" + kb.Enter)
	p.keys(`echo "got <$x>"` + kb.Enter)
	p.check("read", p.waitMore(got, before, wait))

	world := regexp.MustCompile(`(?m)^world$`)
	before = p.count(world)
	p.keys("echo wrld" + strings.Repeat(kb.ArrowLeft, 3) + "o" + kb.Enter)
	p.check("line editing with the arrows", p.waitMore(world, before, wait))

	before = p.count(world)
	p.keys(kb.ArrowUp)
	time.Sleep(200 * time.Millisecond)
	p.keys(kb.Enter)
	p.check("history", p.waitMore(world, before, wait))

	tabbed := regexp.MustCompile(`(?m)^tabbed$`)
	before = p.count(tabbed)
	p.keys("ech" + kb.Tab)
	time.Sleep(300 * time.Millisecond)
	p.keys("tabbed" + kb.Enter)
	p.check("Tab completes a builtin", p.waitMore(tabbed, before, wait))

	cols := p.cols()
	if err := chromedp.Do(p.ctx, chromedp.EmulateViewport(640, 480)); err != nil {
		t.Fatal(err)
	}
	newCols := cols
	for i := 0; i < 50 && newCols == cols; i++ {
		time.Sleep(100 * time.Millisecond)
		newCols = p.cols()
	}
	if newCols >= cols {
		t.Errorf("the terminal has %d columns after the resize, and %d before", newCols, cols)
	}
	// hail sets COLUMNS before it reads each command, as checkwinsize does
	// after each command. bash sets it at once, through readline. So the
	// shell sees the new size after one command.
	p.run("a command after the resize", "echo resized", regexp.MustCompile(`(?m)^resized$`))
	p.run("the shell sees the new size", `echo "cols=$COLUMNS"`, regexp.MustCompile(fmt.Sprintf(`(?m)^cols=%d$`, newCols)))

	ctrlC := regexp.MustCompile(`\^C`)
	before = p.count(ctrlC)
	loop := regexp.MustCompile(`while :; do :; done; echo after`)
	lines := p.count(loop)
	p.keys("while :; do :; done; echo after" + kb.Enter)
	// Ctrl-C goes to the worker apart from the keys, so the shell must
	// run the loop before it comes.
	p.check("the loop is typed", p.waitMore(loop, lines, wait))
	time.Sleep(1500 * time.Millisecond)
	p.keys("c", chromedp.KeyModifiers(chromedp.ModifierCtrl))
	p.check("Ctrl-C reaches the loop", p.waitMore(ctrlC, before, wait))
	p.run("Ctrl-C stops the loop with status 130", `echo "st=$?"`, regexp.MustCompile(`(?m)^st=130$`))
	p.check("the list stops after Ctrl-C", p.count(regexp.MustCompile(`(?m)^after$`)) == 0)
	p.check("the prompt starts a line after Ctrl-C", p.count(regexp.MustCompile(`(?m)^\^C$`)) > 0)

	exited := regexp.MustCompile(`\[exit status 3\.`)
	p.run("exit ends the shell with its status", "exit 3", exited)

	before = p.count(prompt)
	p.keys("x")
	p.check("a key starts a new shell", p.waitMore(prompt, before, wait))
	p.run("the new shell runs", "echo again", regexp.MustCompile(`(?m)^again$`))
	t.Logf("the screen:\n%s", p.screen())
}
