//go:build linux

package main

// This file records the answers of z.sh to the cases of the builtin z
// (D51), when --z names z.sh. zcase holds the cases and the pin of z.sh.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/goccy/go-yaml"

	"github.com/xo/hail/internal/compat"
	"github.com/xo/hail/internal/zcase"
)

// zTimeout is the time that one case of z can take.
const zTimeout = 10 * time.Second

// zMaxOutput is the most output of one case that the recorder keeps.
const zMaxOutput = 1 << 20

// recordZ runs each case of the file cases under bash with z.sh sourced,
// and writes the answers to the file out.
func recordZ(ctx context.Context, bash, zsh, cases, out string) error {
	body, err := os.ReadFile(zsh)
	if err != nil {
		return fmt.Errorf("reading z.sh: %w", err)
	}
	sum := sha256.Sum256(body)
	if got := hex.EncodeToString(sum[:]); got != zcase.SHA256 {
		return fmt.Errorf("checking z.sh: %s has the SHA-256 sum %s, and z.sh at commit %s has %s", zsh, got, zcase.Commit, zcase.SHA256)
	}
	zsh, err = filepath.Abs(zsh)
	if err != nil {
		return fmt.Errorf("finding z.sh: %w", err)
	}
	list, err := zcase.ReadCases(cases)
	if err != nil {
		return err
	}
	answers := make([]zcase.Answer, 0, len(list))
	for _, c := range list {
		a, err := recordZCase(ctx, bash, zsh, c)
		if err != nil {
			return fmt.Errorf("recording the case %q: %w", c.Name, err)
		}
		answers = append(answers, a)
	}
	data, err := yaml.MarshalWithOptions(answers, yaml.UseLiteralStyleIfMultiline(true))
	if err != nil {
		return fmt.Errorf("writing the answers: %w", err)
	}
	header := fmt.Sprintf("# The answers of z.sh at commit %s, sourced in bash %s,\n# to the cases of %s. internal/cmd/golden writes this file (D51).\n", zcase.Commit, compat.PinnedBash, filepath.ToSlash(cases))
	if err := os.WriteFile(out, append([]byte(header), data...), 0o644); err != nil {
		return fmt.Errorf("writing the answers: %w", err)
	}
	fmt.Printf("%d cases of z recorded\n", len(answers))
	return nil
}

// recordZCase runs the case c in a new folder.
func recordZCase(ctx context.Context, bash, zsh string, c zcase.Case) (zcase.Answer, error) {
	dir, err := os.MkdirTemp("", "hail-z-")
	if err != nil {
		return zcase.Answer{}, fmt.Errorf("making the folder: %w", err)
	}
	defer os.RemoveAll(dir)
	// The folder can be a link, as /tmp is on some systems, and z.sh
	// records the physical path.
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return zcase.Answer{}, fmt.Errorf("reading the folder: %w", err)
	}
	if err := c.Prepare(dir); err != nil {
		return zcase.Answer{}, err
	}
	// date of z.sh gives the time of the cases. z.sh calls \date, which
	// skips an alias and not a function. The alias z of z.sh is _z 2>&1,
	// and the cases run _z without 2>&1, so that the answers keep the
	// standard output and the standard error of _z apart.
	script := zcase.Prelude() + c.Setup + "\n" +
		fmt.Sprintf("date() { command printf '%%s\\n' %d; }\n", zcase.Now) +
		". " + shellQuote(zsh) + "\nalias z=_z\n" + c.Script
	file := filepath.Join(dir, ".script")
	if err := os.WriteFile(file, []byte(script), 0o644); err != nil {
		return zcase.Answer{}, fmt.Errorf("writing the script: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, zTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bash, "--norc", "--noprofile", file)
	cmd.Dir = dir
	cmd.Env = zcase.Env(dir)
	var stdout, stderr limitedBuffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	status := 0
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return zcase.Answer{}, fmt.Errorf("running bash: %w", ctx.Err())
	case errors.As(err, &exit):
		status = exit.ExitCode()
	case err != nil:
		return zcase.Answer{}, fmt.Errorf("running bash: %w", err)
	}
	if err := os.Remove(file); err != nil {
		return zcase.Answer{}, fmt.Errorf("removing the script: %w", err)
	}
	return c.Result(dir, stdout.String(), stderr.String(), status)
}

// limitedBuffer keeps the first zMaxOutput bytes written to it.
type limitedBuffer struct {
	bytes.Buffer
}

// Write keeps what fits, and takes the rest without keeping it.
func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := zMaxOutput - b.Len(); room > 0 {
		b.Buffer.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

// shellQuote quotes s for the shell.
func shellQuote(s string) string {
	return "'" + string(bytes.ReplaceAll([]byte(s), []byte("'"), []byte(`'\''`))) + "'"
}
