# Decisions

Every decision this project made is a file in this folder, one per decision,
named by its number and its title. This table is the index. Find the number
here, then open the file.

Each file opens with its status. "Decided" means a maintainer chose it.
"Proposed" means an agent or a peer session suggested it and no maintainer has
confirmed it. "Open" means nobody has chosen yet. A decision that changes an
earlier one says so in its status, as "Amends D1", and the earlier one says it
back, as "Amended by D3". Read the status before the decision.

A new decision gets the next number and a file of its own. Add its row here.
`TestTheDecisionIndexIsComplete` fails when a decision has no row or a row is
wrong, and it prints the row to add. D2 holds the layout.

The numbers D66 to D72 are not in use. Work that was lost before it was
committed used D69 to D72, so the numbers go on from D73.

Other `xo` repositories keep their own decision logs with the same numbering. A
reference to one of theirs names the repository, as in "usql's D1". A bare
number means a decision of hail.

| # | Decision | Status |
| --- | --- | --- |
| [D1](D001-every-xo-repository-is-set-up-for-coding-agents-the-same-way.md) | Every xo repository is set up for coding agents the same way | Decided |
| [D2](D002-a-large-project-keeps-one-file-per-decision.md) | A large project keeps one file per decision | Decided |
| [D3](D003-hail-reads-config-yaml-and-never-a-bashrc.md) | hail reads config.yaml and never a bashrc | Decided. Amended by D10, D13 and D18. Superseded by D19 |
| [D4](D004-hail-builds-with-tinygo.md) | hail builds with TinyGo | Decided. Amended by D30 |
| [D5](D005-the-parser-that-runs-a-script-is-a-port-of-brush-parser.md) | The parser that runs a script is a port of brush-parser | Decided. Amended by D26 |
| [D6](D006-a-subshell-runs-in-a-goroutine-on-a-copy-of-the-shell-state.md) | A subshell runs in a goroutine on a copy of the shell state | Decided. Amended by D29 |
| [D7](D007-hail-changes-no-state-of-the-whole-process-after-it-starts.md) | hail changes no state of the whole process after it starts | Decided |
| [D8](D008-the-tests-of-gnu-bash-are-fetched-and-never-committed.md) | The tests of GNU bash are fetched and never committed | Decided. Amended by D25 |
| [D9](D009-bash-version-reports-the-release-of-bash-that-hail-follows.md) | BASH_VERSION reports the release of bash that hail follows | Decided |
| [D10](D010-config-yaml-applies-to-an-interactive-shell-only.md) | config.yaml applies to an interactive shell only | Decided. Amends D3. Superseded by D19 |
| [D11](D011-hail-follows-brush-until-it-is-compatible.md) | hail follows brush until it is compatible | Decided. Amended by D34 |
| [D12](D012-process-substitution-on-windows-uses-a-temporary-file.md) | Process substitution on Windows uses a temporary file | Decided. Amended by D36 |
| [D13](D013-started-as-bash-hail-reads-the-startup-files-of-bash.md) | Started as bash, hail reads the startup files of bash | Decided. Amends D3. Superseded by D19 |
| [D14](D014-key-bindings-come-from-inputrc-and-then-config-yaml.md) | Key bindings come from inputrc and then config.yaml | Decided |
| [D15](D015-rline-measures-a-prompt-without-the-bytes-in-brackets.md) | rline measures a prompt without the bytes in brackets | Decided |
| [D16](D016-ci-pins-tinygo-0-44-0-and-the-go-line-follows-it.md) | CI pins TinyGo 0.44.0, and the go line follows it | Decided. Superseded by D45 |
| [D17](D017-ci-tests-linux-macos-windows-and-tinygo-on-linux.md) | CI tests Linux, macOS, Windows and TinyGo on Linux | Decided. Amended by D32 and D75 |
| [D18](D018-started-as-sh-hail-acts-as-bash-does-under-that-name.md) | Started as sh, hail acts as bash does under that name | Decided. Amends D3. Superseded by D19 |
| [D19](D019-the-name-and-the-mode-of-hail-decide-which-startup-files-it-reads.md) | The name and the mode of hail decide which startup files it reads | Decided. Supersedes D3, D10, D13 and D18. Amended by D59 |
| [D20](D020-hail-has-a-browser-build-that-a-person-can-try.md) | hail has a browser build that a person can try | Decided |
| [D21](D021-the-plumbing-of-a-browser-build-lives-in-a-shared-xo-repository.md) | The plumbing of a browser build lives in a shared xo repository | Decided. Amended by D31 |
| [D22](D022-both-compilers-build-the-browser-build-and-the-page-ships-tinygo.md) | Both compilers build the browser build, and the page ships TinyGo | Decided |
| [D23](D023-hail-reaches-files-through-an-interface-built-on-io-fs.md) | hail reaches files through an interface built on io/fs | Decided |
| [D24](D024-under-tinygo-hail-starts-a-child-with-a-spawner-of-its-own.md) | Under TinyGo, hail starts a child with a spawner of its own | Decided. Amended by D30 and D127 |
| [D25](D025-the-answers-of-bash-to-the-yaml-cases-are-golden-files.md) | The answers of bash to the YAML cases are golden files | Decided. Amends D8 |
| [D26](D026-a-word-in-the-tree-holds-its-text-and-expansion-reads-its-parts.md) | A word in the tree holds its text, and expansion reads its parts | Decided. Amends D5 |
| [D27](D027-config-yaml-holds-key-bindings-as-lines-of-an-inputrc-file.md) | config.yaml holds key bindings as lines of an inputrc file | Decided |
| [D28](D028-a-build-of-tinygo-gives-each-goroutine-a-stack-of-8-mb.md) | A build of TinyGo gives each goroutine a stack of 8 MB | Decided |
| [D29](D029-a-job-that-another-process-can-signal-runs-under-a-keeper.md) | A job that another process can signal runs under a keeper | Decided. Amends D6 |
| [D30](D030-tinygo-builds-of-hail-are-supported-on-linux-and-webassembly-only.md) | TinyGo builds of hail are supported on Linux and WebAssembly only | Decided. Amends D4 and D24. Amended by D75 |
| [D31](D031-the-browser-page-is-built-in-hail-until-the-shared-repository-has-a-name.md) | The browser page is built in hail until the shared repository has a name | Decided. Amends D21 |
| [D32](D032-ci-tests-the-webassembly-builds.md) | CI tests the WebAssembly builds | Decided. Amends D17 |
| [D33](D033-the-line-takes-the-colors-of-a-style-of-transit-and-onedark-is-the-default.md) | The line takes the colors of a style of transit, and onedark is the default | Decided |
| [D34](D034-hail-follows-gnu-bash-where-it-differs-from-brush.md) | hail follows GNU bash where it differs from brush | Decided. Amends D11. Amended by D43 |
| [D35](D035-under-go-ulimit-n-shows-the-limit-that-the-runtime-set.md) | Under Go, ulimit -n shows the limit that the runtime set | Decided |
| [D36](D036-on-windows-the-shell-shows-a-path-as-git-bash-does-as-in-c-users.md) | On Windows, the shell shows a path as Git Bash does, as in /c/Users | Decided. Amends D12 |
| [D37](D037-the-yaml-cases-of-features-that-only-brush-has-are-skipped.md) | The YAML cases of features that only brush has are skipped | Decided |
| [D38](D038-the-texts-of-the-help-of-gnu-bash-are-only-in-a-build-with-the-tag-gnubash.md) | The texts of the help of GNU bash are only in a build with the tag gnubash | Decided |
| [D39](D039-hail-has-the-restricted-shell-of-bash-and-the-name-rbash.md) | hail has the restricted shell of bash, and the name rbash | Decided |
| [D40](D040-the-package-pattern-is-a-module-of-its-own.md) | The package pattern is a module of its own | Decided |
| [D41](D041-hail-gives-the-loadable-builtin-strmatch-and-follows-a-big5-locale.md) | hail gives the loadable builtin strmatch, and follows a Big5 locale | Decided. Amended by D132 |
| [D42](D042-external-test-suites-are-fetched-at-test-time-and-compared-with-bash.md) | External test suites are fetched at test time, and compared with bash | Decided |
| [D43](D043-bash-on-linux-amd64-is-the-reference-on-every-unix-system.md) | bash on Linux amd64 is the reference on every Unix system | Decided. Amends D34 |
| [D44](D044-tests-that-need-a-subshell-to-be-a-process-are-skipped.md) | Tests that need a subshell to be a process are skipped | Decided |
| [D45](D045-ci-pins-tinygo-0-45-0-and-the-go-line-follows-it.md) | CI pins TinyGo 0.45.0, and the go line follows it | Decided. Supersedes D16 |
| [D46](D046-a-coprocess-ends-for-its-variables-after-1-ms.md) | A coprocess ends for its variables after 1 ms | Decided |
| [D47](D047-the-applets-of-hail-are-the-simple-commands-whose-answers-can-match-gnu.md) | The applets of hail are the simple commands whose answers can match GNU | Decided. Amended by D84 for the scope of patch and by D90 for the systems other than Linux |
| [D48](D048-hail-runs-an-applet-in-its-own-process-when-the-file-that-the-search-finds-is-hail.md) | hail runs an applet in its own process when the file that the search finds is hail | Decided. Amended by D76 for the name hail, by D79 for making the links, and by D118 for the option hailapplets |
| [D49](D049-an-applet-takes-its-whole-world-from-its-invocation.md) | An applet takes its whole world from its invocation | Decided |
| [D50](D050-each-applet-sits-behind-a-build-tag-and-guests-build-in-a-module-of-their-own.md) | Each applet sits behind a build tag, and guests build in a module of their own | Decided. Amended by D76 for the tags and the module of the guests. Amended by D78 for a build by TinyGo, and by D80 for the browser build. Amended by D95 for the folder of the standalone binaries |
| [D51](D051-gnu-on-linux-amd64-is-the-reference-for-every-applet-through-golden-files.md) | GNU on Linux amd64 is the reference for every applet, through golden files | Decided. Amended by D58 for hail nano, by D73 for dmesg on two BSD systems, by D81 for wget, by D82 for ar, cpio and more on a terminal, and on 2026-12-11 for commands that GNU does not have |
| [D52](D052-a-guest-program-runs-as-a-copy-of-hail.md) | A guest program runs as a copy of hail | Decided. Amended on 2026-12-11 for builds that cannot start a process, and by D76 for the module. Amended by D95 for the standalone binaries |
| [D53](D053-an-applet-gives-its-help-and-its-version-as-hail-gives-them.md) | An applet gives its help and its version as hail gives them | Decided |
| [D54](D054-each-applet-also-builds-as-a-standalone-binary-from-applets-cmd.md) | Each applet also builds as a standalone binary from applets/cmd | Decided. Amended by D95 for the folder and for the guests |
| [D55](D055-every-applet-has-a-fuzz-target-and-every-run-holds-the-same-properties.md) | Every applet has a fuzz target, and every run holds the same properties | Decided |
| [D56](D056-an-applet-gives-no-user-more-than-the-gnu-program-and-bash-give.md) | An applet gives no user more than the GNU program and bash give | Decided. Amended by D58 for hail nano |
| [D57](D057-a-wrapper-that-runs-as-a-whole-process-sets-the-attribute-on-itself-and-then-executes-its-program.md) | A wrapper that runs as a whole process sets the attribute on itself and then executes its program | Decided. Amended by D127 |
| [D58](D058-hail-nano-is-an-applet-with-its-own-specification.md) | hail nano is an applet with its own specification | Decided. Amends D51 and D56 for this applet only |
| [D59](D059-hail-writes-a-commented-config-yaml-at-its-first-start-and-a-page-turns-on-z.md) | hail writes a commented config.yaml at its first start, and a page turns on z | Decided. Amends D19 |
| [D60](D060-hail-keeps-a-copy-of-goawk-and-follows-its-commits.md) | hail keeps a copy of GoAWK and follows its commits | Decided. Amends the decision of 2026-12-12 on awk in docs/APPLETS.md (W137) |
| [D61](D061-a-release-publishes-hail-to-apt-rpm-and-homebrew.md) | A release publishes hail to apt, rpm and Homebrew | Decided. Amended by D85 for the draft release |
| [D62](D062-jq-is-an-applet-on-gojq.md) | jq is an applet on gojq | Decided. Amends rule 2 of D47 for this applet only |
| [D63](D063-a-compression-applet-matches-the-interface-and-the-round-trip-not-the-bytes.md) | A compression applet matches the interface and the round trip, not the bytes | Decided. Amends rule 1 of D47 for the applets that compress |
| [D64](D064-curl-is-an-applet-with-the-flags-that-scripts-use-most.md) | curl is an applet with the flags that scripts use most | Decided. Amends rule 1 of D47 for this applet only. Amended by D78 for a build by TinyGo, and by D80 for the browser build |
| [D65](D065-python-and-perl-are-guests-of-the-full-build.md) | Python and Perl are guests of the full build | Decided. Amends rule 2 of D47 for these two guests only. Amended by D76 for the module |
| [D73](D073-dmesg-on-freebsd-and-dragonfly-bsd-hides-the-messages-of-programs.md) | dmesg on FreeBSD and DragonFly BSD hides the messages of programs | Decided. Amends D51 for dmesg on these two systems only |
| [D74](D074-on-windows-uname-names-git-bash-and-hail-has-cygpath.md) | On Windows, uname names Git Bash, and hail has cygpath | Decided |
| [D75](D075-the-tests-on-macos-start-by-hand.md) | The tests on macOS start by hand | Decided. Amends D17 and D30 |
| [D76](D076-a-build-holds-every-applet-and-the-name-hail-runs-them.md) | A build holds every applet, and the name hail runs them | Decided. Amends D48, D50, D52 and D65. Amended by D78 for a build by TinyGo, and by D118 |
| [D77](D077-bc-is-an-applet-written-for-hail.md) | bc is an applet written for hail | Decided. Amends rule 2 of D47 for this applet only |
| [D78](D078-a-build-by-tinygo-has-no-curl-and-no-wget.md) | A build by TinyGo has no curl and no wget | Decided. Amends D50, D64 and D76 for a build by TinyGo. Amended by D80 for the browser build. Amended by D89 for the builds that lack an applet |
| [D79](D079-hail-lists-its-applets-and-makes-and-removes-their-links.md) | hail lists its applets, and makes and removes their links | Decided. Amends D48 for the way that the links reach the disk |
| [D80](D080-curl-and-wget-use-the-function-fetch-in-the-browser-build.md) | curl and wget use the function fetch in the browser build | Decided. Amends D50, D64 and D78 for the browser build |
| [D81](D081-wget-keeps-its-secrets-from-another-origin.md) | wget keeps its secrets from another origin | Decided. Amends D51 for wget only |
| [D82](D082-a-name-sends-no-control-character-to-a-terminal.md) | A name of a file sends no control character to a terminal | Decided. Amends D51 for the applets ar, cpio and more |
| [D83](D083-hail-holds-the-authorities-of-mozilla-for-a-system-with-none.md) | hail holds the authorities of Mozilla for a system with none | Decided |
| [D84](D084-patch-reads-context-and-normal-diffs.md) | patch reads context and normal diffs | Decided. Amends D47 for the scope of patch |
| [D85](D085-a-pushed-tag-publishes-the-release.md) | A pushed tag publishes the release | Decided. Amends D61 for the draft release |
| [D86](D086-the-package-regex-is-a-module-of-its-own.md) | The package regex is a module of its own | Decided. Amended by D120 |
| [D87](D087-whois-asks-iana-for-the-server.md) | whois asks IANA for the server | Decided |
| [D88](D088-mtr-is-an-applet-that-sends-icmp-only.md) | mtr is an applet that sends ICMP only | Decided |
| [D89](D089-dig-drill-and-nslookup-read-dns-with-the-module-dns-of-miekg.md) | dig, drill and nslookup read DNS with the module dns of miekg | Decided. Amends D78 for the builds that lack an applet |
| [D90](D090-an-applet-runs-on-every-system-where-the-work-is-straightforward.md) | An applet runs on every system where the work is straightforward | Decided. Amends D47 for the systems other than Linux |
| [D91](D091-btop-is-an-applet-that-shows-the-system-without-gpus.md) | btop is an applet that shows the system without GPUs | Decided |
| [D93](D093-nmap-is-a-small-scanner-that-takes-nothing-from-nmap.md) | nmap is a small scanner that takes nothing from Nmap | Decided |
| [D94](D094-tmux-is-a-guest-on-the-port-in-pure-go.md) | tmux is a guest on the port in pure Go | Decided. Superseded by D96 |
| [D95](D095-each-command-builds-as-a-standalone-binary-from-cmd.md) | Each command builds as a standalone binary from cmd | Decided. Amends D50. Amends D52. Amends D54 |
| [D96](D096-the-port-of-tmux-is-part-of-hail.md) | The port of tmux is part of hail | Decided. Supersedes D94. Amends D105, D106, D109 and D113 |
| [D97](D097-tmux-is-ported-to-pure-go-and-works-the-same-on-every-system.md) | tmux is ported to pure Go and works the same on every system | Decided |
| [D98](D098-the-plan-comes-before-the-code-of-the-port.md) | The plan comes before the code of the port | Decided |
| [D99](D099-the-port-starts-from-master-and-moves-to-3-9.md) | The port starts from master and moves to 3.9 | Decided |
| [D100](D100-the-port-copies-the-behavior-of-tmux-not-its-code.md) | The port copies the behavior of tmux, not its code | Decided |
| [D101](D101-the-ledger-has-a-line-for-each-upstream-commit.md) | The ledger has a line for each upstream commit | Decided |
| [D102](D102-one-goroutine-owns-the-state-of-a-server.md) | One goroutine owns the state of a server | Decided |
| [D103](D103-the-client-and-the-server-speak-the-protocol-of-tmux.md) | The client and the server speak the protocol of tmux | Decided |
| [D104](D104-the-regression-scripts-of-tmux-are-the-gate-of-the-port.md) | The regression scripts of tmux are the gate of the port | Decided |
| [D105](D105-ci-tests-linux-and-windows-and-the-other-systems-are-tested-by-hand.md) | CI tests Linux and Windows, and the other systems are tested by hand | Decided. Amended by D96 |
| [D106](D106-tmux-gives-hail-an-entry-point-and-does-not-import-hail.md) | tmux gives hail an entry point and does not import hail | Decided. Amended by D96 and D113 |
| [D107](D107-the-port-keeps-the-notices-of-tmux.md) | The port keeps the notices of tmux | Decided |
| [D108](D108-c-tmux-on-linux-is-the-reference-on-every-system.md) | C tmux on Linux is the reference on every system | Decided |
| [D109](D109-the-port-keeps-to-the-dependencies-of-tmux.md) | The port keeps to the dependencies of tmux | Decided. Amended by D96 |
| [D110](D110-windows-runs-shell-commands-with-sh-and-opens-powershell.md) | Windows runs shell commands with sh and opens PowerShell | Decided |
| [D111](D111-the-port-does-not-build-with-tinygo.md) | The port does not build with TinyGo | Decided |
| [D112](D112-the-first-server-supports-systemd-and-utempter.md) | The first server supports systemd and utempter | Decided |
| [D113](D113-tmux-imports-the-regular-expressions-of-hail.md) | tmux imports the regular expressions of hail | Decided. Amends D106. Amended by D96 |
| [D114](D114-tmux-reads-its-command-line-with-ox.md) | tmux reads its command line with ox | Decided |
| [D115](D115-a-client-on-windows-is-an-xterm-256color-by-default.md) | A client on Windows is an xterm-256color by default | Decided |
| [D116](D116-hail-keeps-its-history-and-its-state-in-the-state-directory.md) | hail keeps its history and its state in the state directory | Decided |
| [D117](D117-gpgv-has-a-small-reader-of-openpgp-of-its-own.md) | gpgv has a small reader of OpenPGP of its own | Decided |
| [D118](D118-the-option-hailapplets-runs-an-applet-before-a-program-on-path.md) | The option hailapplets runs an applet before a program on PATH | Decided. Amends D48 and D76 |
| [D120](D120-a-search-that-passes-its-limit-is-an-error.md) | A search that passes its limit is an error | Decided. Amends D86 |
| [D121](D121-one-function-finds-the-local-time-zone.md) | One function finds the local time zone | Decided |
| [D122](D122-perl-starts-programs-on-windows-through-hail.md) | Perl starts programs on Windows through hail | Decided |
| [D124](D124-git-is-a-thin-command-line-over-go-git.md) | git is a thin command line over go-git | Decided |
| [D125](D125-hail-carries-the-names-of-devices-for-a-system-with-no-list.md) | hail carries the names of devices for a system with no list | Decided |
| [D127](D127-a-child-enters-namespaces-between-a-raw-clone-and-execve.md) | A child enters namespaces between a raw clone and execve | Decided. Amends D24 and D57 |
| [D128](D128-hail-tells-a-copy-of-itself-which-signals-it-ignores.md) | hail tells a copy of itself which signals it ignores | Decided |
| [D129](D129-lscpu-carries-its-own-table-of-the-processors-of-arm.md) | lscpu carries its own table of the processors of ARM | Decided |
| [D130](D130-hail-manual-shows-a-manual-that-hail-holds.md) | hail --manual=NAME shows a manual that hail holds | Decided |
| [D131](D131-an-applet-on-windows-is-on-an-xterm-256color-by-default.md) | An applet on Windows is on an xterm-256color by default | Decided |
| [D132](D132-hail-writes-numbers-as-the-locale-of-the-user-does.md) | hail writes numbers as the locale of the user does | Decided. Amends D41 |
| [D133](D133-a-signal-removes-the-files-that-an-applet-did-not-finish.md) | A signal removes the files that an applet did not finish | Decided |
| [D134](D134-the-host-tells-the-changes-of-files.md) | The host tells the changes of files | Proposed |
