package server

import (
	"testing"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/key"
)

func TestFindFilter(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		flags, want string
	}{
		{"", "#{||:#{C:x},#{||:#{m:*x*,#{window_name}},#{m:*x*,#{pane_title}}}}"},
		{"CNT", "#{||:#{C:x},#{||:#{m:*x*,#{window_name}},#{m:*x*,#{pane_title}}}}"},
		{"CN", "#{||:#{C:x},#{m:*x*,#{window_name}}}"},
		{"CTi", "#{||:#{C/i:x},#{m/i:*x*,#{pane_title}}}"},
		{"NTr", "#{||:#{m/r:x,#{window_name}},#{m/r:x,#{pane_title}}}"},
		{"Cri", "#{C/ri:x}"},
		{"N", "#{m:*x*,#{window_name}}"},
		{"Tr", "#{m/r:x,#{pane_title}}"},
	} {
		argv := []string{"find-window"}
		if tt.flags != "" {
			argv = append(argv, "-"+tt.flags)
		}
		args, err := cmdlang.ParseArgs(&cmdlang.ArgSpec{Flags: "CiNrt:TZ", Min: 1, Max: 1}, cmdlang.StringValues(append(argv, "x")))
		if err != nil {
			t.Fatal(err)
		}
		if got := findFilter(args); got != tt.want {
			t.Errorf("findFilter with -%s = %q, want %q", tt.flags, got, tt.want)
		}
	}
}

func TestDragSpan(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		start, end int
		border     bool
		at, size   int
	}{
		{5, 14, false, 5, 10},
		{5, 14, true, 6, 8},
		{14, 5, false, 5, 10},
		{14, 5, true, 6, 8},
		{5, 5, false, 5, 1},
		{5, 5, true, 6, 1},
		{5, 6, true, 6, 1},
		{5, 7, true, 6, 1},
	} {
		if at, size := dragSpan(tt.start, tt.end, tt.border); at != tt.at || size != tt.size {
			t.Errorf("dragSpan(%d, %d, %v) = %d, %d, want %d, %d", tt.start, tt.end, tt.border, at, size, tt.at, tt.size)
		}
	}
}

func TestWindowPoint(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name string
		m    key.MouseEvent
		x, y int
	}{
		{"no status", key.MouseEvent{X: 3, Y: 4, StatusAt: -1, SideAt: -1}, 3, 4},
		{"offset", key.MouseEvent{X: 3, Y: 4, OffsetX: 10, OffsetY: 20, StatusAt: -1, SideAt: -1}, 13, 24},
		{"status above", key.MouseEvent{X: 3, Y: 4, StatusLines: 2, SideAt: -1}, 3, 2},
		{"on the status above", key.MouseEvent{X: 3, Y: 1, StatusLines: 2, SideAt: -1}, 3, 1},
		{"on the status below", key.MouseEvent{X: 3, Y: 23, StatusAt: 23, StatusLines: 1, SideAt: -1}, 3, 22},
		{"side on the left", key.MouseEvent{X: 30, Y: 4, StatusAt: -1, SideWidth: 20}, 10, 4},
		{"on the side on the right", key.MouseEvent{X: 75, Y: 4, StatusAt: -1, SideAt: 60, SideWidth: 20}, 59, 4},
	} {
		tt.m.LastX, tt.m.LastY = tt.m.X+1, tt.m.Y
		if x, y := windowPoint(&tt.m, false); x != tt.x || y != tt.y {
			t.Errorf("%s: windowPoint = %d, %d, want %d, %d", tt.name, x, y, tt.x, tt.y)
		}
	}
	m := key.MouseEvent{X: 1, Y: 2, LastX: 8, LastY: 9, StatusAt: -1, SideAt: -1}
	if x, y := windowPoint(&m, true); x != 8 || y != 9 {
		t.Errorf("the last point is %d, %d, want 8, 9", x, y)
	}
}
