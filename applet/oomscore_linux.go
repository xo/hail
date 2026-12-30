//go:build linux && !wasip2

package applet

import (
	"os"
	"strconv"
	"strings"
)

// systemOOMScores is the part OOMScores of the system.
type systemOOMScores struct{}

// hostOOMScores returns the part OOMScores of the system.
func hostOOMScores() OOMScores { return systemOOMScores{} }

// oomFile returns the path of the file name of the process pid.
func oomFile(pid int, name string) string {
	if pid == 0 {
		return "/proc/self/" + name
	}
	return "/proc/" + strconv.Itoa(pid) + "/" + name
}

// OOMScore reads the files oom_score and oom_score_adj.
func (systemOOMScores) OOMScore(pid int) (score, adjust int, err error) {
	for _, f := range []struct {
		name string
		n    *int
	}{{"oom_score", &score}, {"oom_score_adj", &adjust}} {
		buf, err := os.ReadFile(oomFile(pid, f.name))
		if err != nil {
			return 0, 0, err
		}
		if *f.n, err = strconv.Atoi(strings.TrimSpace(string(buf))); err != nil {
			return 0, 0, err
		}
	}
	return score, adjust, nil
}

// SetOOMAdjust writes the file oom_score_adj.
func (systemOOMScores) SetOOMAdjust(pid, adjust int) error {
	return os.WriteFile(oomFile(pid, "oom_score_adj"), []byte(strconv.Itoa(adjust)), 0)
}
