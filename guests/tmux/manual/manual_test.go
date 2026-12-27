package manual

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// read returns the text of a file.
func read(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	// git can write CRLF on Windows.
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

// TestText holds the form of the manual, and the notice that its license asks
// for in each copy.
func TestText(t *testing.T) {
	t.Parallel()
	styled, err := Text()
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile("^(?:[ -~\n]|\x1b\\[[0-9]*m)+$").MatchString(styled) {
		t.Error("the text holds more than ASCII and escape sequences")
	}
	text := regexp.MustCompile("\x1b\\[[0-9]*m").ReplaceAllLiteralString(styled, "")
	for _, want := range []string{
		"\nNAME\n     tmux -- terminal multiplexer\n", "\nTMUX IN HAIL\n", "\nDESCRIPTION\n", "/etc/tmux.conf", "\nDIFFERENCES IN HAIL\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the text does not hold %q", want)
		}
	}
	_, license, _ := strings.Cut(text, "\nLICENSE\n")
	if license = strings.ReplaceAll("\n"+license, "\n     ", "\n"); !strings.HasPrefix(license, "\n"+read(t, "LICENSE")+"\n") {
		t.Errorf("the text does not end with the file LICENSE:\n%s", license)
	}
}

// TestSource fails when the port moved to another commit of tmux, or when a
// section of hail changed, and nobody made the text again.
func TestSource(t *testing.T) {
	t.Parallel()
	table := strings.TrimSpace(read(t, filepath.Join("..", "docs", "upstream", "upstreams.tsv")))
	want := "source\tversion\ntmux.1\t" + table[strings.LastIndexByte(table, '\t')+1:] + "\n"
	for _, name := range []string{"intro.mdoc", "differences.mdoc"} {
		want += fmt.Sprintf("%s\t%x\n", name, sha256.Sum256([]byte(read(t, name))))
	}
	if got := read(t, "source.tsv"); got != want {
		t.Errorf("source.tsv is\n%s\nwant\n%s\nRun go run ./guests/tmux/internal/cmd/manual in the root of the repository", got, want)
	}
}
