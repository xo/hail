# The VMs that test hail

hail runs on Linux, macOS and Windows (D17). Two virtual machines test it on
Windows and on macOS, on the incus of the development host of a maintainer.
They are in the incus project `hail`. `contrib/vm/hail-vm.sh` starts and stops
them, runs a command in them, and runs the tests of hail in them.

| VM | System | Profiles | Memory |
| --- | --- | --- | --- |
| `hail-win11` | Windows 11 Pro, with Office Professional Plus 2024 | `windows11`: 8 CPUs, Secure Boot, a vTPM, a root of 128 GiB | 12 GiB |
| `hail-macos` | macOS 15 on Intel (x86_64) | `default` and `macos`: 4 CPUs, a root of 80 GiB | 8 GiB |

The user of both VMs is `user`, and it logs in by itself at boot. Each VM has
the snapshot `copied`, from before its first start, which a test can go back
to. `boot.autostart` is `false` on each, so a restart of the host starts
neither.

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

## The rules

- Run one VM at a time, in any project. Windows takes 12 GiB and macOS takes
  8 GiB. `hail-vm.sh start` refuses to start a VM while another one runs.
- Run a build of hail only inside limits of processes and memory (rule 15
  of AGENTS.md). On 2026-11-28 the development host froze while
  `hail-win11` ran. A build of hail that started copies of itself without end
  took the memory of the host.
- Stop a VM when a test ends. `hail-vm.sh stop` shuts each system down from
  inside: Windows with `shutdown /s /t 0` over SSH. It waits until incus
  says STOPPED, and then stops the VM through ACPI.
- Give each run in a VM a limit of time. A runaway there can only take the
  VM, and the VM still holds a share of the memory of the host.
  `hail-vm.sh exec` and `test` end a command in Windows, with each process
  that it started, after `HAIL_VM_TIMEOUT` seconds, 600 by default.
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
copies them into Windows with scp, and into macOS with `incus file push`.
`hail-vm.sh test` does each step:

```bash
contrib/vm/hail-vm.sh test win
```

```bash
TINYGO=1 contrib/vm/hail-vm.sh test mac ./vfs ./proc
```

It builds the test binary of each package with `GOOS=windows` or
`GOOS=darwin` and `GOARCH=amd64`. Under TinyGo it adds `-stack-size=8MB`
(D28). It copies each binary into the VM with the `testdata` folder of its
package, runs it there in the folder of the package with `-test.v`, and
under Go with `-test.timeout`, and stops with a status that says whether
every package passed. `RUN` passes `-test.run`. The default packages are
`./syntax ./vfs ./proc ./internal/compat`. The VM starts first if it is not
running. Stop it after with `hail-vm.sh stop`.

The tests of Windows itself are in the files that end with
`_windows_test.go`. Most tests of `interp` and of the root package expect
Unix, so run the tests of Windows in `interp` with `RUN`:

```bash
RUN='Win|Windows|Shebang|CRReader' contrib/vm/hail-vm.sh test win ./interp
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
