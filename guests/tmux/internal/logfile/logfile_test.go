package logfile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLog(t *testing.T) {
	t.Parallel()
	var none *Log
	none.Open("x")
	none.Printf("nothing")
	none.Close()
	dir := t.TempDir()
	l := New(0, dir)
	l.Open("server")
	l.Printf("nothing")
	l.Toggle("server")
	l.Printf("a\nb\x1b%d", 7)
	l.Toggle("server")
	l.Printf("nothing")
	files, err := filepath.Glob(filepath.Join(dir, "tmux-server-*.log"))
	if err != nil || len(files) != 1 {
		t.Fatalf("expected one file, got: %q, %v", files, err)
	}
	b, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 3 || !strings.HasSuffix(lines[1], ` a\nb\0337`) {
		t.Errorf("expected three lines, got: %q", lines)
	}
}
