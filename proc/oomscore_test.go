//go:build unix && (!tinygo || linux)

package proc

import (
	"errors"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// TestOOMScore starts a program with an adjustment of its OOM score. Only Linux has
// one, and another system refuses it and starts no program.
func TestOOMScore(t *testing.T) {
	start := func(n int, w *os.File) (*Process, error) {
		attr := starterAttr(t, w)
		attr.Settings.SetOOMScore, attr.Settings.OOMScore = true, n
		return Start(sh, []string{"sh", "-c", "read n </proc/self/oom_score_adj; echo $n"}, attr)
	}
	r, w := pipe(t)
	if runtime.GOOS != "linux" {
		if p, err := start(5, w); !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("Start = %v, %v, want an error that wraps ErrUnsupported", p, err)
		}
		noChildren(t)
		return
	}
	data, err := os.ReadFile("/proc/self/oom_score_adj")
	if err != nil {
		t.Skip(err)
	}
	now, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	next := min(now+3, 1000)
	p, err := start(next, w)
	if err != nil {
		t.Fatal(err)
	}
	if st, err := p.Wait(); err != nil || !st.Exited() || st.Code != 0 {
		t.Errorf("Wait = %v, %v", st, err)
	}
	if got := strings.TrimSpace(read(t, r, w)); got != strconv.Itoa(next) {
		t.Errorf("the adjustment is %q, want %d", got, next)
	}
	_, w = pipe(t)
	p, err = start(1001, w)
	var ae *AttrError
	if !errors.As(err, &ae) || ae.Setting != SettingOOMScore || !errors.Is(err, syscall.EINVAL) {
		t.Errorf("Start = %v, %v, want an error of the OOM score that wraps EINVAL", p, err)
	}
	noChildren(t)
}
