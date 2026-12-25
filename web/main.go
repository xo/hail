// Command web packs the browser build of a program and its host page into a
// folder of static files, and serves the folder for a test (D20, D21, W19).
//
//	go run ./web [-o build/web] [-go] [-pkg .] [-session FILE] [-vendor] [-serve ADDR]
//
// It builds the package with TinyGo for js/wasm, with -no-debug and
// -stack-size=8MB (D22, D28), or with Go when -go is given. It copies
// wasm_exec.js from the toolchain that built the module, because the file
// of Go and the file of TinyGo differ. It then writes the page: index.html,
// page.js, worker.js and session.json. session.json holds the title, a line
// that the page shows first, the style of the colors, and the options of
// the session. -session names another file to use in place of the one in
// static/.
//
// The tool also writes theme.json: the background, the foreground and the
// cursor of the terminal, from the style of transit that the key "style"
// of session.json names, by name or by the path of a style file. The style
// is onedark when the key is missing. onedark is also the style of hail
// when nothing names another, so the page and the shell match.
//
// The page loads ghostty-web from cdn.jsdelivr.net, at a pinned release,
// with the SHA-384 of each file. With -vendor, the tool downloads those
// files, checks each one against its SHA-384, and writes them under
// vendor/ beside index.html, so that the page loads nothing from another
// host.
//
// With -serve, the command serves the folder over HTTP at ADDR, such as
// localhost:8099, until it is stopped.
//
// This folder holds the page for hail until the shared repository of D21
// exists. It imports no package of hail, so that it moves there as it is.
package main

import (
	"bytes"
	"crypto/sha512"
	"embed"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/xo/transit/styles"
)

// defaultStyle is the style of the page when session.json names none. It
// is the default style of hail.
const defaultStyle = "onedark"

// static holds the page.
//
//go:embed static
var static embed.FS

func main() {
	out := flag.String("o", filepath.Join("build", "web"), "the folder to write")
	useGo := flag.Bool("go", false, "build with Go instead of TinyGo")
	pkg := flag.String("pkg", ".", "the package to build")
	session := flag.String("session", "", "the session.json to use in place of the one in static/")
	vendor := flag.Bool("vendor", false, "write the files of ghostty-web beside the page, and load them from there")
	serve := flag.String("serve", "", "serve the folder at this address, such as localhost:8099")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := pack(*out, *pkg, *session, *useGo); err != nil {
		log.Fatal(err)
	}
	if *vendor {
		if err := vendorPage(*out); err != nil {
			log.Fatal(err)
		}
	}
	if *serve != "" {
		if err := listen(*out, *serve); err != nil {
			log.Fatal(err)
		}
	}
}

// pack builds pkg into the folder out, with the runtime of its compiler,
// and writes the page there.
func pack(out, pkg, session string, useGo bool) error {
	if err := os.MkdirAll(out, 0o755); err != nil {
		return fmt.Errorf("making %s: %w", out, err)
	}
	module := filepath.Join(out, "main.wasm")
	runtime, err := build(module, pkg, useGo)
	if err != nil {
		return err
	}
	if err := copyFile(filepath.Join(out, "wasm_exec.js"), runtime); err != nil {
		return err
	}
	page, err := fs.Sub(static, "static")
	if err != nil {
		return fmt.Errorf("reading the page: %w", err)
	}
	// os.CopyFS does not replace a file that exists, so the page is written
	// file by file.
	if err := fs.WalkDir(page, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(out, name), 0o755)
		}
		b, err := fs.ReadFile(page, name)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(out, name), b, 0o644)
	}); err != nil {
		return fmt.Errorf("writing the page: %w", err)
	}
	if session != "" {
		if err := copyFile(filepath.Join(out, "session.json"), session); err != nil {
			return err
		}
	}
	if err := writeTheme(out); err != nil {
		return err
	}
	info, err := os.Stat(module)
	if err != nil {
		return fmt.Errorf("reading the size of the module: %w", err)
	}
	log.Printf("wrote %s, with a module of %.1f MB", out, float64(info.Size())/1e6)
	return nil
}

// theme is what theme.json holds: the colors of the terminal of the page,
// by the names of the theme of ghostty-web. A color that the style does not
// give is left out, and the page keeps its own.
type theme struct {
	Style        string `json:"style"`
	Background   string `json:"background,omitempty"`
	Foreground   string `json:"foreground,omitempty"`
	Cursor       string `json:"cursor,omitempty"`
	CursorAccent string `json:"cursorAccent,omitempty"`
}

// writeTheme writes theme.json in the folder out, from the style that
// session.json in out names.
func writeTheme(out string) error {
	name, err := sessionStyle(filepath.Join(out, "session.json"))
	if err != nil {
		return err
	}
	style, err := loadStyle(name)
	if err != nil {
		return err
	}
	t := theme{Style: style.Name}
	if c := style.Background(); c.IsSet() {
		t.Background, t.CursorAccent = hexColor(c), hexColor(c)
	}
	if c := style.Default.Fg; c.IsSet() {
		t.Foreground, t.Cursor = hexColor(c), hexColor(c)
	}
	b, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding the theme: %w", err)
	}
	if err := os.WriteFile(filepath.Join(out, "theme.json"), append(b, '\n'), 0o644); err != nil {
		return fmt.Errorf("writing theme.json: %w", err)
	}
	return nil
}

// sessionStyle returns the style that the session file at path names, or
// defaultStyle when it names none.
func sessionStyle(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", path, err)
	}
	var s struct {
		Style string `json:"style"`
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return "", fmt.Errorf("reading %s: %w", path, err)
	}
	if s.Style == "" {
		return defaultStyle, nil
	}
	return s.Style, nil
}

// loadStyle returns the style of transit that name names: the style file
// at a path, when name holds a slash or ends in ".json", as hail reads
// editor.style, or else the bundled style of that name.
func loadStyle(name string) (*styles.Style, error) {
	if strings.ContainsAny(name, `/\`) || strings.HasSuffix(name, ".json") {
		b, err := os.ReadFile(name)
		if err != nil {
			return nil, fmt.Errorf("reading the style file %s: %w", name, err)
		}
		s, err := styles.Parse(b)
		if err != nil {
			return nil, fmt.Errorf("reading the style file %s: %w", name, err)
		}
		return s, nil
	}
	s, ok := styles.Get(name)
	if !ok {
		return nil, fmt.Errorf("session.json names the style %q, which transit does not have", name)
	}
	return s, nil
}

// hexColor returns the color c as #rrggbb. An ANSI color and one of the 256
// colors take the colors of xterm.
func hexColor(c styles.Color) string {
	r, g, b := c.RGB()
	return fmt.Sprintf("#%02x%02x%02x", r, g, b)
}

// build builds pkg for js/wasm into the file module, and returns the path
// of wasm_exec.js of the compiler.
func build(module, pkg string, useGo bool) (string, error) {
	var cmd *exec.Cmd
	var runtime string
	if useGo {
		root, err := toolEnv("go", "GOROOT")
		if err != nil {
			return "", err
		}
		runtime = filepath.Join(root, "lib", "wasm", "wasm_exec.js")
		cmd = exec.Command("go", "build", "-trimpath", "-ldflags=-s -w", "-o", module, pkg)
		cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
	} else {
		root, err := toolEnv("tinygo", "TINYGOROOT")
		if err != nil {
			return "", err
		}
		runtime = filepath.Join(root, "targets", "wasm_exec.js")
		// D28: every build of TinyGo names the size of the stack. D22:
		// the page ships the build without debug information.
		cmd = exec.Command("tinygo", "build", "-tags", "noasm", "-no-debug", "-stack-size=8MB", "-target", "wasm", "-o", module, pkg)
	}
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	log.Printf("running %s", strings.Join(cmd.Args, " "))
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("building %s: %w", pkg, err)
	}
	return runtime, nil
}

// toolEnv returns the variable name of the environment of the tool, "go" or
// "tinygo".
func toolEnv(tool, name string) (string, error) {
	b, err := exec.Command(tool, "env", name).Output()
	if err != nil {
		return "", fmt.Errorf("running %s env %s: %w", tool, name, err)
	}
	v := strings.TrimSpace(string(b))
	if v == "" {
		return "", fmt.Errorf("%s env %s is empty", tool, name)
	}
	return v, nil
}

// copyFile copies the file src to dst.
func copyFile(dst, src string) error {
	b, err := os.ReadFile(src)
	if err != nil {
		return fmt.Errorf("reading %s: %w", src, err)
	}
	if err := os.WriteFile(dst, b, 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", dst, err)
	}
	return nil
}

// listen serves the folder dir at addr.
func listen(dir, addr string) error {
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listening on %s: %w", addr, err)
	}
	log.Printf("serving %s at http://%s/", dir, l.Addr())
	return http.Serve(l, handler(dir)) //nolint:gosec // a server for a test on the host
}

// handler serves the files of the folder dir. A browser runs a module only
// when its content type is application/wasm. The handler tells the browser
// not to keep a copy, so that a new build shows after a reload.
func handler(dir string) http.Handler {
	files := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".wasm") {
			w.Header().Set("Content-Type", "application/wasm")
		}
		w.Header().Set("Cache-Control", "no-store")
		files.ServeHTTP(w, r)
	})
}

// importMap is the part of the import map of index.html that -vendor
// reads: the SHA-384 of each file, by its URL.
type importMap struct {
	Integrity map[string]string `json:"integrity"`
}

// vendorPage downloads each file that the import map of the index.html in
// the folder out names in its integrity, checks it against its SHA-384, and
// writes it under vendor/ in out. It then makes the import map name those
// files, with the same SHA-384, so that the page loads them from its own
// host.
func vendorPage(out string) error {
	index := filepath.Join(out, "index.html")
	page, err := os.ReadFile(index)
	if err != nil {
		return err
	}
	const open, end = `<script type="importmap">`, `</script>`
	i := bytes.Index(page, []byte(open))
	if i < 0 {
		return fmt.Errorf("%s holds no import map", index)
	}
	j := bytes.Index(page[i:], []byte(end))
	if j < 0 {
		return fmt.Errorf("%s: the import map does not end", index)
	}
	var m importMap
	if err := json.Unmarshal(page[i+len(open):i+j], &m); err != nil {
		return fmt.Errorf("reading the import map of %s: %w", index, err)
	}
	client := &http.Client{Timeout: time.Minute}
	local := make(map[string]string, len(m.Integrity))
	for url, sum := range m.Integrity {
		b, err := download(client, url)
		if err != nil {
			return err
		}
		h := sha512.Sum384(b)
		if got := "sha384-" + base64.StdEncoding.EncodeToString(h[:]); got != sum {
			return fmt.Errorf("%s: the SHA-384 is %s, and the page pins %s", url, got, sum)
		}
		name := path.Join("vendor", vendorDir(url), path.Base(url))
		if err := os.MkdirAll(filepath.Join(out, filepath.FromSlash(path.Dir(name))), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(out, filepath.FromSlash(name)), b, 0o644); err != nil {
			return err
		}
		local[url] = "./" + name
	}
	// A module imports its neighbors by relative paths, so each file keeps
	// its name in one folder for each folder of the CDN.
	text := string(page[i+len(open) : i+j])
	for url, name := range local {
		text = strings.ReplaceAll(text, url, name)
	}
	if strings.Contains(text, "://") {
		return fmt.Errorf("%s: an import of another host has no SHA-384 to check", index)
	}
	page = append(append(append([]byte{}, page[:i+len(open)]...), text...), page[i+j:]...)
	if err := os.WriteFile(index, page, 0o644); err != nil {
		return err
	}
	log.Printf("wrote %d files of the page under %s", len(local), filepath.Join(out, "vendor"))
	return nil
}

// vendorDir returns the folder under vendor/ of a file at url: the package
// and its version, such as ghostty-web@0.4.0, or the host.
func vendorDir(url string) string {
	rest := url[strings.Index(url, "://")+3:]
	parts := strings.Split(rest, "/")
	for k, p := range parts {
		if k > 0 && parts[k-1] == "npm" {
			return p
		}
	}
	return parts[0]
}

// download returns the body of url.
func download(client *http.Client, url string) ([]byte, error) {
	resp, err := client.Get(url)
	if err != nil {
		return nil, fmt.Errorf("downloading %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("downloading %s: %s", url, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, fmt.Errorf("downloading %s: %w", url, err)
	}
	return b, nil
}
