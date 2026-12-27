# The VMs that test hail

hail runs on Linux, macOS and Windows (D17), and builds of Go also run on
FreeBSD, NetBSD and OpenBSD. Four virtual machines test it on Windows, FreeBSD,
NetBSD and OpenBSD. One more has Linux, for the tests that need real root. They
run on the cluster of the maintainer, which is managed by incus, in a project
that other work shares.
`contrib/vm/hail-vm.sh` starts and stops them, runs a command in them, and
runs the tests of hail in them.

| VM | System | CPUs | Memory | Root |
| --- | --- | --- | --- | --- |
| `hail-win11` | Windows 11 Pro | 4 | 12 GiB | 64 GiB |
| `hail-freebsd` | FreeBSD 14.5-RELEASE-p5 on amd64 | 4 | 4 GiB | 32 GiB |
| `hail-netbsd` | NetBSD 11.1 on amd64 | 4 | 4 GiB | 32 GiB |
| `hail-openbsd` | OpenBSD 8.0 on amd64 | 2 | 4 GiB | 32 GiB |
| `hail-linux` | Ubuntu 24.04 on amd64 | 2 | 4 GiB | 16 GiB |

The user of each VM is `user`, and `root` in `hail-linux`. Each VM except
`hail-linux` has the snapshot `setup`, which holds the VM stopped, after the setup
that this document describes.
`boot.autostart` is `false` on each VM, so a restart of the cluster starts
none.

The VMs were made new on 2026-12-25, and `hail-linux` on 2026-12-27. The VMs before them, on the development
host of the maintainer, are gone. A fifth VM runs macOS. It is not a VM of
hail alone, and the section on macOS describes it.

## Access

The names of the remote and of the project of incus, the key of SSH and the
password of Windows are private. They are in the folder
`~/.config/hail-vms` on the development host, and not in this repository:

| File | What it holds |
| --- | --- |
| `env` | `HAIL_VM_REMOTE` and `HAIL_VM_PROJECT`, the remote and the project |
| `id_ed25519` | A key that opens these VMs only |
| `ssh_config` | The options of SSH for each VM |
| `known_hosts` | The host keys of the VMs |
| `win11-password` | The password of `user` in Windows |

`hail-vm.sh` reads `env` and `ssh_config`. `HAIL_VM_CONFIG` names another
folder. The commands in this document need the two names in the shell:

```bash
. ~/.config/hail-vms/env
```

SSH reaches each VM from the development host, as `user`:

```bash
ssh -F ~/.config/hail-vms/ssh_config hail-freebsd uname -a
```

The network of the project gives each VM its address, and `ssh_config`
holds the addresses of 2026-12-25. `hail-vm.sh` asks incus for the address
at each call. If `ssh` does not reach a VM that runs, compare its address
with the one that `hail-vm.sh status` prints.

The incus agent does not run in these VMs, so `incus exec` fails with "VM
agent isn't currently running". `hail-vm.sh` uses incus to start and to
stop a VM, and SSH for the rest. `hail-linux` is the exception. Its agent runs, and
`hail-vm.sh` reaches it through incus, without SSH.

The VMs reach the internet and the KMS server of the maintainer. They do not
reach the development host, its network or each other.

## The size of a packet

The network of the project carries packets of at most 1442 bytes, and not
the usual 1500. A system that sends larger packets connects, and then its
downloads stop or are slow. FreeBSD takes the size from DHCP. NetBSD, OpenBSD
and Windows did not, so their setup writes it down.

## How the VMs were made

Give each new VM its limits, and turn off its automatic start.
`security.secureboot` is `false` for the BSD systems, because their boot
loaders have no signature that the firmware accepts.

### FreeBSD and NetBSD

Both VMs came from the images of the standard incus image server:

```bash
incus init images:freebsd/14.5/cloud "$HAIL_VM_REMOTE:hail-freebsd" --vm --project "$HAIL_VM_PROJECT" -c limits.cpu=4 -c limits.memory=4GiB -c boot.autostart=false -c security.secureboot=false
```

The image of NetBSD is `images:netbsd/11.1`. The setup ran on the serial
console, where `root` logs in without a password:

```bash
incus console "$HAIL_VM_REMOTE:hail-freebsd" --project "$HAIL_VM_PROJECT"
```

FreeBSD installs its updates at its first start, and gives a login prompt
after about ten minutes. The setup did these steps in each VM, as `root`:

1. It made the user `user`, in the group `wheel`, with `/bin/sh` as its
   shell.
2. It wrote the public key into `/home/user/.ssh/authorized_keys`.
3. It set the host name to the name of the VM, and turned on sshd.
4. It installed bash 5.3.20 and git. FreeBSD has bash, git 2.56.1 and sudo
   from pkg. NetBSD has bash and git-base 2.55.0 from pkgin. The image of
   NetBSD has sudo, but no file `sudoers`, so the setup copied the example
   from `/usr/pkg/share/examples/sudo`.
5. It let the group `wheel` run sudo without a password, so that
   `hail-vm.sh stop` can shut the system down.
6. In NetBSD, it wrote `ifconfig_vioif0="up mtu 1442"` into `/etc/rc.conf`.

The bash of FreeBSD is `/usr/local/bin/bash`, and the bash of NetBSD is
`/usr/pkg/bin/bash`. The systems have `timeout`, and `hail-vm.sh` uses it
for the limit of time.

### OpenBSD

The image server has no image of OpenBSD. The VM was installed from
`install80.iso`. The signature of `SHA256.sig` was good for the key
`openbsd-80-base.pub`, and the checksum of the ISO matched.

1. `incus storage volume import` with `--type=iso` put the ISO into the
   pool.
2. `incus init --empty --vm` made the VM, with the ISO as a disk with
   `boot.priority=10`.
3. At `boot>`, `set tty com0` moved the console to the serial port.
4. The installer wrote the whole disk with its automatic layout, and left
   out the sets of X and of the games. It made the user `user`.
5. `/etc/hostname.vio0` holds `mtu 1442` and then `inet autoconf`.
6. `pkg_add` installed bash 5.3.20, git 2.55.0 and sudo. The group `wheel`
   runs sudo and doas without a password.
7. `/etc/login.conf.d/hail` holds the login class `hail`, and `user` is in
   it. The default class allows 256 processes and 1.5 GiB of data, which is
   less than the limits that `hail-vm.sh` sets.
8. `syspatch` installed the patches, up to `043_unbound1263`.

The setup then removed the ISO from the VM and from the pool. The bash of
OpenBSD is `/usr/local/bin/bash`.

### Windows

`hail-win11` runs Windows 11 Pro, version 26H2, build 26300.9457. It has a
vTPM, which is a security chip in software, and Secure Boot. Windows 11
requires both. No Office is installed.

1. `incus init --empty --vm` made the VM, with `limits.memory=12GiB` and
   `root,size=64GiB`. `incus config device add` with `tpm` and
   `path=/dev/tpm0` added the vTPM.
2. Three ISOs were disks of the VM with `io.bus=usb`: the installer of
   Windows, the drivers of virtio-win, and a small ISO made for this VM.
   Setup of Windows has no driver for VirtIO at its start, so it sees an ISO
   only over USB.
3. The small ISO held `autounattend.xml`, `setup.ps1` and the public key.
   `autounattend.xml` answers each question of Setup, loads the drivers
   `vioscsi` and `NetKVM`, and makes the user `user`, an administrator that
   logs in by itself at boot.
4. The copy of the files took more than an hour over USB. Setup then restarted
   from the installer again, and asked about an upgrade. The VM was stopped,
   the installer was removed from it, and Setup continued from the disk.
5. At the first login, `setup.ps1` installed the drivers of virtio-win and
   OpenSSH Server, wrote the public key into
   `C:\ProgramData\ssh\administrators_authorized_keys`, opened port 22 for
   every kind of network, and made `C:\hail`. The tests need that folder,
   because the root `/` of the shell names it (D36, W118).
6. `netsh interface ipv4 set subinterface Ethernet mtu=1442 store=persistent`
   set the size of a packet.
7. Git for Windows 2.56.1.2, with bash 5.3.20, and Python 3.13.17 were
   installed over SSH. The setup compared the checksum of Git and made sure
   that the signature of Python was good. The tests and the YAML cases run
   their programs of Unix from Git for Windows.
8. The ISOs were removed from the VM. The small ISO and the answer files in
   `C:\Windows\Panther` were deleted, because they held the password.

`setup.ps1` also made two changes that keep the VM able to start:

- The password of `user` never expires
  (`Set-LocalUser user -PasswordNeverExpires $true`). In the old VM it
  expired after 42 days, and Windows then refused the automatic login.
- Fast Startup is off (`powercfg /hibernate off`, and `HiberbootEnabled` is
  0). With Fast Startup, a stop through ACPI put the old VM into hibernation,
  and its next start did not boot.

The default shell of OpenSSH is Windows PowerShell 5.1, as `DefaultShell` in
`HKLM\SOFTWARE\OpenSSH` says. A command line that ends with
`; exit $LASTEXITCODE` passes the status of the command on. `hail-vm.sh` sends
each script with `-EncodedCommand`, UTF-16LE in base64, so that no shell on
the way reads its quotes.

This command writes a picture of the screen, as PNG:

```bash
incus query "$HAIL_VM_REMOTE:/1.0/instances/hail-win11/console?project=$HAIL_VM_PROJECT&type=vga" --raw > /tmp/win11.png
```

### Linux

`hail-linux` is the image `images:ubuntu/24.04` with no change, because CI tests on
Ubuntu 24.04. The image has every tool that the tests need, such as `mkfs.ext4`:

```bash
incus launch images:ubuntu/24.04 "$HAIL_VM_REMOTE:hail-linux" --vm --project "$HAIL_VM_PROJECT" -c limits.cpu=2 -c limits.memory=4GiB -c boot.autostart=false -d root,size=16GiB
```

### The activation of Windows

Windows is activated through the KMS server of the maintainer. KMS is the
service of Microsoft that activates the machines of an organization. The VM
has the setup key that Microsoft publishes for KMS clients of Windows 11 Pro.
The name of the server is not in this repository:

```bash
cscript //nologo C:\Windows\System32\slmgr.vbs /skms SERVER
cscript //nologo C:\Windows\System32\slmgr.vbs /ato
cscript //nologo C:\Windows\System32\slmgr.vbs /xpr
```

On 2026-12-25 `/ato` answered "Product activated successfully", and `/xpr`
said that the activation ends on 2027-06-22. Windows renews it every seven
days while the VM runs and reaches the server. If the VM does not run for 180
days, or you restore an old snapshot, run `/ato` again. If the activation
fails, tell a maintainer, and use no other way.

## macOS

Since 2026-12-25 the maintainer has a VM with macOS 15.8.3 on x86_64, which
all projects share. `hail-vm.sh` does not manage it. You reach it with SSH.

- Work only in a folder of your own, and delete the folder at the end.
- Do not change a setting, and do not restart the VM. Another project can
  use it at the same time.
- Before a long run, read the load with `uptime`. Tests with a time limit
  can fail on a busy VM.
- Build the test binaries on Linux with `GOOS=darwin GOARCH=amd64`, and run
  them on the VM. `go test -exec` does this with a script that copies each
  binary.
- Limit the memory of each run. macOS has no systemd, so
  `contrib/contain.sh` limits only the count of processes there.
- Start the tests from a shell that does not ignore SIGINT. A script starts
  a command with `&` in this state, unless it runs `set -m` first. The tests
  of signals then fail.

The VM does not run binaries for arm64. For arm64, `cross` in `test.yml`
builds and vets hail, and `macos.yml` runs the tests (D75).

`hail-vm.sh` still knows the name `mac`, for a VM `hail-macos` that no longer
exists.

## The systems that have no VM

- DragonFly BSD: version 6.4.2 has no driver for the VirtIO devices of the
  cluster, which follow VirtIO 1.0 without the older interface. On
  2026-12-25 its ISO started with each disk on NVMe (`io.bus=nvme`), but the
  system saw no network device, also with `io.bus=usb` on the network device.
  Without a network, SSH does not reach it. hail also does not build for
  DragonFly.
- OmniOS: on 2026-12-25 the servers of omnios.org did not answer, so there
  was no medium and no checksum. hail also does not build for illumos.

## The systems of the BSD family

The systems differ from Linux in ways that the tests meet:

- FreeBSD gives `/dev/fd/0`, `1` and `2` only, unless fdescfs is mounted on
  `/dev/fd`, and the VM does not mount it. So hail gives a process
  substitution a named pipe there, as bash does. NetBSD has a node in
  `/dev/fd` for each descriptor up to 63.
- No BSD system has `/proc`, and the YAML cases that read it fail under
  bash too.
- Signals have the numbers of BSD, such as 30 for SIGUSR1, and `wc` puts
  spaces before its count.
- The sh of NetBSD names the limit of processes `ulimit -p`, and the sh of
  FreeBSD names it `ulimit -u`.
- The sh of OpenBSD names the limit of processes `ulimit -p`, and has no
  `ulimit -v`. `hail-vm.sh` sets the limit of the data segment there, with
  `ulimit -d`.
- The `timeout` of OpenBSD fails with "setpgid: Operation not permitted" when
  it leads a session. SSH starts a shell that leads one, so `hail-vm.sh` runs
  `timeout` as a child of that shell.
- A pipe of the BSDs answers the call `tcgetpgrp` with the group 0. When the
  standard error of `bash -i` is a pipe, bash thinks that another group holds
  the terminal, and stops its own group with SIGTTIN. A test that starts
  `bash -i` in its own group then stops too, and never ends.
- The bash of FreeBSD, NetBSD and OpenBSD is built without
  `NON_INTERACTIVE_LOGIN_SHELLS`. A login shell with `-c` reads no
  `~/.bash_profile` there. The bash of Linux systems and hail read it.
- The sh of OpenBSD catches SIGINT and SIGTERM, and exits with 130 and 143. A
  test that needs a child that a signal ends sends SIGKILL.
- The sh of OpenBSD prints `umask` without the leading 0, as `077`. The letters
  of `umask -S` are the same everywhere.
- The `head` of OpenBSD has no option `-c`, and its `grep` prints `--` between
  the groups of `-A`.
- A program cannot learn its own path on OpenBSD. Go finds it from `argv[0]`
  and PATH.

### The results of 2026-12-25

`hail-vm.sh test` ran the test binaries of `./applets/uname` and `./vfs` in
each VM. Both passed in Windows, FreeBSD, NetBSD and OpenBSD.
The other packages and the YAML cases did not run in the new VMs.

### The results in the old VMs

These results came from the VMs `hail-freebsd` and `hail-netbsd` on the
development host. Both had the same releases of FreeBSD and NetBSD, and bash
5.3.20.

On 2026-11-29 every test of Go passed in each VM. The YAML cases gave
these counts. A build of Go on the development host passed 3614 cases on
the same day:

| Shell | FreeBSD | NetBSD |
| --- | --- | --- |
| hail, built with Go | 3489 passed, 304 failed, 72 skipped | 3452 passed, 341 failed, 72 skipped |
| bash 5.3.20 of the system | 3516 passed, 277 failed, 72 skipped | 3562 passed, 231 failed, 72 skipped |

The harness then opened a pseudo-terminal only on Linux, so 30 more cases
were skipped than on the host. Each case that hail failed there and passed
on the host also failed under the bash of that system. The golden files
hold the answers of bash on the development host, such as its host name,
its home directory and the numbers of the signals of Linux.

Later on 2026-11-29, the harness opened a pseudo-terminal on FreeBSD and
NetBSD too (W35), and put the facts of its own host in the golden answers,
such as the paths of programs, the user, the name of the host and the
limits of resources (W32). The harness and hail of commit c49d624 gave the
first row, and the harness of W32 and W35 gave the others:

| Shell | FreeBSD | NetBSD |
| --- | --- | --- |
| hail of c49d624, built with Go | 3506 passed, 287 failed, 72 skipped | 3472 passed, 321 failed, 72 skipped |
| hail of c49d624, with the harness of W32 and W35 | 3565 passed, 258 failed, 42 skipped | 3526 passed, 297 failed, 42 skipped |
| bash 5.3.20 of the system, with that harness | 3577 passed, 246 failed, 42 skipped | 3620 passed, 203 failed, 42 skipped |

The 42 cases that are skipped are skipped on Linux too. The case
"SIGINT a program run by command handled doesn't end the shell" fails at
random in both VMs, with each harness.

FreeBSD names the follower side of a pseudo-terminal with the request
FIODGNAME, which `x/sys/unix` does not give, and NetBSD with TIOCPTSNAME.
The kernel of NetBSD 11.1 copies out a `struct ptmget` of 40 bytes, with
names of 16 bytes, where `unix.Ptmget` has names of 1024 bytes, so
`internal/compat` reads the name with a type of its own. In both systems
the harness waits for the end of the shell of a case with kqueue, which
does not reap it.

## The rules

- Run one VM at a time. `hail-vm.sh start` refuses to start a VM while
  another VM of hail runs. `ALLOW_MORE_VMS=1` turns this off.
- Each run of `hail-vm.sh` takes the lock `/var/tmp/hail-vm.lock` with
  `flock`, and gives it back when it ends. A second run waits. Do not hold
  the lock between two runs. The lock holds on one host only.
- Other work shares the limits of the project. Leave at least 2 instances
  and 24 GiB of memory free. A stopped VM also counts in these limits.
- Name each VM and each volume `hail-` and a word, and do not touch the
  others.
- Do not go round a refusal of incus. Ask a maintainer.
- Run a build of hail only inside limits of processes and memory (rule 15
  of AGENTS.md). On 2026-11-28 the development host froze while a VM ran
  there. A build of hail that started copies of itself without end took the
  memory of the host.
- Stop a VM when a test ends. `hail-vm.sh stop` shuts each system down from
  inside over SSH: Windows with `shutdown /s /t 0`, and the BSD systems with
  `/sbin/shutdown -p now`. It waits until incus says STOPPED, and then stops
  the VM through ACPI.
- Give each run in a VM a limit of time. `hail-vm.sh exec` and `test` end a
  command after `HAIL_VM_TIMEOUT` seconds, 600 by default.
- To go back to the state after the setup, stop the VM and restore the
  snapshot with `incus snapshot restore`.
- Ask a maintainer before you delete a VM or a snapshot.

## How to build and test hail in a VM

No Go toolchain runs in the VMs. Go and TinyGo build hail and its test
binaries for the system of the VM on the development host. `hail-vm.sh`
copies them into Windows with scp, and into the BSD systems with tar over
SSH. `hail-vm.sh test` does each step:

```bash
contrib/vm/hail-vm.sh test win
```

```bash
RUN=TestFSTest contrib/vm/hail-vm.sh test win ./vfs
```

It builds the test binary of each package with `GOOS=windows`, or with the
name of the BSD system, and with `GOARCH=amd64`. It copies the files of the
repository that git does not ignore into `C:\hail` or `/home/user/hail`, in
place of what was there, because some tests read files outside their package,
such as the documents and `repl/bundled.go`. It puts each binary in the folder
of its package, runs it there with `-test.v` and `-test.timeout`, and stops
with a status that says whether every package passed. `RUN` passes
`-test.run`. In Windows, the default packages are `./syntax ./vfs ./proc
./internal/compat`. Name the packages to run more, such as `.` and `./interp`.
The VM starts first if it is not running. Stop it after with `hail-vm.sh
stop`.

The tests of Windows itself are in the files that end with
`_windows_test.go`. Run them alone in `interp` with `RUN`:

```bash
RUN='Win|Windows|Shebang|CRReader|MSYS' contrib/vm/hail-vm.sh test win ./interp
```

A build of TinyGo for Windows compiles, and cannot run there, as
[DESIGN.md](DESIGN.md) says in the section on TinyGo. Test Windows with Go.

`hail-vm.sh compat win` runs the YAML cases in Windows. It builds hail and
`internal/cmd/compat` with Go, copies them into `C:\hail\compat` with the
cases and the golden files, runs the cases there, and prints the report of
`compat -v`. The run holds itself and each case in a job object with a
limit of processes and of memory, and skips the cases that need a
pseudo-terminal. Its flags go to `compat`:

```bash
contrib/vm/hail-vm.sh compat win > /tmp/compat-windows.txt
```

To run hail itself, build it for the VM and copy it in. `hail-vm.sh exec`
runs a command in `C:\hail`, or in the folder of `HAIL_VM_DIR`:

```bash
GOOS=windows GOARCH=amd64 go build -o /tmp/hail.exe . && scp -F ~/.config/hail-vms/ssh_config /tmp/hail.exe hail-win11:C:/hail/
```

```bash
contrib/vm/hail-vm.sh exec win 'C:\hail\hail.exe' -c 'echo hi'
```

### Tests as root on Linux

A loop device needs real root and belongs to the whole host, so its tests skip
everywhere else (W302). `hail-vm.sh test linux` runs them in `hail-linux`, with the
other tests of the applets that mount or enter namespaces. CI runs the two tests of
the loop devices too.

```bash
contrib/vm/hail-vm.sh test linux
```

### Tests in the BSD systems

`hail-vm.sh test freebsd`, `test netbsd` and `test openbsd` build the test
binaries with Go, with the `GOOS` of the system. They copy the files
of the repository that git does not ignore into `/home/user/hail`, as some
tests read files outside their package, such as the documents. Then they
put each test binary in the folder of its package, and run it there. The
default packages are all the packages that have tests, as `go test ./...`
runs them:

```bash
contrib/vm/hail-vm.sh test freebsd
```

```bash
RUN=TestProcSubstFifo contrib/vm/hail-vm.sh test freebsd ./interp
```

`ARGS` passes more flags to each test binary. The test `TestAttach` of tmux
builds tmux with Go, which these VMs and Windows do not have. Build it on the
host, in the folder of the package, and name it with a flag. The script copies
the file into the VM. Delete it after the run:

```bash
GOOS=freebsd GOARCH=amd64 go build -o guests/tmux/internal/client/vm.tmux ./cmd/tmux
```

```bash
ARGS=-client.tmux=vm.tmux contrib/vm/hail-vm.sh test freebsd ./guests/tmux/internal/client
```

No systemd runs in these VMs, so `contrib/contain.sh` cannot contain a
run there. `hail-vm.sh` runs each command in them through sh, with
`ulimit -u` (`ulimit -p` in NetBSD and OpenBSD) at the processes of `user`
and `HAIL_TASKS`, 1024 by default, with `ulimit -v` (`ulimit -d` in OpenBSD)
at `HAIL_MEMORY`, 4G by default, and under `timeout` with `HAIL_VM_TIMEOUT`. The VM itself has
4 GiB, so a runaway takes the VM and not the host. `internal/cmd/compat`
also lowers the limit of processes itself.

`hail-vm.sh compat freebsd` runs the YAML cases in `/home/user/compat`
against hail. A flag `--shell` runs them against another shell instead,
such as the bash of the system:

```bash
contrib/vm/hail-vm.sh compat netbsd --shell /usr/pkg/bin/bash > /tmp/compat-netbsd-bash.txt
```

`hail-vm.sh exec` runs a command in `/home/user/hail`, or in the folder of
`HAIL_VM_DIR`, with the same limits:

```bash
GOOS=freebsd GOARCH=amd64 go build -o /tmp/hail-freebsd . && scp -F ~/.config/hail-vms/ssh_config /tmp/hail-freebsd hail-freebsd:hail/hail
```

```bash
contrib/vm/hail-vm.sh exec freebsd ./hail -c 'echo hi'
```
