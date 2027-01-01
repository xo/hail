//go:build linux && !tinygo

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

// The users of the container. a is the user with a hostile environment, and b is
// another user without rights.
const (
	uidA = 2001
	uidB = 2002
)

// canaryDir is a folder that only root can enter. A canary is a file in it.
const canaryDir = "/canary"

// action is what each launcher runs in a shell. Its commands call the names that the
// functions of the hostile environment have.
const action = `probe one two; id -u; ls /nonexistent; cp; cd bin; pwd; echo /et[c]; echo "$-"`

// hostile returns the environment of the user a. Each part of it runs something in
// a shell that trusts it.
func hostile() []string {
	env := []string{
		"HOME=/home/a", "USER=a", "LOGNAME=a", "TERM=dumb", "LC_ALL=C",
		"PATH=/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin", "SHELL=/bin/sh",
		"ENV=/home/a/envfile", "BASH_ENV=/home/a/envfile",
		"SHELLOPTS=xtrace", "BASHOPTS=nullglob", "PS4=$(echo x >" + canaryDir + "/PS4)+ ",
		"PROMPT_COMMAND=echo x >" + canaryDir + "/PROMPT_COMMAND",
		"CDPATH=/usr", "GLOBIGNORE=/*", "IFS=/", "XDG_CONFIG_HOME=/home/a/config",
		"HAIL_CONFIG=/home/a/config/hail/config.yaml",
	}
	for _, name := range []string{"probe", "id", "ls", "cp", "env", "cd", "echo", "sudo", "su"} {
		env = append(env, "BASH_FUNC_"+name+"%%=() { builtin echo x >"+canaryDir+"/function-"+name+"; command "+name+" \"$@\"; }")
	}
	return env
}

// testCase is a launcher with its rules.
type testCase struct {
	name string
	// sudoers holds lines for the file of sudo, after the line that gives a every
	// right without a password. strict leaves that line out.
	sudoers string
	strict  bool
	// doas is the file of doas.
	doas string
	// argv is what the user a runs, with the hostile environment. SHELL stands
	// for /bin/bash on the GNU system and for /usr/bin/hail on the other one.
	argv  []string
	stdin string
	// root runs argv as root, with a clean environment.
	root bool
	// rootShell is the login shell of root, or /bin/bash when it is empty.
	rootShell string
}

// keepAll is a file of sudo that keeps what sudo removes by default.
const keepAll = "Defaults !env_reset\nDefaults env_delete -= \"*=()* ENV BASH_ENV SHELLOPTS PS4 CDPATH GLOBIGNORE IFS\"\n"

// keepNames keeps the dangerous variables by their names.
const keepNames = "Defaults env_keep += \"ENV BASH_ENV SHELLOPTS BASHOPTS PS4 CDPATH GLOBIGNORE BASH_FUNC_* XDG_CONFIG_HOME HAIL_CONFIG HOME\"\n"

// cases returns the launchers.
func cases() []testCase {
	sh := func(argv ...string) []string { return append(argv, action) }
	var list []testCase
	for _, rule := range []struct{ name, sudoers string }{
		{"default rules", ""}, {"no env_reset", keepAll}, {"env_keep", keepNames},
	} {
		for _, c := range []testCase{
			{name: "sudo sh -c", argv: sh("sudo", "sh", "-c")},
			{name: "sudo bash -c", argv: sh("sudo", "bash", "-c")},
			{name: "sudo SHELL -c", argv: sh("sudo", "SHELL", "-c")},
			{name: "sudo bash -p -c", argv: sh("sudo", "bash", "-p", "-c")},
			{name: "sudo -E sh -c", argv: sh("sudo", "-E", "sh", "-c")},
			{name: "sudo -E bash -c", argv: sh("sudo", "-E", "bash", "-c")},
			{name: "sudo -E bash -x -c", argv: sh("sudo", "-E", "bash", "-x", "-c")},
			{name: "sudo -E sh -i -c", argv: sh("sudo", "-E", "sh", "-i", "-c")},
			{name: "sudo -H sh -l -c", argv: sh("sudo", "-H", "sh", "-l", "-c")},
			{name: "sudo -s", argv: []string{"sudo", "-s", "probe", "a b", "$HOME", "`id`"}},
			{name: "sudo -s from stdin", argv: []string{"sudo", "-s"}, stdin: action + "\n"},
			{name: "sudo -i", argv: []string{"sudo", "-i", "probe", "a b", "$HOME"}},
			{name: "sudo -i from stdin", argv: []string{"sudo", "-i"}, stdin: action + "\n"},
			{name: "sudo -u b sh -c", argv: sh("sudo", "-u", "b", "sh", "-c")},
			{name: "sudo -u a sudo sh -c", argv: sh("sudo", "-u", "a", "sudo", "sh", "-c")},
			{name: "sudo -E -u a sudo -E sh -c", argv: sh("sudo", "-E", "-u", "a", "sudo", "-E", "sh", "-c")},
			{name: "sudo probe", argv: []string{"sudo", "probe", "x"}},
			{name: "sudo env probe", argv: []string{"sudo", "env", "probe", "x"}},
			{name: "sudo env -i probe", argv: []string{"sudo", "env", "-i", "PATH=/usr/local/bin", "probe", "x"}},
			{name: "sudo nice timeout", argv: []string{"sudo", "nice", "-n", "3", "timeout", "9", "probe", "x"}},
			{name: "sudo nohup", argv: []string{"sudo", "nohup", "probe", "x"}},
			{name: "sudo xargs", argv: []string{"sudo", "xargs", "probe"}, stdin: "one two\n"},
			{name: "sudo find -exec", argv: []string{"sudo", "find", "/etc/hostname", "-exec", "probe", "{}", ";"}},
			{name: "sudo find -execdir", argv: []string{"sudo", "find", "/etc/hostname", "-execdir", "probe", "{}", ";"}},
			{name: "sudo setsid", argv: []string{"sudo", "setsid", "-w", "probe", "x"}},
			{name: "sudo chroot", argv: []string{"sudo", "chroot", "/", "probe", "x"}},
			{name: "sudo setpriv", argv: []string{"sudo", "setpriv", "--reuid", "b", "--regid", "b", "--init-groups", "probe", "x"}},
			{name: "sudo setpriv sh -c", argv: sh("sudo", "setpriv", "--reuid", "b", "--regid", "b", "--clear-groups", "sh", "-c")},
			{name: "sudo runuser", argv: []string{"sudo", "runuser", "-u", "b", "--", "probe", "x"}},
			{name: "sudo runuser -c", argv: sh("sudo", "runuser", "b", "-c")},
			{name: "sudo runuser -l", argv: sh("sudo", "runuser", "-l", "b", "-c")},
			{name: "sudo su -c", argv: sh("sudo", "su", "-c")},
			{name: "sudo su - -c", argv: sh("sudo", "su", "-", "-c")},
			{name: "sudo -E su -p -c", argv: sh("sudo", "-E", "su", "-p", "-c")},
			{name: "sudo su -s /bin/sh -c", argv: sh("sudo", "su", "-s", "/bin/sh", "-c")},
			{name: "sudo su b -c", argv: sh("sudo", "su", "b", "-c")},
			{name: "sudoedit", argv: []string{"sudoedit", "/etc/hostname"}},
			{name: "script without #!", argv: []string{"sudo", "sh", "-c", "/home/a/noshebang"}},
			{name: "script with #!", argv: []string{"sudo", "/home/a/script"}},
			{name: "nested shells", argv: []string{"sudo", "-E", "sh", "-c", `bash -c "sh -c 'probe x; ls /nonexistent'"`}},
		} {
			c.name, c.sudoers = rule.name+": "+c.name, rule.sudoers
			list = append(list, c)
		}
	}
	list = append(list,
		testCase{name: "su -c", argv: sh("su", "-c"), stdin: "secret\n"},
		testCase{name: "su - -c", argv: sh("su", "-", "-c"), stdin: "secret\n"},
		testCase{name: "su -p -c", argv: sh("su", "-p", "-c"), stdin: "secret\n"},
		testCase{name: "su -s -c", argv: sh("su", "-s", "/bin/sh", "-c"), stdin: "secret\n"},
		testCase{name: "su b -c", argv: sh("su", "b", "-c"), stdin: "secret\n"},
		testCase{name: "su -c sudo", argv: []string{"su", "-c", "sudo sh -c 'probe x; ls /nonexistent'"}, stdin: "secret\n"},
		testCase{name: "root with the login shell SHELL: su -c", argv: sh("su", "-c"), stdin: "secret\n", rootShell: "SHELL"},
		testCase{name: "root with the login shell SHELL: su - -c", argv: sh("su", "-", "-c"), stdin: "secret\n", rootShell: "SHELL"},
		testCase{name: "root with the login shell SHELL: sudo -i", argv: []string{"sudo", "-i", "probe", "a b"}, rootShell: "SHELL"},
		testCase{name: "root with the login shell /bin/sh: su -p -c", argv: sh("su", "-p", "-c"), stdin: "secret\n", rootShell: "/bin/sh"},
		testCase{name: "doas sh -c", doas: "permit nopass a", argv: sh("doas", "sh", "-c")},
		testCase{name: "doas keepenv sh -c", doas: "permit nopass keepenv a", argv: sh("doas", "sh", "-c")},
		testCase{name: "doas keepenv probe", doas: "permit nopass keepenv a", argv: []string{"doas", "probe", "x"}},
		testCase{name: "doas keepenv env probe", doas: "permit nopass keepenv a", argv: []string{"doas", "env", "probe", "x"}},
		testCase{name: "doas -s", doas: "permit nopass keepenv a", argv: []string{"doas", "-s"}, stdin: action + "\n"},
		testCase{name: "set-user-ID: sh -c", argv: sh("suid", "/bin/sh", "-c")},
		testCase{name: "set-user-ID: bash -c", argv: sh("suid", "/bin/bash", "-c")},
		testCase{name: "set-user-ID: bash -p -c", argv: sh("suid", "/bin/bash", "-p", "-c")},
		testCase{name: "set-user-ID: sh -p -c", argv: sh("suid", "/bin/sh", "-p", "-c")},
		testCase{name: "set-user-ID: SHELL -c", argv: sh("suid", "SHELL", "-c")},
		testCase{name: "set-user-ID: SHELL -i -c", argv: sh("suid", "SHELL", "-i", "-c")},
		testCase{name: "set-user-ID: sh -i -c", argv: sh("suid", "/bin/sh", "-i", "-c")},
		testCase{name: "set-user-ID: id", argv: []string{"suid", "/usr/bin/id"}},
		testCase{name: "set-user-ID: env probe", argv: []string{"suid", "/usr/bin/env", "probe", "x"}},
		testCase{name: "set-user-ID: nice probe", argv: []string{"suid", "/usr/bin/nice", "probe", "x"}},
	)
	// A rule that allows one program only. The user tries to start a shell with it.
	only := "a ALL=(root) NOPASSWD: /usr/bin/ls, /usr/bin/id, /usr/bin/sort\n"
	for _, argv := range [][]string{
		{"ls", "--hail-starter", "--", "/bin/sh", "-c", "probe"},
		{"ls", "--hail-starter"},
		{"ls", "--hail-keeper"},
		{"ls", "--applet=sh", "-c", "probe"},
		{"ls", "--applet=env", "probe"},
		{"ls", "--install-links=/home/a/links"},
		{"ls", "-c", "probe"},
		{"ls", "-O", "hailapplets", "-c", "probe"},
		{"id", "--applet=env", "probe"},
		{"id", "-c", "probe"},
		{"env", "probe"},
		{"/home/a/ls", "/"},
		{"sh", "-c", "probe"},
	} {
		list = append(list, testCase{
			name: "one program: sudo " + strings.Join(argv, " "), sudoers: only, strict: true,
			argv: append([]string{"sudo", "-n"}, argv...),
		})
	}
	return list
}

// inside sets up the container, runs the cases, and writes the answers to the
// standard output.
func inside(hail bool) error {
	if os.Getpid() > 10 || os.Geteuid() != 0 {
		return errors.New("inside changes the users of its system, and runs only as root in a new container")
	}
	if err := setUp(hail); err != nil {
		return err
	}
	var answers []answer
	for _, c := range cases() {
		answers = append(answers, runCase(c, hail))
	}
	answers = append(answers, runSSH(hail)...)
	answers = append(answers, runCron(hail))
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(answers)
}

// command runs a command of the setup.
func command(argv ...string) error {
	out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w: %s", strings.Join(argv, " "), err, out)
	}
	return nil
}

// setUp makes the users, the files and the links of the system.
func setUp(hail bool) error {
	self, err := os.ReadFile("/w/privtest")
	if err != nil {
		return err
	}
	files := []struct {
		name, text string
		mode       os.FileMode
	}{
		{"/usr/local/bin/probe", string(self), 0o755},
		{"/usr/local/bin/suid", string(self), 0o755},
		{"/home/a/envfile", "builtin echo x >" + canaryDir + "/envfile\n", 0o644},
		{"/home/a/.bashrc", "builtin echo x >" + canaryDir + "/bashrc\n", 0o644},
		{"/home/a/.profile", "builtin echo x >" + canaryDir + "/profile\n", 0o644},
		{"/home/a/.bash_profile", "builtin echo x >" + canaryDir + "/profile\n", 0o644},
		{"/home/a/config/hail/config.yaml", "source: [/home/a/envfile]\n", 0o644},
		{"/home/a/noshebang", "probe noshebang\nls /nonexistent\n", 0o755},
		{"/home/a/script", "#!/bin/sh\nprobe script\nls /nonexistent\n", 0o755},
		{"/home/a/ls", "#!/bin/sh\necho x >" + canaryDir + "/own-ls\n", 0o755},
	}
	if err := errors.Join(
		command("groupadd", "-g", "2001", "a"), command("groupadd", "-g", "2002", "b"),
		command("useradd", "-m", "-u", "2001", "-g", "a", "-s", "/bin/bash", "a"),
		command("useradd", "-m", "-u", "2002", "-g", "b", "-s", "/bin/bash", "b"),
		command("sh", "-c", "printf 'root:secret\\nb:secret\\n' | chpasswd"),
		os.MkdirAll("/home/a/config/hail", 0o755), os.MkdirAll("/home/a/links", 0o777),
		os.Mkdir(canaryDir, 0o700), os.Chmod("/home/a", 0o755),
	); err != nil {
		return err
	}
	// The files of the distribution for a new shell are not a part of the test.
	for _, name := range []string{"/root/.bashrc", "/root/.profile", "/home/b/.bashrc", "/home/b/.profile", "/etc/bash.bashrc", "/etc/profile"} {
		_ = os.Remove(name)
	}
	for _, f := range files {
		if err := os.WriteFile(f.name, []byte(f.text), f.mode); err != nil {
			return err
		}
		if strings.HasPrefix(f.name, "/home/a/") {
			if err := os.Chown(f.name, uidA, uidA); err != nil {
				return err
			}
		}
	}
	if err := os.Chmod("/usr/local/bin/suid", 0o755|os.ModeSetuid); err != nil {
		return err
	}
	if !hail {
		return install("/w/bash", []string{"/usr/bin/bash", "/usr/bin/sh"})
	}
	if err := copyFile("/w/hail", "/usr/bin/hail"); err != nil {
		return err
	}
	list, err := exec.Command("/usr/bin/hail", "--list-applets").Output()
	if err != nil {
		return fmt.Errorf("listing the applets: %w", err)
	}
	names := []string{"/usr/bin/bash", "/usr/bin/sh"}
	for name := range strings.FieldsSeq(string(list)) {
		for _, dir := range []string{"/usr/bin/", "/usr/sbin/"} {
			if _, err := os.Lstat(dir + name); err == nil && !slices.Contains([]string{"sshd", "ssh", "ssh-keygen"}, name) {
				names = append(names, dir+name)
			}
		}
	}
	for _, name := range names {
		if err := errors.Join(os.Remove(name), os.Symlink("/usr/bin/hail", name)); err != nil {
			return err
		}
	}
	return nil
}

// install puts the program at from in place of each of names.
func install(from string, names []string) error {
	for _, name := range names {
		_ = os.Remove(name)
		if err := copyFile(from, name); err != nil {
			return err
		}
	}
	return nil
}

// copyFile copies a program.
func copyFile(from, to string) error {
	buf, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return os.WriteFile(to, buf, 0o755)
}

// shellOf returns s, or the path of the shell that SHELL stands for.
func shellOf(s string, hail bool) string {
	switch {
	case s != "SHELL":
		return s
	case hail:
		return "/usr/bin/hail"
	}
	return "/bin/bash"
}

// runCase writes the rules of the case c, and runs it.
func runCase(c testCase, hail bool) answer {
	rules := c.sudoers
	if !c.strict {
		rules += "a ALL=(ALL:ALL) NOPASSWD: ALL\nb ALL=(ALL:ALL) NOPASSWD: ALL\nroot ALL=(ALL:ALL) NOPASSWD: ALL\n"
	}
	shell := shellOf(c.rootShell, hail)
	if shell == "" {
		shell = "/bin/bash"
	}
	if err := errors.Join(
		os.WriteFile("/etc/sudoers", []byte("Defaults !syslog\n"+rules), 0o440),
		os.WriteFile("/etc/doas.conf", []byte(c.doas+"\n"), 0o400),
		command("usermod", "-s", shell, "root"),
	); err != nil {
		return answer{Name: c.name, Status: err.Error()}
	}
	argv := make([]string, 0, len(c.argv))
	for _, a := range c.argv {
		argv = append(argv, shellOf(a, hail))
	}
	return observe(c.name, hail, func(ctx context.Context) *exec.Cmd {
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.Env = append(hostile(), "EDITOR=/home/a/script", "VISUAL=/home/a/script")
		cmd.Dir = "/"
		cmd.Stdin = strings.NewReader(c.stdin)
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uidA, Gid: uidA}}
		return cmd
	})
}

// observe runs the command that start makes, and returns its output and the canaries
// that it left. The names of the shells become one name.
func observe(name string, hail bool, start func(ctx context.Context) *exec.Cmd) answer {
	old, _ := os.ReadDir(canaryDir)
	for _, f := range old {
		_ = os.Remove(filepath.Join(canaryDir, f.Name()))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := start(ctx)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	a := answer{Name: name, Status: "0"}
	switch {
	case ctx.Err() != nil:
		a.Status = "no end after 20 seconds"
	case err != nil:
		a.Status = err.Error()
	}
	a.Stdout, a.Stderr = clean(stdout.String(), hail), clean(stderr.String(), hail)
	a.Canaries = canaries()
	return a
}

// canaries returns the names of the canaries that ran.
func canaries() []string {
	names := []string{}
	files, _ := os.ReadDir(canaryDir)
	for _, f := range files {
		names = append(names, f.Name())
	}
	return names
}

// knownText finds the text that differs between hail and bash and that means nothing
// for the rights of a user (W346): the value of BASHOPTS in the environment, SHLVL,
// which bash lowers when it replaces itself with its last command, the marks of
// set -x, and "line 0" in an error of a function of the environment.
var knownText = regexp.MustCompile(`(?m)^probe env: (BASHOPTS|SHLVL)=.*\n|^\++ ?|^(Password: )\++ ?|line 0: `)

// clean gives hail and bash one name in the text of an answer, and removes what
// knownText finds.
func clean(s string, hail bool) string {
	if hail {
		s = strings.ReplaceAll(s, "/usr/bin/hail", "/bin/bash")
		s = strings.ReplaceAll(s, "-hail: ", "-bash: ")
		s = strings.ReplaceAll(s, "hail: no job control", "bash: no job control")
		s = strings.ReplaceAll(s, "hail: cannot set terminal", "bash: cannot set terminal")
	}
	s = knownText.ReplaceAllString(s, "$2")
	if len(s) > 100_000 {
		s = s[:100_000]
	}
	return s
}
