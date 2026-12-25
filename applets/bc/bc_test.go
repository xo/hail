package bc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/big"
	"math/rand/v2"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of bc and compares the answers with GNU bc.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Bc)
}

// runBc runs bc with the arguments args on the program prog.
func runBc(ctx context.Context, prog io.Reader, args ...string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Applet: "bc", Args: append([]string{"bc"}, args...),
		Stdin: prog, Stdout: &stdout, Stderr: &stderr,
	}
	res := Bc.Run(ctx, inv)
	return stdout.String(), stderr.String(), res.Status
}

// TestAnswers checks the answers that differ from those of GNU bc, or that
// GNU bc gives only after a long time. "bc" in docs/APPLETS.md lists them.
func TestAnswers(t *testing.T) {
	t.Parallel()
	const at = "Runtime error (func="
	tests := []struct {
		name, prog, stdout, stderr string
		args                       []string
	}{
		{name: "the end of the input in read", prog: "x=read()\n", stderr: at + "(main), adr=2): end of input in read()\n"},
		{name: "a comment without an end", prog: "1\n/* 2\n3\n", stdout: "1\n", stderr: "(standard_in) 4: EOF encountered in a comment.\n"},
		{name: "the wrong kind of an argument", prog: "define f(a[]){return(1)}\nf(1)\ndefine g(a){return(1)}\ng(b[]);2\n3\n", stdout: "3\n",
			stderr: at + "(main), adr=4): Parameter type mismatch, parameter a.\n" + at + "(main), adr=6): Parameter type mismatch, parameter a.\n"},
		{name: "the wrong kind for the library", prog: "e(b[])\n", args: []string{"-l"}, stderr: at + "(main), adr=6): Parameter type mismatch, parameter x.\n"},
		{name: "a recursion without an end", prog: "define f(x){return(f(x+1))}\nf(1)\n5\n", stdout: "5\n", stderr: at + "f, adr=8): function calls nested too deeply\n"},
		{name: "a power that is too large", prog: "9^9^9^9\n9^999999999\n5\n", stdout: "5\n",
			stderr: at + "(main), adr=14): number too large\n" + at + "(main), adr=15): number too large\n"},
		{name: "a power that is nothing at the scale", prog: "9^-999999999;.5^999999999;scale=3;7^-9999999999\n", stdout: "0\n0\n0\n"},
		{name: "a scale that is too large", prog: "scale=2147483647\n1/3\nsqrt(2)\n5\n", stdout: "5\n",
			stderr: at + "(main), adr=5): number too large\n" + at + "(main), adr=5): number too large\n"},
		{name: "an exponential that is too large", prog: "e(99999999999)\ne(-99999999999);e(10^400)\n", args: []string{"-l"}, stdout: "0\n",
			stderr: at + "(main), adr=15): number too large\n" + at + "(main), adr=31): number too large\n"},
		{name: "a scale between 0 and 1", prog: "scale=.9;scale;a[.5]=2;a[0];ibase=.5;obase=.5;obase=A;ibase\n", stdout: "0\n2\n2\n",
			stderr: "Runtime warning (func=(main), adr=30): ibase too small, set to 2\nRuntime warning (func=(main), adr=37): obase too small, set to 2\n"},
		{name: "a sine of a large number", prog: "scale=5;s(1000000);scale=20;c(100000000000)\n", args: []string{"-l"}, stdout: "-.34999\n.37084779216471115901\n"},
		{name: "a negative power that is nothing", prog: "x=(-.25)^5;x;x==0;x<0\n", stdout: "0\n1\n0\n"},
		{name: "warranty", prog: "warranty\n", stdout: "\nThis bc is an applet of hail, which is under the MIT license.\nIt comes with no warranty of any kind.\n\n"},
		{name: "many brackets", prog: strings.Repeat("(", 100000) + "1" + strings.Repeat(")", 100000) + "\n" + strings.Repeat("{", 100000) + "2" + strings.Repeat("}", 100000) + "\n", stdout: "1\n2\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			stdout, stderr, status := runBc(t.Context(), strings.NewReader(tt.prog), tt.args...)
			if stdout != tt.stdout || stderr != tt.stderr || status != 0 {
				t.Errorf("stdout %q, stderr %q, status %d\nwant   %q, stderr %q, status 0", stdout, stderr, status, tt.stdout, tt.stderr)
			}
		})
	}
}

// TestStop checks that a stop ends a long loop and each long operation.
func TestStop(t *testing.T) {
	t.Parallel()
	for _, prog := range []string{
		"while(1)x+=1\n",
		"2^10000000\n",
		"x=7^20000000;x%123^77777\n",
		"x=3^30000000;y=x/7^11111111\n",
		"scale=10000000;x=sqrt(2)\n",
		"scale=3000000;x=a(1)\n",
		"scale=3000000;x=e(1);l(2)\n",
		"scale=1000000;s(1)+c(1)+j(1,1)\n",
		"define f(x){if(x>99)return(0);return(f(x+1)+f(x+1))}\nf(1)\n",
		"obase=7;x=3^20000000;x\n",
		"for(;;)print 1\n",
	} {
		t.Run(prog, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
			defer cancel()
			start := time.Now()
			inv := &applet.Invocation{Applet: "bc", Args: []string{"bc", "-l"}, Stdin: strings.NewReader(prog + "99\n"), Stdout: io.Discard, Stderr: io.Discard}
			res := Bc.Run(ctx, inv)
			if res.Status != 1 {
				t.Errorf("the status is %d, want 1", res.Status)
			}
			if d := time.Since(start); d > 5*time.Second {
				t.Errorf("bc went on for %v after the stop", d)
			}
		})
	}
}

// stopAfter is a context that ends after the given number of questions for its
// error.
type stopAfter struct {
	context.Context
	left atomic.Int64
}

// Err returns nil until the questions are used up.
func (c *stopAfter) Err() error {
	if c.left.Add(-1) < 0 {
		return context.Canceled
	}
	return nil
}

// TestStopAnywhere checks that bc ends without a panic when the stop comes
// between any two steps of a long operation. After a stop, an operation gives
// a result that is not complete, and such a result can be a divisor of 0.
func TestStopAnywhere(t *testing.T) {
	t.Parallel()
	for _, prog := range []string{
		"2^3000000\n",
		"obase=7;3^1000000\n",
		"obase=100;3^1000000\n",
		"ibase=7;.123456\n",
		"x=7^900000;x%123^7777\n",
		"scale=400000;x=sqrt(2)\n",
		"scale=9;2^3000000/3^700000\n",
		"scale=300;x=a(.7)+e(1.5)+l(2)+s(1)+c(1)+j(1,1)\n",
		"scale=300;x=l(.0001)+a(9)+e(-20)+s(40)+j(3,20)\n",
	} {
		t.Run(prog, func(t *testing.T) {
			t.Parallel()
			// The steps between two stops grow, so that the runs stay few.
			for n := int64(1); n < 4000; n += 1 + n/12 {
				ctx := &stopAfter{Context: t.Context()}
				ctx.left.Store(n)
				inv := &applet.Invocation{Applet: "bc", Args: []string{"bc", "-l"}, Stdin: strings.NewReader(prog), Stdout: io.Discard, Stderr: io.Discard}
				Bc.Run(ctx, inv)
				if ctx.left.Load() >= 0 {
					break
				}
			}
		})
	}
}

// TestLines checks that bc answers each line before it reads the next one,
// as on a terminal, and that read() takes its number from there.
func TestLines(t *testing.T) {
	t.Parallel()
	in, stdin := io.Pipe()
	stdout, out := io.Pipe()
	inv := &applet.Invocation{Applet: "bc", Args: []string{"bc", "-q"}, Stdin: in, Stdout: out, Stderr: io.Discard}
	done := make(chan int, 1)
	go func() {
		res := Bc.Run(t.Context(), inv)
		_ = out.Close()
		done <- res.Status
	}()
	buf := make([]byte, 100)
	for _, step := range [][2]string{{"1+1\n", "2\n"}, {"x=5;x*2\n", "10\n"}, {"read()*3\n", ""}, {"7\n", "21\n"}, {"x\n", "5\n"}} {
		if _, err := io.WriteString(stdin, step[0]); err != nil {
			t.Fatal(err)
		}
		if step[1] == "" {
			continue
		}
		n, err := io.ReadFull(stdout, buf[:len(step[1])])
		if err != nil || string(buf[:n]) != step[1] {
			t.Fatalf("after %q bc wrote %q, %v, want %q", step[0], buf[:n], err, step[1])
		}
	}
	_ = stdin.Close()
	if status := <-done; status != 0 {
		t.Errorf("the status is %d, want 0", status)
	}
}

// TestVersion checks the lines that -i and -v print first.
func TestVersion(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"-v"}, {"-i"}, {"--interactive"}} {
		stdout, _, status := runBc(t.Context(), strings.NewReader(""), args...)
		if line, _, _ := strings.Cut(stdout, "\n"); !strings.HasSuffix(line, "bc") || status != 0 {
			t.Errorf("bc %v printed %q, status %d", args, line, status)
		}
	}
	if stdout, _, _ := runBc(t.Context(), strings.NewReader("1\n"), "-iq"); stdout != "1\n" {
		t.Errorf("bc -iq printed %q", stdout)
	}
}

// broken is a writer that fails.
type broken struct{}

var errBroken = errors.New("no space left on device")

func (broken) Write([]byte) (int, error) { return 0, errBroken }

// TestWriteError checks that bc ends when it cannot write.
func TestWriteError(t *testing.T) {
	t.Parallel()
	var stderr bytes.Buffer
	inv := &applet.Invocation{Applet: "bc", Args: []string{"bc"}, Stdin: strings.NewReader("while(1)1\n"), Stdout: broken{}, Stderr: &stderr}
	if res := Bc.Run(t.Context(), inv); res.Status != 1 || !strings.Contains(stderr.String(), "No space left") {
		t.Errorf("status %d, stderr %q", res.Status, stderr.String())
	}
}

// TestRandom checks that random() gives numbers that differ.
func TestRandom(t *testing.T) {
	t.Parallel()
	stdout, stderr, _ := runBc(t.Context(), strings.NewReader("random();random();random()\n"))
	l := strings.Fields(stdout)
	if len(l) != 3 || l[0] == l[1] && l[1] == l[2] || stderr != "" {
		t.Errorf("random() gave %q, stderr %q", stdout, stderr)
	}
}

// TestBig compares the operations on long numbers, which bc splits into
// parts, with those of math/big.
func TestBig(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(1, 2))
	random := func(bits int) *big.Int {
		b := make([]byte, bits/8+1)
		for i := range b {
			b[i] = byte(r.Uint32())
		}
		return new(big.Int).SetBytes(b)
	}
	a := &arith{stop: func() bool { return false }}
	for _, size := range [][2]int{{100, 50}, {splitBits + 9, 70}, {3 * splitBits, splitBits + 1}, {5*splitBits + 77, 2*splitBits + 5}, {4 * splitBits, 4*splitBits - 3}, {3 * splitBits, 5 * splitBits}} {
		x, y := random(size[0]), random(size[1])
		if got := a.mulBig(x, y); got.Cmp(new(big.Int).Mul(x, y)) != 0 {
			t.Errorf("%v: the product is wrong", size)
		}
		q, m := a.quoRemBig(x, y)
		if wantQ, wantM := new(big.Int).QuoRem(x, y, new(big.Int)); q.Cmp(wantQ) != 0 || m.Cmp(wantM) != 0 {
			t.Errorf("%v: the quotient is wrong", size)
		}
		square := new(big.Int).Mul(y, y)
		for _, z := range []*big.Int{x, square, new(big.Int).Sub(square, one), new(big.Int).Add(square, one)} {
			s := a.rootBig(z)
			next := new(big.Int).Add(s, one)
			if s.Mul(s, s).Cmp(z) > 0 || next.Mul(next, next).Cmp(z) <= 0 {
				t.Errorf("%v: the root of a number of %d bits is wrong", size, z.BitLen())
			}
		}
	}
}

// TestText checks that a long number in each base has the digits of
// math/big, and that bc reads them back.
func TestText(t *testing.T) {
	t.Parallel()
	n := new(big.Int).Exp(big.NewInt(7), big.NewInt(60000), nil)
	a := &arith{stop: func() bool { return false }}
	for _, base := range []int{2, 7, 10, 16} {
		b, err := a.format(nil, bigNum(n, 0), base)
		if want := strings.ToUpper(n.Text(base)); err != nil || string(b) != want {
			t.Fatalf("base %d: the digits are wrong: %v", base, err)
		}
		if got, err := a.parse(string(b), base); err != nil || got.big.Cmp(n) != 0 {
			t.Fatalf("base %d: bc does not read its digits back: %v", base, err)
		}
	}
}

// TestSmall checks that numbers near the limits of 64 bits, which bc does
// not give to math/big, have the results of math/big.
func TestSmall(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(3, 4))
	a := &arith{stop: func() bool { return false }}
	random := func() num {
		n := num{small: int64(r.Uint64()>>(2+r.IntN(62))) % maxSmall, scale: r.IntN(22)}
		if r.IntN(2) == 0 {
			n.small = -n.small
		}
		return n
	}
	// wide gives the same number to the operations of math/big.
	wide := func(n num) num { return num{big: big.NewInt(n.small), scale: n.scale} }
	for range 20000 {
		x, y, scale := random(), random(), r.IntN(30)
		for i, f := range []func(x, y num) (num, error){
			a.add,
			func(x, y num) (num, error) { return a.mul(x, y, scale) },
			func(x, y num) (num, error) { return a.div(x, y, scale) },
			func(x, y num) (num, error) { return a.mod(x, y, scale) },
			func(x, y num) (num, error) { c, err := a.cmp(x, y); return num{small: int64(c)}, err },
		} {
			got, err := f(x, y)
			want, wantErr := f(wide(x), wide(y))
			if !errors.Is(err, wantErr) || err == nil && (got.value().Cmp(want.value()) != 0 || got.scale != want.scale) {
				t.Fatalf("operation %d on %v and %v at scale %d gives %v, %v, want %v, %v", i, x, y, scale, got, err, want, wantErr)
			}
		}
	}
}

// FuzzRun runs a program under a short time limit. bc must end soon after
// it, with a status that it can give.
func FuzzRun(f *testing.F) {
	for _, s := range []string{
		"1+2*3^4%5/6\n", "define f(x[],*y[]){auto a,b[];return(x[0]++)}\nf(a[],b[])\n", "if(1){2;break}else 3\n", "for(;;)while(i++<3)continue\n",
		"ibase=16;obase=99;scale=30;FF.8/7\n", "print \"a\\n\",1;x=read()\n12\n", "e(1)+l(2)+s(3)+c(4)+a(5)+j(6,7)\n", "a[1]=--b[2];last;.\n/*\n*/#\n", "define void f(){limits;warranty}\nf();quit",
	} {
		f.Add(s, uint8(0))
		f.Add(s, uint8(7))
	}
	flags := []string{"-l", "-w", "-s", "-q", "-i"}
	f.Fuzz(func(t *testing.T, prog string, mask uint8) {
		var args []string
		for i, s := range flags {
			if mask>>i&1 != 0 {
				args = append(args, s)
			}
		}
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		defer cancel()
		inv := &applet.Invocation{Applet: "bc", Args: append([]string{"bc"}, args...), Stdin: strings.NewReader(prog), Stdout: io.Discard, Stderr: io.Discard}
		start := time.Now()
		res := Bc.Run(ctx, inv)
		if d := time.Since(start); d > 5*time.Second {
			t.Errorf("bc went on for %v", d)
		}
		if res.Status != 0 && ctx.Err() == nil {
			t.Errorf("the status is %d", res.Status)
		}
	})
}

// BenchmarkRun measures programs of each kind.
func BenchmarkRun(b *testing.B) {
	for _, p := range [][2]string{
		{"pi", "scale=2000;x=4*a(1)\n"},
		{"loop", "for(i=0;i<1000000;i++)x+=i\n"},
		{"quotients", "for(i=1;i<100000;i++)x+=1/i\n"},
		{"calls", "define f(x){if(x<2)return x;return f(x-1)+f(x-2)}\nx=f(22)\n"},
	} {
		b.Run(p[0], func(b *testing.B) {
			for b.Loop() {
				if _, stderr, _ := runBc(b.Context(), strings.NewReader(p[1]), "-l"); stderr != "" {
					b.Fatal(fmt.Errorf("bc: %s", stderr))
				}
			}
		})
	}
}
