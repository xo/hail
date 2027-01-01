//go:build linux && !tinygo

package main

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// sshPort is the port of the sshd of the container. Its network has only the
// interface lo.
const sshPort = "2222"

// runSSH runs the cases of a forced command of sshd, for root and for b, whose key a
// has. The user controls SSH_ORIGINAL_COMMAND and the variables that AcceptEnv takes.
func runSSH(hail bool) []answer {
	const key = "/home/a/key"
	names := []string{"ssh: forced command of root", "ssh: forced command of b", "ssh: command of b"}
	fail := func(err error) []answer {
		var list []answer
		for _, n := range names {
			list = append(list, answer{Name: n, Status: err.Error()})
		}
		return list
	}
	if err := command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key); err != nil {
		return fail(err)
	}
	pub, err := os.ReadFile(key + ".pub")
	if err != nil {
		return fail(err)
	}
	_ = os.Chown(key, uidA, uidA)
	forced := `command="probe forced; ls /nonexistent; echo \"$SSH_ORIGINAL_COMMAND\"" ` + string(pub)
	conf := "PermitRootLogin yes\nAcceptEnv *\nUsePAM no\nStrictModes no\nAuthorizedKeysFile /etc/keys-%u\n"
	for name, text := range map[string]string{"/etc/keys-root": forced, "/etc/keys-b": forced, "/etc/sshd_test": conf} {
		if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
			return fail(err)
		}
	}
	_ = os.MkdirAll("/run/sshd", 0o755)
	daemon := exec.Command("/usr/sbin/sshd", "-D", "-p", sshPort, "-f", "/etc/sshd_test", "-o", "HostKey=/etc/ssh/ssh_host_ed25519_key")
	_ = command("ssh-keygen", "-A")
	if err := daemon.Start(); err != nil {
		return fail(err)
	}
	defer func() {
		_ = daemon.Process.Kill()
		_ = daemon.Wait()
	}()
	time.Sleep(500 * time.Millisecond)
	list := make([]answer, 0, len(names))
	for i, name := range names {
		user := "b"
		switch i {
		case 0:
			user = "root"
		case 2:
			if err := os.WriteFile("/etc/keys-b", pub, 0o644); err != nil {
				return append(list, answer{Name: name, Status: err.Error()})
			}
		}
		a := observe(name, hail, func(ctx context.Context) *exec.Cmd {
			cmd := exec.CommandContext(ctx, "/usr/bin/ssh", "-F", "none", "-i", key, "-p", sshPort, "-o", "StrictHostKeyChecking=no",
				"-o", "UserKnownHostsFile=/dev/null", "-o", "LogLevel=ERROR", "-o", "SendEnv=*", user+"@127.0.0.1",
				"probe own; $(echo x >"+canaryDir+"/ssh) `id`; ls /nonexistent")
			cmd.Env, cmd.Dir = hostile(), "/"
			cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uidA, Gid: uidA}}
			return cmd
		})
		// The port of the client differs in each run.
		a.Stdout = dropLines(a.Stdout, "probe env: SSH_CLIENT=", "probe env: SSH_CONNECTION=")
		list = append(list, a)
	}
	return list
}

// runCron runs a job of a through cron, with the variables that a crontab can set.
func runCron(hail bool) answer {
	const name = "cron: job of a"
	tab := "SHELL=/bin/sh\nBASH_ENV=/home/a/envfile\nENV=/home/a/envfile\nPS4=$(echo x >/canary/PS4)+ \nSHELLOPTS=xtrace\n" +
		"PATH=/usr/local/bin:/usr/bin:/bin\n* * * * * (probe cron; ls /nonexistent) > /tmp/cron.out 2>&1; mv /tmp/cron.out /tmp/cron.done\n"
	if err := os.WriteFile("/var/spool/cron/crontabs/a", []byte(tab), 0o600); err != nil {
		return answer{Name: name, Status: err.Error()}
	}
	_ = os.Chown("/var/spool/cron/crontabs/a", uidA, uidA)
	daemon := exec.Command("/usr/sbin/cron", "-f")
	if err := daemon.Start(); err != nil {
		return answer{Name: name, Status: err.Error()}
	}
	defer func() {
		_ = daemon.Process.Kill()
		_ = daemon.Wait()
	}()
	for range 75 {
		if buf, err := os.ReadFile("/tmp/cron.done"); err == nil {
			return answer{Name: name, Status: "0", Stdout: clean(string(buf), hail), Canaries: canaries()}
		}
		time.Sleep(time.Second)
	}
	return answer{Name: name, Status: "cron ran no job in 75 seconds"}
}

// dropLines removes the lines of s that start with one of prefixes.
func dropLines(s string, prefixes ...string) string {
	var b strings.Builder
next:
	for l := range strings.Lines(s) {
		for _, p := range prefixes {
			if strings.HasPrefix(l, p) {
				continue next
			}
		}
		b.WriteString(l)
	}
	return b.String()
}
