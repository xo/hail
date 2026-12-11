package icdiff

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"strings"

	"github.com/xo/hail/applet"
)

// GitIcdiff is the applet git-icdiff. It runs git difftool with icdiff,
// and sends the output to a pager, as the script git-icdiff of icdiff
// 2.0.10 does (W133). It runs git and the pager through the runner of the
// invocation, so it gives no user more than the script gives (D56).
var GitIcdiff = &applet.Command{Name: "git-icdiff", Run: runGit}

// gitConfig returns the setting key of git, without its newlines, or ""
// when git has none.
func gitConfig(ctx context.Context, inv *applet.Invocation, key string) string {
	var out bytes.Buffer
	child := *inv
	child.Stdin = strings.NewReader("")
	child.Stdout = &out
	if _, err := inv.Runner.Run(ctx, &child, []string{"git", "config", "--get", key}); err != nil {
		return ""
	}
	return strings.TrimRight(out.String(), "\n")
}

// runGit runs git-icdiff.
func runGit(ctx context.Context, inv *applet.Invocation) applet.Result {
	if inv.Runner == nil {
		inv.Errorf("cannot run git here")
		return applet.Exit(127)
	}
	opts := gitConfig(ctx, inv, "icdiff.options")
	pager := gitConfig(ctx, inv, "icdiff.pager")
	if pager == "" {
		pager = gitConfig(ctx, inv, "core.pager")
	}
	if pager == "" {
		pager = inv.Env.Get("PAGER")
	}
	if pager == "" {
		pager = "less"
	}
	if pager == "less" || pager == "more" || strings.HasPrefix(pager, "less ") || strings.HasPrefix(pager, "more ") {
		pager += " -R"
	}
	argv := append([]string{"git", "difftool", "--no-prompt", "--extcmd=icdiff " + opts + " --is-git-diff"}, inv.Args[1:]...)
	words := strings.FieldsFunc(pager, func(r rune) bool { return r == ' ' || r == '\t' || r == '\n' })

	pr, pw := io.Pipe()
	git := *inv
	git.Stdout = pw
	task := applet.Go(func() {
		_, _ = inv.Runner.Run(ctx, &git, argv)
		_ = pw.Close()
	})
	defer func() {
		_ = pr.Close()
		_ = task.Wait()
	}()
	if len(words) == 0 {
		_, _ = io.Copy(io.Discard, pr)
		return applet.Exit(0)
	}
	view := *inv
	view.Stdin = pr
	res, err := inv.Runner.Run(ctx, &view, words)
	switch {
	case errors.Is(err, fs.ErrNotExist) && strings.Contains(words[0], "/"):
		inv.Errorf("%s: No such file or directory", words[0])
		return applet.Exit(127)
	case errors.Is(err, fs.ErrNotExist):
		inv.Errorf("%s: command not found", words[0])
		return applet.Exit(127)
	case err != nil:
		inv.Errorf("%s: %s", words[0], applet.ErrorText(err))
		return applet.Exit(126)
	}
	return res
}
