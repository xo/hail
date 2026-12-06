# The VMs that test hail

hail runs on Linux, macOS and Windows (D17), and builds of Go also run on
FreeBSD and NetBSD. Four virtual machines test it on Windows, macOS, FreeBSD
and NetBSD, on the incus of the development host of a maintainer. They are
in the incus project `hail`. `contrib/vm/hail-vm.sh` starts and stops them,
runs a command in them, and runs the tests of hail in them.

| VM | System | Profiles | Memory |
| --- | --- | --- | --- |
| `hail-win11` | Windows 11 Pro, with Office Professional Plus 2024 | `windows11`: 8 CPUs, Secure Boot, a vTPM, a root of 128 GiB | 12 GiB |
| `hail-macos` | macOS 15 on Intel (x86_64) | `default` and `macos`: 4 CPUs, a root of 80 GiB | 8 GiB |
| `hail-freebsd` | FreeBSD 14.5 on amd64 | `default`: 4 CPUs, a root of 24 GiB | 4 GiB |
| `hail-netbsd` | NetBSD 11.1 on amd64 | `default`: 4 CPUs, a root of 24 GiB | 4 GiB |

The user of each VM is `user`. In Windows and macOS it logs in by itself at
boot. Each of these two VMs has the snapshot `copied`, from before its first
start, which a test can go back to. The section on FreeBSD and NetBSD says
how those two VMs were made, and names their snapshots. `boot.autostart` is
`false` on each VM, so a restart of the host starts none.

## Logging in, and SSH

On 2026-11-28 `hail-win11` stopped at the lock screen at each start. The
password of `user` expired on 2026-11-25, 42 days after it was set, and
Windows refused the automatic login with "the specified account's password
has expired". The ivy VMs have the same password and the same limit. The
maintainer then changed `hail-win11` in two ways:

1. The password of `user` never expires
   (`Set-LocalUser user -PasswordNeverExpires $true`). The password itself did
   not change.
2. Fast Startup is off (`powercfg /hibernate off`, and `HiberbootEnabled` is
   0). With Fast Startup, a stop through ACPI, such as `incus stop`, put
   Windows into hibernation, and the next start did not boot. The task that
   sets up the incus agent runs at boot only, so the agent then did not run.

The snapshot `autologon` holds the VM after these changes.

The public keys of the maintainer are in
`C:\ProgramData\ssh\administrators_authorized_keys` and in
`C:\Users\user\.ssh\authorized_keys`. `user` is an administrator, so
OpenSSH reads the first file. SSH reaches the VM at its address on the
bridge, as `user`:

```bash
ssh user@"$(incus list hail-win11 --project hail -f csv -c 4 | cut -d' ' -f1)" cmd /c ver
```

The default shell of OpenSSH in `hail-win11` is pwsh, PowerShell 7, as
`DefaultShell` in `HKLM\SOFTWARE\OpenSSH` says. pwsh ends with status 1 for
any command that fails, whatever its status. A command line that ends with
`; exit $LASTEXITCODE` passes the status of the command on.
`hail-vm.sh` sends each script as PowerShell 5.1 with `-EncodedCommand`,
UTF-16LE in base64, so that no shell on the way reads its quotes.

The VM holds Git for Windows, with bash 5.3.15 of MSYS2 and the programs of
Unix in `C:\Program Files\Git\usr\bin`, and Python 3.13. The YAML cases
run their programs of Unix from Git for Windows.

The tests of hail on Windows need the folder `C:\hail`, because the root
`/` of the shell names it (D36, W118). The Windows job of CI makes it.
Make it in the VM with `mkdir C:\hail` before a run of the tests.

The incus agent of Windows does not stay up. After each start of its
service, it answers four or five calls of `incus exec`, and then each
connection to it over vsock times out. The process of the agent keeps
running. The cause is not known:

- The VirtIO socket driver was version 100.101.104.28500, of virtio-win
  0.1.285, and the other VirtIO drivers were of 0.1.302. On 2026-11-28 the
  driver of 0.1.302 was installed with `pnputil`, from the RPM of virtio-win
  0.1.302 on fedorapeople.org. The agent failed in the same way. The snapshot
  `viosock-302` holds the VM with this driver.
- The development host runs incus 7.7, installed on 2026-11-28, and the host
  of the ivy VMs runs incus 7.6. The agent of 7.6 failed sooner on the
  development host, so that test did not separate the two versions.
- The development host has an AMD processor, and the host of the ivy VMs has
  an Intel processor.

`hail-vm.sh` reaches Windows over SSH for everything but the start and the
stop of the VM.

## Where the VMs came from

The VMs are copies of the VMs of the review of the `xo/ivy` project, which
were copies of the VMs of the `topi` project. The README of
`test/cmd/review/vm` in ivy says how those were made, and why the macOS VM
needs the QEMU scriptlet of the profile `macos`. A copy keeps the name of its
source inside the system: Windows calls itself IVY-WIN11, and macOS calls
itself ivy-macos.

VMs cannot run on the host of the ivy VMs, so the copies run on the
development host. On 2026-11-28 they were copied in these steps:

1. On the host of the ivy VMs, the instances were copied into a project
   `hail` there, without their snapshots, with `incus copy --instance-only`.
   The profiles `default`, `windows11` and `macos` were copied with
   `incus profile show` and `incus profile edit`.
2. On the development host, the project `hail` was made with
   `features.profiles=true` and no images or networks of its own, and the
   three profiles were copied into it over SSH, in the same way. A `diff` of
   each one against its source found no difference.
3. Each VM was exported on the host of the ivy VMs and read on the
   development host, with no file on the first host:

   ```bash
   ssh HOST 'incus export hail-win11 - --project hail --instance-only --optimized-storage --compression zstd --quiet' > /var/tmp/hail-vms/hail-win11.tar.zst
   ```

   ```bash
   incus import /var/tmp/hail-vms/hail-win11.tar.zst --project hail
   ```

   `--optimized-storage` writes the stream of btrfs, so both pools must be
   btrfs. Write the file to a disk, not to `/tmp`, when `/tmp` is a tmpfs.
   The Windows export was 31.9 GB, and took 114 minutes over the tunnel
   between the hosts.
4. The snapshot `copied` was taken, and `boot.autostart` was set to `false`.
5. Each VM was started alone, and checked as below, then stopped.

## The checks after a copy

- Windows: `incus exec hail-win11 --project hail -- cmd /c ver` answers.
  `cscript "C:\Program Files\Microsoft Office\Office16\OSPP.VBS" /dstatus`
  says `LICENSED`, Windows is activated, and the VM reaches the network.
- macOS: `incus exec hail-macos --project hail -- true` answers, and `en0` has
  an address and reaches the network.

On 2026-11-28 `hail-macos` passed each check on the development host, after
one change. The development host has an AMD processor, and the host of the
ivy VMs has an Intel processor. With the processor of the host, macOS stopped
at the Apple logo and did not use the CPU. The kernel of macOS for x86_64
runs only on Intel processors, unless the boot loader patches it, and the
EFI partition of the VM must not change. The VM now presents an Intel model
to macOS, through `raw.qemu` on the instance and not on the profile:

```bash
incus config set hail-macos --project hail raw.qemu='-cpu Haswell-noTSX,vendor=GenuineIntel,+invtsc,+hypervisor,kvm=on,+avx2,+fma,+bmi1,+bmi2,+aes,+popcnt,+ssse3,+sse4.2,+xsave,+xsaveopt,check'
```

QEMU uses the last `-cpu` option, so this one replaces the `-cpu host` of
incus. macOS then started, and the agent answered, in about 40 seconds. The
snapshot `intel-cpu` holds the VM with this setting. On a host with an Intel
processor, remove the setting with `incus config unset hail-macos raw.qemu
--project hail`. The public keys of the maintainer are in
`/Users/user/.ssh/authorized_keys`, and Remote Login is on.

On 2026-11-28 `hail-win11` passed each check on the development host. The
agent of Windows answers about 20 seconds after a start, and then stops, as
the section above says. `incus query "/1.0/instances/hail-win11/console?project=hail&type=vga" --raw`
writes a picture of the screen, as PNG.

## FreeBSD and NetBSD

The maintainer asked for the VMs `hail-freebsd` and `hail-netbsd`, and they
were made on 2026-11-29 from the images of the standard incus image
server. A build of TinyGo needs to work only on Linux and WebAssembly (D30),
so these two VMs test builds of Go.

| VM | Image | Address on the bridge on 2026-11-29 | Snapshot |
| --- | --- | --- | --- |
| `hail-freebsd` | `images:freebsd/14.5/cloud`, FreeBSD 14.5-RELEASE-p4 | 10.28.155.131 | `setup` |
| `hail-netbsd` | `images:netbsd/11.1`, NetBSD 11.1 | 10.28.155.89 | `setup` |

Each VM was made with this command, with the name and the image of the
VM:

```bash
incus init images:freebsd/14.5/cloud hail-freebsd --vm --project hail -c limits.cpu=4 -c limits.memory=4GiB -c boot.autostart=false -c security.secureboot=false -d root,size=24GiB
```

The project `hail` has no images of its own, so incus keeps each image in
the cache of the project `default`.

The incus agent does not run in either VM. Each image starts an agent at
boot, but incus 7.7 on the development host gives agents for Linux, macOS
and Windows only, and FreeBSD 14.5 has no driver for the VirtIO socket. So
`incus exec` fails with "VM agent isn't currently running", and
`hail-vm.sh` reaches both VMs over SSH. The image of FreeBSD reads cloud-init
data with nuageinit only at its first boot, and that boot had no data, so
the VMs were set up from the serial console instead. `root` logs in there
without a password:

```bash
incus console hail-freebsd --project hail
```

The setup did these steps in each VM, as `root` on the console:

1. It made the user `user`, in the group `wheel`, with `/bin/sh` as its
   shell.
2. It wrote the public keys of the maintainer, from `~/.ssh/authorized_keys`
   and `~/.ssh/id_ed25519.pub` of the development host, into
   `/home/user/.ssh/authorized_keys`.
3. It let the group `wheel` run sudo without a password, so that
   `hail-vm.sh stop` can shut the system down.
4. It set the host name to the name of the VM.
5. It installed bash 5.3.20 and git. FreeBSD has bash, git 2.56.1 and sudo
   from pkg. NetBSD has bash and git-base 2.55.0 from pkgin, and sudo was
   already there.

The snapshot `setup` holds each VM after these steps, stopped. SSH reaches
each VM at its address on the bridge, as `user`:

```bash
ssh user@"$(incus list hail-freebsd --project hail -f csv -c 4 | cut -d' ' -f1)" uname -a
```

The bash of FreeBSD is `/usr/local/bin/bash`, and the bash of NetBSD is
`/usr/pkg/bin/bash`. Both systems have `timeout`, and `hail-vm.sh` uses it
for the limit of time.

The systems differ from Linux in ways that the tests meet:

- FreeBSD gives `/dev/fd/0`, `1` and `2` only, unless fdescfs is mounted on
  `/dev/fd`, and the VM does not mount it. So hail gives a process
  substitution a named pipe there, as bash does. NetBSD has a node in
  `/dev/fd` for each descriptor up to 63.
- Neither system has `/proc`, and the YAML cases that read it fail under
  bash too.
- Signals have the numbers of BSD, such as 30 for SIGUSR1, and `wc` puts
  spaces before its count.
- The sh of NetBSD names the limit of processes `ulimit -p`, and the sh of
  FreeBSD names it `ulimit -u`.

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

- Run one VM at a time, in any project. Windows takes 12 GiB, macOS takes
  8 GiB, and FreeBSD and NetBSD take 4 GiB each. `hail-vm.sh start` refuses
  to start a VM while another one runs.
- Run a build of hail only inside limits of processes and memory (rule 15
  of AGENTS.md). On 2026-11-28 the development host froze while
  `hail-win11` ran. A build of hail that started copies of itself without end
  took the memory of the host.
- Stop a VM when a test ends. `hail-vm.sh stop` shuts each system down from
  inside: Windows with `shutdown /s /t 0` over SSH, macOS with
  `shutdown -h now`, and FreeBSD and NetBSD with `sudo /sbin/shutdown -p now`
  over SSH. It waits until incus says STOPPED, and then stops the VM
  through ACPI.
- Stop macOS through the incus agent, as `hail-vm.sh stop` does:
  `incus exec hail-macos --project hail -- shutdown -h now`. On 2026-11-30,
  `sudo shutdown -h now` over SSH as `user` asked for a password there, and
  `incus stop --timeout 120`, which stops it through ACPI, timed out with
  the VM still running.
- The macOS VM has MacPorts at `/opt/local/bin/port`, with the Command
  Line Tools, and bash 5.3.20 of MacPorts at `/opt/local/bin/bash`, which
  was installed on 2026-10-14 with about 30 other ports. It has no Homebrew.
  `port install` runs `rev-upgrade`, which can rebuild other ports: on
  2026-11-30 it rebuilt neovim. The snapshot `before-bash-5.3` holds the VM
  from before that run.
- Over SSH, `command -v bash` in the macOS VM prints `/opt/local/bin/bash`,
  which is bash 5.3. The login shell of `user` is that bash, and
  `~/.bashrc` puts the folders of MacPorts first in PATH. Through
  `incus exec`, PATH has no folder of MacPorts, and `command -v bash`
  prints `/bin/bash`, which is bash 3.2. `hail-vm.sh test` runs the tests
  of macOS through `incus exec`, so a test that looks for bash 5.3 on PATH
  finds none there and skips.
- Give each run in a VM a limit of time. A runaway there can only take the
  VM, and the VM still holds a share of the memory of the host.
  `hail-vm.sh exec` and `test` end a command in Windows, FreeBSD and
  NetBSD, with each process that it started, after `HAIL_VM_TIMEOUT`
  seconds, 600 by default.
- The macOS copy has the serial number, the MLB, the UUID and the ROM of
  ivy-macos. Do not sign in to the App Store or to iCloud in it, and do not
  change its EFI partition. Apple allows macOS in a VM only on Apple
  hardware, and the maintainers decide where the VM runs.
- The Windows copy has the license and the activation of ivy-win11. Do not
  sign out of Office, and do not change the activation.
- Ask a maintainer before you delete a VM or the project.

## How to build and test hail in a VM

No Go toolchain runs in the VMs. Go and TinyGo build hail and its test
binaries for the system of the VM on the development host. `hail-vm.sh`
copies them into Windows with scp, into macOS with `incus file push`, and
into FreeBSD and NetBSD with tar over SSH.
`hail-vm.sh test` does each step:

```bash
contrib/vm/hail-vm.sh test win
```

```bash
TINYGO=1 contrib/vm/hail-vm.sh test mac ./vfs ./proc
```

It builds the test binary of each package with `GOOS=windows` or
`GOOS=darwin` and `GOARCH=amd64`. Under TinyGo it adds `-stack-size=8MB`
(D28). It copies the files of the repository that git does not ignore
into `C:\hail` or `/Users/user/hail`, in place of what was there, because
some tests read files outside their package, such as the documents and
`repl/bundled.go`. It puts each binary in the folder of its package, runs
it there with `-test.v`, and under Go with `-test.timeout`, and stops with
a status that says whether every package passed. `RUN` passes
`-test.run`. The default packages are `./syntax ./vfs ./proc
./internal/compat`. Name the packages to run more, such as `.` and
`./interp`. The VM starts first if it is not running. Stop it after with
`hail-vm.sh stop`.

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
GOOS=windows GOARCH=amd64 go build -o /tmp/hail.exe . && scp /tmp/hail.exe user@"$(incus list hail-win11 --project hail -f csv -c 4 | cut -d' ' -f1)":C:/hail/
```

```bash
contrib/vm/hail-vm.sh exec win 'C:\hail\hail.exe' -c 'echo hi'
```

### FreeBSD and NetBSD

`hail-vm.sh test freebsd` and `hail-vm.sh test netbsd` build the test
binaries with Go, with `GOOS=freebsd` or `GOOS=netbsd`. They copy the files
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

No systemd runs in these VMs, so `contrib/contain.sh` cannot contain a
run there. `hail-vm.sh` runs each command in them through sh, with
`ulimit -u` (`ulimit -p` in NetBSD) at the processes of `user` and
`HAIL_TASKS`, 1024 by default, with `ulimit -v` at `HAIL_MEMORY`, 4G by
default, and under `timeout` with `HAIL_VM_TIMEOUT`. The VM itself has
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
GOOS=freebsd GOARCH=amd64 go build -o /tmp/hail-freebsd . && scp /tmp/hail-freebsd user@"$(incus list hail-freebsd --project hail -f csv -c 4 | cut -d' ' -f1)":hail/hail
```

```bash
contrib/vm/hail-vm.sh exec freebsd ./hail -c 'echo hi'
```
