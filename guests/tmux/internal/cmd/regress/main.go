// Command regress runs the regression scripts of C tmux against a tmux (D104).
//
//	contrib/contain.sh go run ./internal/cmd/regress -tmux ./tmux
//	contrib/contain.sh go run ./internal/cmd/regress -reference
//
// The scripts come from the build of test/oracle/build.sh, so they are the
// scripts of the commit that the port follows. test/regress/expected.tsv
// says what to expect of each script. The program fails when a script that
// must pass does not pass, whatever the count of the scripts that pass. With
// -reference it runs C tmux itself, and every script must pass.
//
// The program needs a POSIX system with sh. Run it in the root of the
// repository.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"time"
)

// config holds the flags.
type config struct {
	tmux      string
	tree      string
	expected  string
	logs      string
	run       string
	jobs      int
	timeout   time.Duration
	reference bool
}

func main() {
	var c config
	flag.StringVar(&c.tmux, "tmux", "", "the `file` of the tmux to test")
	flag.BoolVar(&c.reference, "reference", false, "test the C tmux of test/oracle/build.sh")
	flag.StringVar(&c.tree, "tree", filepath.Join("test", ".oracle", "current"), "the `folder` with the build of C tmux")
	flag.StringVar(&c.expected, "expected", filepath.Join("test", "regress", "expected.tsv"), "the `file` with the expected results")
	flag.StringVar(&c.logs, "logs", filepath.Join("test", ".oracle", "logs"), "the `folder` for the output of each script that does not pass")
	flag.StringVar(&c.run, "run", "", "run only the scripts whose name matches the regular expression")
	flag.IntVar(&c.jobs, "j", 4, "how many scripts run at once")
	flag.DurationVar(&c.timeout, "timeout", 3*time.Minute, "the limit of time of each script")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := c.main(ctx)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "regress:", err)
		os.Exit(1)
	}
}

// main runs the scripts and reports what was not expected.
func (c config) main(ctx context.Context) error {
	if c.reference == (c.tmux != "") {
		return errors.New("give one of -tmux and -reference")
	}
	if c.jobs < 1 {
		return fmt.Errorf("-j is %d, and it must be at least 1", c.jobs)
	}
	filter, err := regexp.Compile(c.run)
	if err != nil {
		return fmt.Errorf("reading -run: %w", err)
	}
	tree, err := filepath.EvalSymlinks(c.tree)
	if err != nil {
		return fmt.Errorf("finding the build of C tmux: %w. Run test/oracle/build.sh", err)
	}
	if tree, err = filepath.Abs(tree); err != nil {
		return fmt.Errorf("finding the build of C tmux: %w", err)
	}
	if c.reference {
		c.tmux = filepath.Join(tree, "tmux")
	}
	if c.tmux, err = filepath.Abs(c.tmux); err != nil {
		return fmt.Errorf("finding the tmux to test: %w", err)
	}
	if _, err := os.Stat(c.tmux); err != nil {
		return fmt.Errorf("finding the tmux to test: %w", err)
	}
	scripts, err := listScripts(filepath.Join(tree, "regress"))
	if err != nil {
		return err
	}
	want, err := readExpected(c.expected)
	if err != nil {
		return err
	}
	problems := compareLists(scripts, want)
	r := runner{tmux: c.tmux, dir: filepath.Join(tree, "regress"), logs: c.logs, timeout: c.timeout}
	r.isolated = canIsolate(ctx)
	fmt.Printf("%s, %d at once, private /tmp: %v\n", c.tmux, c.jobs, r.isolated)
	var selected []string
	for _, s := range scripts {
		if filter.MatchString(s) {
			selected = append(selected, s)
		}
	}
	if len(selected) == 0 {
		return fmt.Errorf("no script matches %q", c.run)
	}
	results, err := r.runAll(ctx, selected, c.jobs)
	if err != nil {
		return err
	}
	problems = append(problems, judge(results, want, c.reference)...)
	fmt.Println(summary(results))
	for _, p := range problems {
		fmt.Println("problem:", p)
	}
	if len(problems) > 0 {
		return fmt.Errorf("%d problems. The logs are in %s", len(problems), c.logs)
	}
	return nil
}
