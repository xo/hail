package parallel

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/applet"
)

// perlScript is the program that runs the expressions that hail does not run
// itself. It reads and writes texts, each after a line with its length. A
// request is "c" and the code, or "e", the number of the code, the numbers of
// the job, the value of $_ and the arguments. The answer of "c" is an error or
// an empty text. The answer of "e" is an error, "1" after skip, "1" after uq
// and the value of $_.
const perlScript = `
binmode STDIN; binmode STDOUT; $| = 1;
our ($hail_seq, $hail_slot, $hail_total, $hail_style, $hail_skip, $hail_plain, @hail_code, @arg);
$Global::max_jobs_running = 0;
our $job = bless {}, 'HailJob';
sub hail_get {
  my $n = <STDIN>;
  exit 0 unless defined $n;
  chomp $n;
  my $text = '';
  while (length($text) < $n) {
    my $more = '';
    my $got = read(STDIN, $more, $n - length($text));
    exit 0 unless $got;
    $text .= $more;
  }
  return $text;
}
sub hail_put {
  for my $v (@_) {
    my $text = defined($v) ? "$v" : '';
    print length($text), "\n", $text;
  }
}
sub seq { return $hail_seq }
sub slot { return $hail_slot }
sub total_jobs { return $hail_total }
sub skip { $hail_skip = 1; return 1 }
sub uq { $hail_plain = 1; return 1 }
sub Q {
  my $text = join(' ', @_);
  return "''" if $text eq '';
  return $text if $text !~ m{[^-+./_0-9A-Za-z]};
  $text =~ s/'/'"'"'/g;
  return "'" . $text . "'";
}
sub pQ { my $text = shift; $text =~ s/([\\"\$\@])/\\$1/g; return $text }
sub hash { require B; return B::hash($_[0]) }
sub HailJob::seq { return $hail_seq }
sub HailJob::slot { return $hail_slot }
sub HailJob::total_jobs { return $hail_total }
hail_put('ready');
while (1) {
  my $what = hail_get();
  if ($what eq 'c') {
    my $text = hail_get();
    my $sub = eval "sub { $text\n}";
    my $error = $@;
    push @hail_code, $sub;
    hail_put($error);
    next;
  }
  my $number = hail_get();
  $hail_seq = hail_get();
  $hail_slot = hail_get();
  $hail_total = hail_get();
  $Global::max_jobs_running = hail_get();
  my $value = hail_get();
  my $count = hail_get();
  @arg = (undef);
  for my $i (1 .. $count) { push @arg, hail_get(); }
  ($hail_skip, $hail_plain) = ('', '');
  my $error = '';
  {
    local $_ = $value;
    eval { $hail_code[$number]->(); };
    $error = $@;
    $value = $_;
  }
  hail_put($error, $hail_skip, $hail_plain, $value);
}
`

// perlHelper is the perl that runs the expressions that hail does not run
// itself. It starts with the first of them.
type perlHelper struct {
	inv    *applet.Invocation
	ctx    context.Context
	cancel context.CancelFunc

	started bool
	in      *io.PipeWriter
	out     *bufio.Reader
	outEnd  *io.PipeReader
	task    *applet.Task
	// codes is the number of the expressions that perl holds.
	codes int
	// missing is the error of a computer without perl.
	missing error
}

// newPerlHelper returns a helper for inv. The caller calls stop at the end.
func newPerlHelper(ctx context.Context, inv *applet.Invocation) *perlHelper {
	h := &perlHelper{inv: inv}
	h.ctx, h.cancel = context.WithCancel(ctx)
	return h
}

// perlStart is how long perl can take to start.
const perlStart = 60 * time.Second

// start starts perl: the one of hail, or else the one of PATH.
func (h *perlHelper) start() error {
	if h.started {
		return h.missing
	}
	h.started = true
	if h.inv.Runner == nil {
		h.missing = errors.New("this build cannot run perl")
		return h.missing
	}
	var tries [][]string
	if self := h.inv.SelfOf("perl"); self != nil {
		tries = append(tries, self)
	}
	for _, argv := range append(tries, []string{"perl"}) {
		if h.try(argv) {
			return nil
		}
	}
	h.missing = errors.New("neither hail nor the computer has a perl that can run it")
	return h.missing
}

// try starts the perl argv, and reports whether it answers.
func (h *perlHelper) try(argv []string) bool {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	child := *h.inv
	child.Stdin, child.Stdout, child.Stderr = inR, outW, io.Discard
	ctx, cancel := context.WithCancel(h.ctx)
	argv = append(append([]string{}, argv...), "-e", perlScript)
	task := applet.Go(func() {
		_, err := h.inv.Runner.Run(ctx, &child, argv)
		if err == nil {
			err = io.EOF
		}
		_ = outW.CloseWithError(err)
		_ = inR.CloseWithError(err)
	})
	h.in, h.out, h.outEnd, h.task = inW, bufio.NewReader(outR), outR, task
	// A perl that hangs at its start does not hold parallel for ever.
	wctx, stop := context.WithCancel(ctx)
	watch := applet.Go(func() {
		if h.inv.Sleep(wctx, perlStart) == nil {
			_ = outR.CloseWithError(context.DeadlineExceeded)
		}
	})
	word, err := h.get()
	stop()
	_ = watch.Wait()
	if err == nil && word == "ready" {
		// The context of the helper ends this perl.
		context.AfterFunc(h.ctx, cancel)
		return true
	}
	cancel()
	_ = inW.Close()
	_ = outR.Close()
	_ = task.Wait()
	return false
}

// stop ends perl.
func (h *perlHelper) stop() {
	if h.started && h.missing == nil {
		_ = h.in.Close()
		_ = h.outEnd.Close()
	}
	h.cancel()
	if h.started && h.missing == nil {
		_ = h.task.Wait()
	}
}

// put writes texts to perl.
func (h *perlHelper) put(texts ...string) error {
	var b strings.Builder
	for _, t := range texts {
		b.WriteString(strconv.Itoa(len(t)))
		b.WriteByte('\n')
		b.WriteString(t)
	}
	_, err := io.WriteString(h.in, b.String())
	return err
}

// get reads a text from perl.
func (h *perlHelper) get() (string, error) {
	line, err := h.out.ReadSlice('\n')
	if err != nil {
		return "", err
	}
	n, err := strconv.Atoi(strings.TrimSuffix(string(line), "\n"))
	if err != nil || n < 0 || n > maxText {
		return "", errors.New("perl gave no answer")
	}
	b := make([]byte, n)
	_, err = io.ReadFull(h.out, b)
	return string(b), err
}

// compile returns the change that runs code in perl.
func (h *perlHelper) compile(code string) (change, error) {
	if h == nil {
		return nil, fmt.Errorf("the expression %q needs perl", code)
	}
	if err := h.start(); err != nil {
		return nil, fmt.Errorf("the expression %q needs perl: %w", code, err)
	}
	if err := h.put("c", code); err != nil {
		return nil, fmt.Errorf("giving the expression %q to perl: %w", code, err)
	}
	text, err := h.get()
	if err != nil {
		return nil, fmt.Errorf("giving the expression %q to perl: %w", code, err)
	}
	if text != "" {
		return nil, fmt.Errorf("perl does not read the expression %q: %s", code, strings.TrimSpace(text))
	}
	number := strconv.Itoa(h.codes)
	h.codes++
	usesTotal := strings.Contains(code, "total_jobs")
	return func(c *scope) error {
		total := 0
		if usesTotal {
			total = c.total()
		}
		req := []string{"e", number, strconv.Itoa(c.seq), strconv.Itoa(c.slot), strconv.Itoa(total), strconv.Itoa(c.maxJobs), c.cur.String(), strconv.Itoa(len(c.arg))}
		if err := h.put(append(req, c.arg...)...); err != nil {
			return fmt.Errorf("running the expression %q in perl: %w", code, err)
		}
		var answer [4]string
		for i := range answer {
			var err error
			if answer[i], err = h.get(); err != nil {
				return fmt.Errorf("running the expression %q in perl: %w", code, err)
			}
		}
		if answer[0] != "" {
			return fmt.Errorf("running the expression %q in perl: %s", code, strings.TrimSpace(answer[0]))
		}
		c.skip = c.skip || answer[1] != ""
		c.plain = c.plain || answer[2] != ""
		c.cur = str(answer[3])
		return nil
	}, nil
}
