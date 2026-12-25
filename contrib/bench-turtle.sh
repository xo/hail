#!/usr/bin/env bash
# Measure some common commands under the programs of the host, hail and
# turtlebox (docs/TURTLE.md).
#
#   contrib/bench-turtle.sh HAIL TURTLEBOX [RUNS]
#
# HAIL and TURTLEBOX are the two binaries. Everything runs in a container of
# podman, with no network, no folder of the host that it can write to, and no
# home folder. The programs of the host come from its /usr, which the
# container reads. Python makes the inputs in memory, and starts each command
# RUNS times, 5 by default.
#
# Each line gives the shortest time of each program in milliseconds, and says
# "other" when the output differs from that of the host.
set -euo pipefail

[ $# -ge 2 ] || {
	echo "usage: bench-turtle.sh HAIL TURTLEBOX [RUNS]" >&2
	exit 2
}
hail=$(realpath "$1")
turtle=$(realpath "$2")
runs=${3:-5}

podman run --rm -i --network none --read-only --cap-drop all \
	--security-opt no-new-privileges --memory 6g --pids-limit 2048 \
	--tmpfs /tmp:rw,exec,size=3g -v /usr:/usr:ro \
	-v "$hail:/box/hail:ro" -v "$turtle:/box/turtlebox:ro" \
	docker.io/library/ubuntu:24.04 python3 -I - "$runs" << 'EOF'
import hashlib, os, random, subprocess, sys, time

random.seed(1)
os.makedirs('/tmp/d')
os.chdir('/tmp/d')
letters = 'abcdefghijklmnopqrstuvwxyz'
words = [''.join(random.choice(letters) for _ in range(random.randint(2, 10)))
         for _ in range(20000)]


def text(path, mb):
    n = 0
    with open(path, 'w') as f:
        while n < mb << 20:
            b = ''.join(' '.join(random.choice(words) for _ in range(random.randint(3, 12))) + '\n'
                        for _ in range(5000))
            f.write(b)
            n += len(b)


text('t', 100)
text('m', 20)
with open('n', 'w') as f:
    for _ in range(2000000):
        f.write('%d\n' % random.randint(0, 10**9))
with open('csv', 'w') as f:
    for i in range(1500000):
        f.write('%d,%s,%s,%d\n' % (i, random.choice(words), random.choice(words), random.randint(0, 9999)))
env = {'LC_ALL': 'C', 'PATH': '/usr/bin', 'TZ': 'UTC'}
subprocess.run('sort m > ms; gzip -k m; cp m m2; echo x >> m2', shell=True, env=env, check=True)
for i in range(200):
    os.makedirs('tree/%d' % i)
    for j in range(100):
        with open('tree/%d/%d' % (i, j), 'w') as f:
            f.write('x' * random.randint(0, 2000))

commands = [
    ('start-up: `true`', 'true'),
    ('`cat`, 100 MB', 'cat t'),
    ('`wc`, 100 MB', 'wc t'),
    ('`wc -l`, 100 MB', 'wc -l t'),
    ('`sort`, 20 MB', 'sort m'),
    ('`sort -n`, 2 million numbers', 'sort -n n'),
    ('`uniq -c`, 20 MB', 'uniq -c ms'),
    ('`grep` for a word, 100 MB', 'grep qzx t'),
    ("`grep -E '^[a-f]+.*xyz$'`, 100 MB", 'grep -E ^[a-f]+.*xyz$ t'),
    ('`sed s/ab/X/g`, 20 MB', 'sed s/ab/X/g m'),
    ('`cut -d, -f2`, 1.5 million lines', 'cut -d, -f2 csv'),
    ('`tr a-z A-Z`, 100 MB', 'tr a-z A-Z <t'),
    ('`sha256sum`, 100 MB', 'sha256sum t'),
    ('`md5sum`, 100 MB', 'md5sum t'),
    ('`base64`, 100 MB', 'base64 t'),
    ('`gzip`, 20 MB', 'gzip -c m'),
    ('`gunzip`, 20 MB', 'gunzip -c m.gz'),
    ('`tail -n 1000000`, 100 MB', 'tail -n 1000000 t'),
    ('`od`, 20 MB', 'od m'),
    ('`seq 10000000`', 'seq 10000000'),
    ("`find -name '1*'`, 20,000 files", 'find tree -name 1*'),
    ('`du -s`, 20,000 files', 'du -s tree'),
    ('`tar -c`, 20,000 files', 'tar -cf - tree'),
    ('`diff`, 20 MB, one line differs', 'diff m m2'),
]
tools = {
    'host': lambda a: ['/usr/bin/' + a[0]] + a[1:],
    'hail': lambda a: ['/box/hail', '--applet=' + a[0]] + a[1:],
    'turtlebox': lambda a: ['/box/turtlebox'] + a,
}


def run(argv, stdin):
    with open('/tmp/out', 'wb') as out, open(stdin or '/dev/null', 'rb') as src:
        start = time.perf_counter()
        subprocess.run(argv, stdin=src, stdout=out, stderr=subprocess.DEVNULL, env=env)
        return time.perf_counter() - start


print('| Command | ' + ' | '.join(tools) + ' |')
print('| --- |' + ' --- |' * len(tools))
for name, command in commands:
    args, stdin, want, row = command.split(), None, None, [name]
    if args[-1].startswith('<'):
        stdin = args.pop()[1:]
    for argv in tools.values():
        best = min(run(argv(args), stdin) for _ in range(int(sys.argv[1]) * (4 if name.startswith('start') else 1)))
        with open('/tmp/out', 'rb') as f:
            got = f.read()
        if args[0] == 'find':
            got = b'\n'.join(sorted(got.split(b'\n')))
        got = hashlib.sha256(got).digest()
        want = want or got
        row.append(f'{best * 1000:.0f}' + ('' if got == want else ' other'))
    print('| ' + ' | '.join(row) + ' |', flush=True)
EOF
