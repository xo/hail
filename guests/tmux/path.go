//go:build !tinygo && !js && !wasip1

package tmux

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/xo/hail/guests/tmux/internal/cerr"
)

// expandPaths splits a list of paths. A path starts with ~/ or with $NAME, or
// stands for itself. It drops one whose variable is not set, and one that is
// there already.
func (s *setup) expandPaths(list string) []string {
	var paths []string
	for p := range strings.SplitSeq(list, ":") {
		switch {
		case strings.HasPrefix(p, "~/"):
			if s.home == "" {
				continue
			}
			p = s.home + p[1:]
		case strings.HasPrefix(p, "$"):
			name, rest, slash := strings.Cut(p[1:], "/")
			e, ok := s.env.Find(name)
			if !ok {
				continue
			}
			if p = e.Value; slash {
				p += "/" + rest
			}
		}
		if !slices.Contains(paths, p) {
			paths = append(paths, p)
		}
	}
	return paths
}

// socketFor returns the path of the socket with a label, and makes its folder.
func (s *setup) socketFor(label string, hasLabel bool) (string, error) {
	if !hasLabel {
		label = "default"
	}
	base := ""
	for _, p := range s.socketDirs() {
		if p == "" {
			continue
		}
		if !filepath.IsAbs(p) {
			return "", fmt.Errorf("socket directory %s is not an absolute path", p)
		}
		if slices.Contains(strings.Split(filepath.ToSlash(p), "/"), "..") {
			return "", fmt.Errorf("socket directory %s contains ..", p) //nolint:revive,staticcheck // the text of tmux
		}
		resolved, err := filepath.EvalSymlinks(p)
		if err != nil {
			return "", fmt.Errorf("couldn't resolve socket directory %s (%s)", p, cerr.Text(err))
		}
		base = resolved
		break
	}
	if base == "" {
		return "", errors.New("no suitable socket path")
	}
	dir, err := s.privateDir(base)
	if err != nil {
		return "", err
	}
	return dir + string(filepath.Separator) + label, nil
}

// workingDir returns the directory of the program. It is $PWD when that names
// the same directory, so that a link keeps its name. It is empty when the
// directory is gone.
func (p *program) workingDir(pwd string) string {
	if p.dir == "" {
		return ""
	}
	here, err := os.Stat(p.dir)
	if err != nil {
		return ""
	}
	if pwd != "" && filepath.IsAbs(pwd) {
		if there, err := os.Stat(pwd); err == nil && os.SameFile(here, there) {
			return pwd
		}
	}
	return p.dir
}
