package locale

import (
	"testing"

	"github.com/xo/hail/applet"
)

func TestHard(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		env  []string
		want bool
	}{
		{nil, false},
		{[]string{"LANG=C"}, false},
		{[]string{"LANG=POSIX"}, false},
		{[]string{"LANG=en_US.UTF-8", "LC_ALL=C"}, false},
		{[]string{"LC_ALL=C.UTF-8"}, true},
		{[]string{"LC_TIME=en_US.UTF-8"}, true},
		{[]string{"LC_CTYPE=en_US.UTF-8"}, false},
	} {
		inv := &applet.Invocation{Env: applet.Environ(test.env)}
		if got := Hard(inv, applet.LCTime); got != test.want {
			t.Errorf("Hard with %q: %v, want %v", test.env, got, test.want)
		}
	}
}
