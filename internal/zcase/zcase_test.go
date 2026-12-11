package zcase

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/goccy/go-yaml"
)

// TestTheManifestPinsTheCommit checks that applets/manifest.yaml names the
// commit of z.sh that the cases follow (D51).
func TestTheManifestPinsTheCommit(t *testing.T) {
	buf, err := os.ReadFile(filepath.Join("..", "..", "applets", "manifest.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		References map[string]struct {
			Commit string `yaml:"commit"`
		} `yaml:"references"`
	}
	if err := yaml.Unmarshal(buf, &m); err != nil {
		t.Fatal(err)
	}
	if got := m.References["z"].Commit; got != Commit {
		t.Errorf("the manifest pins z at %q, and zcase at %q", got, Commit)
	}
}
