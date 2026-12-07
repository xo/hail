//go:build linux

package proc

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

// statField is a script that prints the field N, from 1, of the file stat
// of the shell in /proc.
const statField = `set -- $(sed 's/.*) //' /proc/$$/stat); eval echo \${$((N-2))}`

// shellNice is a script that prints the niceness of the shell.
var shellNice = strings.ReplaceAll(statField, "N", "19")

// niceness returns the niceness of the process.
func niceness(t *testing.T) int {
	t.Helper()
	b, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		t.Skip(err)
	}
	s := string(b)
	f := strings.Fields(s[strings.LastIndexByte(s, ')')+2:])
	n, err := strconv.Atoi(f[16])
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// TestSettings runs a shell with each setting, through the starter and
// through Exec, and reads the attribute back in the shell.
func TestSettings(t *testing.T) {
	nice := niceness(t)
	cases := []struct {
		name     string
		settings Settings
		script   string
		want     string
	}{
		{"nice", Settings{Nice: 3}, shellNice, strconv.Itoa(min(nice+3, 19))},
		{"personality", Settings{SetPersonality: true, Personality: 0x0040000}, "cat /proc/self/personality", "00040000"},
		{"cpus", Settings{CPUs: []uint64{1}}, "grep Cpus_allowed_list /proc/self/status", "Cpus_allowed_list:\t0"},
		{"sched", Settings{Sched: &Sched{Policy: 3}}, strings.ReplaceAll(statField, "N", "41"), "3"},
		{"search", Settings{Search: true}, "echo found", "found"},
		{"nnp", Settings{Privs: &Privs{NoNewPrivs: true}}, "grep NoNewPrivs /proc/self/status", "NoNewPrivs:\t1"},
		{"inheritable", Settings{Privs: &Privs{SetInheritable: true}}, "grep CapInh /proc/self/status", "CapInh:\t0000000000000000"},
		{"ambient", Settings{Privs: &Privs{SetAmbient: true, Ambient: 1}}, "grep CapAmb /proc/self/status", "CapAmb:\t0000000000000000"},
		{"ptracer", Settings{Privs: &Privs{SetPtracer: true, Ptracer: -1, SetPdeathsig: true, Pdeathsig: 1}}, "echo set", "set"},
		{"keep ids", Settings{Privs: &Privs{SetRESUID: true, RUID: -1, EUID: -1, SetRESGID: true, RGID: -1, EGID: -1}}, "echo kept", "kept"},
	}
	for _, c := range cases {
		path := sh
		if c.settings.Search {
			path = "sh"
		}
		t.Run(c.name+"/starter", func(t *testing.T) {
			r, w := pipe(t)
			attr := starterAttr(t, w)
			attr.Env = []string{"PATH=/usr/bin:/bin"}
			attr.Settings = c.settings
			run(t, path, []string{"sh", "-c", c.script}, attr)
			if got := strings.TrimSpace(read(t, r, w)); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
		t.Run(c.name+"/exec", func(t *testing.T) {
			args := append([]string{helperArg, "exec"}, c.settings.args()...)
			args = append(args, "--", path, "sh", "-c", c.script)
			cmd := exec.Command(self(t), args...)
			cmd.Env = []string{"PATH=/usr/bin:/bin"}
			out, err := cmd.CombinedOutput()
			if got := strings.TrimSpace(string(out)); err != nil || got != c.want {
				t.Errorf("got %q, %v, want %q", got, err, c.want)
			}
		})
	}
}

// TestSettingsFail expects the error of a setting that the system
// refuses to a user that is not root, through the starter and through
// Exec.
func TestSettingsFail(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can take every setting")
	}
	cases := []struct {
		settings Settings
		setting  Setting
	}{
		{Settings{Root: "/"}, SettingRoot},
		{Settings{Nice: -40}, SettingNice},
		{Settings{Sched: &Sched{Policy: 1, Priority: 10}}, SettingSched},
		{Settings{SetUID: true, UID: 0}, SettingUID},
		{Settings{Privs: &Privs{SetRESUID: true, RUID: 0, EUID: -1}}, SettingRESUID},
		{Settings{Privs: &Privs{SetRESGID: true, RGID: 0, EGID: 0}}, SettingRESGID},
		{Settings{Privs: &Privs{SetGroups: true, Groups: []int{}}}, SettingGroups},
		{Settings{Privs: &Privs{SetSecurebits: true, Securebits: 1}}, SettingSecurebits},
		{Settings{Privs: &Privs{SetBounding: true}}, SettingBounding},
		{Settings{Privs: &Privs{SetInheritable: true, Inheritable: 1}}, SettingInheritable},
		{Settings{Privs: &Privs{SetPtracer: true, Ptracer: 1 << 30}}, SettingPtracer},
	}
	for _, c := range cases {
		t.Run(string(c.setting), func(t *testing.T) {
			if c.setting == SettingNice && niceness(t) == -20 {
				t.Skip("the niceness is already the lowest")
			}
			attr := &Attr{Starter: self(t), Settings: c.settings}
			_, err := Start(sh, []string{"sh", "-c", "true"}, attr)
			var ae *AttrError
			if !errors.As(err, &ae) || ae.Setting != c.setting || ae.Pid == 0 {
				t.Errorf("Start = %v, want an AttrError of %s", err, c.setting)
			}
			noChildren(t)
			args := append([]string{helperArg, "exec"}, c.settings.args()...)
			args = append(args, "--", sh, "sh", "-c", "echo ran")
			out, _ := exec.Command(self(t), args...).CombinedOutput()
			if !strings.HasPrefix(string(out), "setting "+string(c.setting)+": ") {
				t.Errorf("Exec gave %q", out)
			}
		})
	}
}
