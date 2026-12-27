// Command manual makes the manual of tmux that hail shows. It is not part of
// hail.
//
//	go run ./guests/tmux/internal/cmd/manual
//
// It takes tmux.1 from the checkout of C tmux, at the commit that the port
// matches, and adds the sections of hail from guests/tmux/manual. groff makes
// the text. Then the command writes these files into guests/tmux/manual:
//
//   - tmux.txt.gz is the text.
//   - LICENSE is the notice at the head of tmux.1.
//   - source.tsv names the commit, and has a hash of each section of hail. A
//     test fails when one of them changed and the text did not.
//
// Run it in the root of the repository, after each move of matched and after
// each change of a section of hail.
package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/xo/hail/guests/tmux/internal/server"
)

// The folders and the table of upstream, from the root of the repository.
var (
	folder    = filepath.Join("guests", "tmux", "manual")
	upstreams = filepath.Join("guests", "tmux", "docs", "upstream", "upstreams.tsv")
)

func main() {
	checkout := flag.String("checkout", filepath.Join("guests", "tmux", "upstream", "tmux"), "the checkout of C tmux")
	flag.Parse()
	if err := run(context.Background(), *checkout); err != nil {
		fmt.Fprintln(os.Stderr, "manual:", err)
		os.Exit(1)
	}
}

// run writes the files from the checkout of C tmux.
func run(ctx context.Context, checkout string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	table, err := os.ReadFile(upstreams)
	if err != nil {
		return fmt.Errorf("reading the table of upstream: %w", err)
	}
	commit, err := matched(string(table))
	if err != nil {
		return err
	}
	source, err := command(ctx, "", "git", "-C", checkout, "show", commit+":tmux.1")
	if err != nil {
		return err
	}
	var sections [2]string
	sums := "source\tversion\ntmux.1\t" + commit + "\n"
	for i, name := range []string{"intro.mdoc", "differences.mdoc"} {
		b, err := os.ReadFile(filepath.Join(folder, name))
		if err != nil {
			return fmt.Errorf("reading a section of hail: %w", err)
		}
		sections[i] = strings.ReplaceAll(string(b), "@VERSION@", server.Version)
		sums += fmt.Sprintf("%s\t%x\n", name, sha256.Sum256(b))
	}
	notice, err := noticeOf(source)
	if err != nil {
		return err
	}
	page, err := join(source, sections[0], sections[1], notice)
	if err != nil {
		return err
	}
	// The options turn off the hyphens at the end of a line and the spaces that
	// make each line as long as the others, because both hide words from a
	// search.
	text, err := command(ctx, page, "groff", "-mdoc", "-Tascii", "-rLL=78n", "-rHY=0", "-dAD=l")
	if err != nil {
		return err
	}
	if text, err = clean(text); err != nil {
		return err
	}
	packed, err := pack(text)
	if err != nil {
		return err
	}
	for name, data := range map[string][]byte{
		"tmux.txt.gz": packed, "LICENSE": []byte(notice), "source.tsv": []byte(sums),
	} {
		if err := os.WriteFile(filepath.Join(folder, name), data, 0o644); err != nil { //nolint:gosec // files of the repository
			return fmt.Errorf("writing the manual: %w", err)
		}
	}
	fmt.Printf("tmux.1 at %s: %d lines, %d bytes, %d bytes packed\n",
		commit[:12], strings.Count(text, "\n"), len(text), len(packed))
	return nil
}

// command runs a program with the input stdin, and returns its output. A
// message on the standard error is an error too, because groff exits with 0
// after a warning.
func command(ctx context.Context, stdin, name string, args ...string) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(stdin), &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("running %s: %w: %s", name, err, stderr.String())
	}
	if stderr.Len() > 0 {
		return "", fmt.Errorf("running %s: %w: %s", name, errForm, stderr.String())
	}
	return stdout.String(), nil
}

var errForm = errors.New("unexpected form")

// matched returns the commit of C tmux that the port matches, from the table of
// upstream.
func matched(table string) (string, error) {
	header, row, _ := strings.Cut(strings.TrimSpace(table), "\n")
	names, cols := strings.Split(header, "\t"), strings.Split(row, "\t")
	if n := len(names) - 1; len(cols) == n+1 && names[n] == "matched" && commitHash.MatchString(cols[n]) {
		return cols[n], nil
	}
	return "", fmt.Errorf("the table of upstream: %w", errForm)
}

var commitHash = regexp.MustCompile(`^[0-9a-f]{40}$`)

// noticeOf returns the copyright and the license from the comment at the head
// of source.
func noticeOf(source string) (string, error) {
	var b strings.Builder
	for line := range strings.Lines(source) {
		text, ok := strings.CutPrefix(line, `.\"`)
		if !ok {
			break
		}
		if text = strings.TrimPrefix(text, " "); !strings.HasPrefix(text, "$OpenBSD") {
			b.WriteString(text)
		}
	}
	notice := strings.TrimSpace(b.String()) + "\n"
	if !strings.HasPrefix(notice, "Copyright (c) ") || !strings.Contains(notice, "\nPermission to use, copy, modify, and distribute") {
		return "", fmt.Errorf("the notice of tmux.1: %w", errForm)
	}
	return notice, nil
}

// join returns source with intro before its description, and with differences
// and the notice at its end. It changes only what the build of C tmux and the
// system fill in: the folder of tmux.conf and the name of the system.
func join(source, intro, differences, notice string) (string, error) {
	for _, r := range [][2]string{
		{"\n.Os\n", "\n.Os hail\n"},
		{"\n.Sh DESCRIPTION\n", "\n" + intro + ".Sh DESCRIPTION\n"},
	} {
		if strings.Count(source, r[0]) != 1 {
			return "", fmt.Errorf("tmux.1 without one line %s: %w", strings.TrimSpace(r[0]), errForm)
		}
		source = strings.Replace(source, r[0], r[1], 1)
	}
	source = strings.ReplaceAll(source, "@SYSCONFDIR@", "/etc")
	return source + differences + ".Sh LICENSE\n.Bd -literal\n" + notice + ".Ed\n", nil
}

var (
	// link matches the start or the end of a hyperlink (OSC 8).
	link = regexp.MustCompile("\x1b\\]8;[^\x1b]*\x1b\\\\")
	// lines matches the form of the text that hail holds.
	lines = regexp.MustCompile("^(?:[ -~\n]|\x1b\\[(?:0|1|4|22|24)?m)+$")
)

// clean returns the output of groff without its hyperlinks and the empty lines
// at its ends.
func clean(text string) (string, error) {
	text = strings.Trim(link.ReplaceAllLiteralString(text, ""), "\n") + "\n"
	if !lines.MatchString(text) {
		return "", fmt.Errorf("the output of groff: %w", errForm)
	}
	return text, nil
}

// pack compresses text. The same text gives the same bytes with the same release
// of Go.
func pack(text string) ([]byte, error) {
	var b bytes.Buffer
	w, err := gzip.NewWriterLevel(&b, gzip.BestCompression)
	if err != nil {
		return nil, fmt.Errorf("compressing the manual: %w", err)
	}
	if _, err := w.Write([]byte(text)); err != nil {
		return nil, fmt.Errorf("compressing the manual: %w", err)
	}
	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("compressing the manual: %w", err)
	}
	return b.Bytes(), nil
}
