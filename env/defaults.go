package env

import (
	_ "embed"
	"slices"
)

// defaultConfig is the config.yaml that an interactive hail writes when its
// configuration directory does not exist (W143). Each key is commented out,
// and shows its default.
//
//go:embed defaults/config.yaml
var defaultConfig []byte

// DefaultConfig returns the config.yaml that an interactive hail writes
// when its configuration directory does not exist.
func DefaultConfig() []byte {
	return slices.Clone(defaultConfig)
}
