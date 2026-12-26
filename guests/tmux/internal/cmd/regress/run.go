package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// verdict is how a script ended.
type verdict string

const (
	verdictPass    verdict = "PASS"
	verdictSkip    verdict = "SKIP"
	verdictFail    verdict = "FAIL"
	verdictTimeout verdict = "TIMEOUT"
)

// skipStatus is the status of a script that cannot run on this system, as
// regress/Makefile of tmux reads it.
const skipStatus = 101

// maxLog bounds the output of a script that the program keeps.
const maxLog = 8 << 20

// result is the result of one script.
type result struct {
	script  string
	verdict verdict
	took    time.Duration
}

// runner runs scripts.
type runner struct {
	tmux     string
	dir      string
	logs     string
	timeout  time.Duration
	isolated bool
}

// isolation gives a script a /tmp and process IDs of its own, so that the
// servers of a script cannot meet those of another one or of the user, and
// none of them lives longer than the script. It takes the user ID, the group
// ID and the command.
//
// The first shell is process 1 of the namespace. It waits for the script and
// does not become it, because process 1 must reap the servers that the
// script leaves. Without that, a script that waits for the end of a server
// sees it as a zombie and never goes on. The second unshare gives the script
// the IDs of the user back, because a script can test them.
const isolation = `mount -t tmpfs -o mode=1777 tmpfs /tmp || exit 125
u=$1 g=$2; shift 2
unshare --user --map-user="$u" --map-group="$g" "$@"
exit $?`

// command returns the arguments that run args, in namespaces of their own
// when isolated is true.
func command(isolated bool, args ...string) []string {
	if !isolated {
		return args
	}
	return slices.Concat([]string{"unshare", "--map-root-user", "--mount", "--pid", "--fork",
		"--mount-proc", "--kill-child", "sh", "-c", isolation, "sh",
		strconv.Itoa(os.Getuid()), strconv.Itoa(os.Getgid())}, args)
}

// canIsolate reports whether this system gives a user such namespaces.
func canIsolate(ctx context.Context) bool {
	args := command(true, "true")
	return exec.CommandContext(ctx, args[0], args[1:]...).Run() == nil
}

// runAll runs the scripts, at most jobs at once, and returns the results in
// the order of scripts.
func (r runner) runAll(ctx context.Context, scripts []string, jobs int) ([]result, error) {
	if err := os.MkdirAll(r.logs, 0o755); err != nil {
		return nil, fmt.Errorf("making the folder of the logs: %w", err)
	}
	// Remove only the logs of these scripts. The folder comes from a flag, and
	// it can hold other files.
	for _, s := range scripts {
		if err := os.Remove(filepath.Join(r.logs, s+".log")); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("removing an old log: %w", err)
		}
	}
	results := make([]result, len(scripts))
	errs := make([]error, len(scripts))
	next := make(chan int)
	var wg sync.WaitGroup
	for range min(jobs, len(scripts)) {
		wg.Go(func() {
			for i := range next {
				results[i], errs[i] = r.run(ctx, scripts[i])
				if errs[i] == nil {
					fmt.Printf("%-44s %s (%.1fs)\n", scripts[i], results[i].verdict, results[i].took.Seconds())
				}
			}
		})
	}
	for i := range scripts {
		next <- i
	}
	close(next)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("running the scripts: %w", err)
	}
	return results, errors.Join(errs...)
}

// run runs one script as regress/Makefile of tmux does, with an environment
// that holds only what the Makefile gives.
//
// It does not set TMUX_TMPDIR to separate the scripts. Some scripts start a
// client with env -i, which drops the variable, and the client then looks
// for its server in /tmp.
func (r runner) run(ctx context.Context, script string) (result, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	// An isolated script has its own /tmp, which goes away with it.
	home := "/tmp"
	if !r.isolated {
		dir, err := os.MkdirTemp("", "regress-home-")
		if err != nil {
			return result{}, fmt.Errorf("making a home folder for %s: %w", script, err)
		}
		defer func() { _ = os.RemoveAll(dir) }()
		home = dir
	}
	args := command(r.isolated, "sh", "-x", script+".sh")
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = r.dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "SHELL=/bin/sh",
		"LC_CTYPE=C.UTF-8", "MallocNanoZone=0", "TEST_TMUX=" + r.tmux}
	// A race build sleeps for 1 second at each exit unless GORACE turns it off.
	if v, ok := os.LookupEnv("GORACE"); ok {
		cmd.Env = append(cmd.Env, "GORACE="+v)
	}
	var out tail
	cmd.Stdout, cmd.Stderr = &out, &out
	// A server that a script leaves can hold the output open.
	cmd.WaitDelay = 5 * time.Second
	start := time.Now()
	err := cmd.Run()
	res := result{script: script, took: time.Since(start)}
	var ee *exec.ExitError
	switch {
	case ctx.Err() != nil:
		res.verdict = verdictTimeout
	case err == nil, errors.Is(err, exec.ErrWaitDelay):
		res.verdict = verdictPass
	case errors.As(err, &ee) && ee.ExitCode() == skipStatus:
		res.verdict = verdictSkip
	case errors.As(err, &ee):
		res.verdict = verdictFail
	default:
		return result{}, fmt.Errorf("starting %s: %w", script, err)
	}
	if res.verdict == verdictPass {
		return res, nil
	}
	if err := os.WriteFile(filepath.Join(r.logs, script+".log"), out.Bytes(), 0o644); err != nil {
		return result{}, fmt.Errorf("writing the log of %s: %w", script, err)
	}
	return res, nil
}

// tail is a writer that keeps about the last maxLog bytes.
type tail struct {
	bytes.Buffer
}

// Write adds p, and drops the oldest half when the buffer is full.
func (t *tail) Write(p []byte) (int, error) {
	if t.Len() > maxLog {
		t.Next(t.Len() / 2)
	}
	return t.Buffer.Write(p) //nolint:wrapcheck // A bytes.Buffer gives no error.
}

// summary counts the results.
func summary(results []result) string {
	count := make(map[verdict]int)
	for _, r := range results {
		count[r.verdict]++
	}
	parts := make([]string, 0, 4)
	for _, v := range []verdict{verdictPass, verdictFail, verdictTimeout, verdictSkip} {
		parts = append(parts, fmt.Sprintf("%s %d", v, count[v]))
	}
	return fmt.Sprintf("%d scripts: %s", len(results), strings.Join(parts, ", "))
}
