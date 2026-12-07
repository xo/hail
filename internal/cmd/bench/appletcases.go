//go:build unix

package main

import (
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// compareMode says how the output of a build is compared with the output
// of the reference.
type compareMode int

const (
	// compareBytes compares the bytes of the standard output.
	compareBytes compareMode = iota
	// compareSorted compares the sorted lines of the standard output, for a
	// program that writes files in the order that the folder gives them.
	compareSorted
	// compareSize does not compare the output, and gives its size as a
	// share of the size of the output of the reference, for a compressor.
	compareSize
	// compareNone does not compare the output, which is random.
	compareNone
)

// appletCase is one benchmark of an applet: the applet, its arguments and
// its input. The Go build, the TinyGo build and the reference run it on
// the same input.
type appletCase struct {
	// family groups the cases in the tables, such as "text" or "hashes".
	family string
	// applet names the applet, the folder under applets/cmd.
	applet string
	// label describes the case in the table.
	label string
	// args are the arguments, without the name of the program. {name}
	// stands for the path of the input name.
	args []string
	// stdin names the input on the standard input, or is "" for /dev/null.
	stdin string
	// ref names the reference, when it is not the program of the same name
	// on the path. refArgs are its arguments, when they differ from args.
	ref     string
	refArgs []string
	// env holds more variables of the environment, as name=value.
	env []string
	// copyIn names an input that is copied into the work folder before each
	// run, for a program that changes its input. The copy is not timed.
	copyIn string
	// compare says how the output is compared.
	compare compareMode
	// tree is set when the case writes files in the work folder, which are
	// compared too.
	tree bool
}

// id returns the name of the case, as family/applet label, for --run.
func (c appletCase) id() string {
	return c.family + "/" + c.applet + " " + c.label
}

// inputs returns the names of the inputs that the case reads.
func (c appletCase) inputs() []string {
	var names []string
	add := func(name string) {
		if name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	add(c.stdin)
	add(c.copyIn)
	for _, a := range append(slices.Clone(c.args), c.refArgs...) {
		for _, m := range placeholder.FindAllStringSubmatch(a, -1) {
			add(m[1])
		}
	}
	return names
}

// refPath returns the path of the reference. It looks in the folders of
// the system before the path, so that a program of the same name in a
// folder of the user does not hide it. It returns "" when the reference
// is missing.
func (c appletCase) refPath() string {
	name := c.ref
	if name == "" {
		name = c.applet
	}
	for _, dir := range []string{"/usr/bin", "/bin", "/usr/sbin", "/sbin"} {
		path := filepath.Join(dir, name)
		if p, err := exec.LookPath(path); err == nil {
			return p
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
	}
	return ""
}

// bc returns a case of the applet that the first of args names, in the
// family, with the label that the arguments make.
func bc(family string, args ...string) appletCase {
	label := strings.Join(args, " ")
	label = placeholder.ReplaceAllString(label, "$1")
	label = strings.NewReplacer("\t", `\t`, "\n", `\n`).Replace(label)
	return appletCase{family: family, applet: args[0], label: label, args: args[1:]}
}

// in returns c with the input name on the standard input.
func (c appletCase) in(name string) appletCase {
	c.stdin = name
	c.label += " < " + name
	return c
}

// cmp returns c with the compare mode m.
func (c appletCase) cmp(m compareMode) appletCase {
	c.compare = m
	return c
}

// files returns c with the work folder compared too.
func (c appletCase) files() appletCase {
	c.tree = true
	return c
}

// copied returns c with the input name copied into the work folder.
func (c appletCase) copied(name string) appletCase {
	c.copyIn = name
	return c
}

// withRef returns c with the reference name and its arguments.
func (c appletCase) withRef(name string, args ...string) appletCase {
	c.ref, c.refArgs = name, args
	return c
}

// withEnv returns c with more variables of the environment.
func (c appletCase) withEnv(env ...string) appletCase {
	c.env = append(slices.Clone(c.env), env...)
	c.label = strings.Join(env, " ") + " " + c.label
	return c
}

// appletCases returns the cases of the applets. The inputs are in
// inputs.go: words and table hold 100 MB of text, random 100 MB of random
// bytes, and tree 100000 files in 1000 folders.
func appletCases() []appletCase {
	const text, hashes, compress, files, other = "text filters", "hashes and encodings", "compressors and archives", "files and trees", "other"
	return []appletCase{
		bc(text, "cat", "{words}"),
		bc(text, "cat", "-n", "{words}"),
		bc(text, "cat", "-A", "{random-10m}"),
		bc(text, "wc", "{words}"),
		bc(text, "wc", "-l", "{words}"),
		bc(text, "wc", "-w", "{words}"),
		bc(text, "wc", "-L", "{words}"),
		bc(text, "wc", "-m", "{words}").withEnv("LC_ALL=C.UTF-8"),
		bc(text, "sort", "{words}"),
		bc(text, "sort", "{words-10m}"),
		bc(text, "sort", "--parallel=1", "{words}"),
		bc(text, "sort", "-u", "{words}"),
		bc(text, "sort", "-r", "{words-10m}"),
		bc(text, "sort", "-f", "{words-10m}"),
		bc(text, "sort", "-n", "{numbers}"),
		bc(text, "sort", "-k2", "{words-10m}"),
		bc(text, "sort", "-t", "\t", "-k3,3n", "{table}"),
		bc(text, "sort", "-t", "\t", "-k3,3g", "{table-10m}"),
		bc(text, "sort", "-t", "\t", "-k2,2", "-k1,1n", "{table-10m}"),
		bc(text, "sort", "-t", "\t", "-k6,6", "-k5,5nr", "{table-10m}"),
		bc(text, "sort", "-s", "-k2,2", "{words-10m}"),
		bc(text, "sort", "-h", "{sizes}"),
		bc(text, "sort", "-c", "{sorted}"),
		bc(text, "sort", "-m", "{keys-a}", "{keys-b}"),
		bc(text, "sort", "{words-10m}").withEnv("LC_ALL=C.UTF-8"),
		bc(text, "uniq", "{sorted}"),
		bc(text, "uniq", "-c", "{sorted}"),
		bc(text, "uniq", "-d", "{sorted}"),
		bc(text, "uniq", "-i", "-u", "{sorted}"),
		bc(text, "cut", "-f2,4", "{table}"),
		bc(text, "cut", "-c1-20", "{words}"),
		bc(text, "cut", "-d", " ", "-f2-4", "{words}"),
		bc(text, "cut", "-b", "5-", "{words}"),
		bc(text, "tr", "a-z", "A-Z").in("words"),
		bc(text, "tr", "-d", "aeiou").in("words"),
		bc(text, "tr", "-s", "a-z").in("words"),
		bc(text, "tr", "-cd", "a-z\n").in("words"),
		bc(text, "grep", "-F", "zqx", "{words}"),
		bc(text, "grep", "-c", "the", "{words}"),
		bc(text, "grep", "-v", "a", "{words}"),
		bc(text, "grep", "-i", "-c", "abc", "{words}"),
		bc(text, "grep", "-w", "-c", "pa", "{words}"),
		bc(text, "grep", "-o", "q[a-z]*", "{words-10m}"),
		bc(text, "grep", "-E", "-c", "ab[cd]+e", "{words}"),
		bc(text, "grep", "-E", "-c", "^[a-z]+ [0-9]+ ", "{words}"),
		bc(text, "grep", "-c", "\\(ab\\).*\\1", "{words-10m}"),
		bc(text, "grep", "-F", "-c", "-f", "{patterns}", "{words}"),
		bc(text, "grep", "-c", "abc").withEnv("LC_ALL=C.UTF-8").in("words"),
		bc(text, "head", "-n", "1000000", "{words}"),
		bc(text, "head", "-c", "50000000", "{words}"),
		bc(text, "head", "-n", "-1000", "{words}"),
		bc(text, "tail", "-n", "1000000", "{words}"),
		bc(text, "tail", "-n", "+2", "{words}"),
		bc(text, "tail", "-n", "1000").in("words"),
		bc(text, "tac", "{words}"),
		bc(text, "tac", "-s", " ", "{words-10m}"),
		bc(text, "tac", "-r", "-s", "[0-9][0-9]*", "{words-1m}"),
		bc(text, "tac", "-r", "-s", "[0-9][0-9]*", "{words-10m}"),
		bc(text, "nl", "{words}"),
		bc(text, "nl", "-ba", "-nrz", "{words}"),
		bc(text, "paste", "{words}", "{table}"),
		bc(text, "paste", "-d", ",", "-s", "{words-10m}"),
		bc(text, "join", "{keys-a}", "{keys-b}"),
		bc(text, "join", "-v1", "{keys-a}", "{keys-b}"),
		bc(text, "comm", "{keys-a}", "{keys-b}"),
		bc(text, "comm", "-12", "{keys-a}", "{keys-b}"),
		bc(text, "fold", "-w", "40", "{words}"),
		bc(text, "fold", "-s", "-w", "60", "{words}"),
		bc(text, "fmt", "{words-10m}"),
		bc(text, "expand", "{table}"),
		bc(text, "unexpand", "-a", "{expanded}"),
		bc(text, "rev", "{words}"),
		bc(text, "pr", "{words-10m}"),
		bc(text, "ptx", "{words-1m}"),
		bc(text, "tsort", "{edges}"),
		bc(text, "dos2unix").in("crlf"),
		bc(text, "unix2dos").in("words"),
		bc(text, "strings", "{random}"),
		bc(text, "shuf", "{words}").cmp(compareSize),

		bc(hashes, "md5sum", "{random}"),
		bc(hashes, "sha1sum", "{random}"),
		bc(hashes, "sha224sum", "{random}"),
		bc(hashes, "sha256sum", "{random}"),
		bc(hashes, "sha384sum", "{random}"),
		bc(hashes, "sha512sum", "{random}"),
		bc(hashes, "b2sum", "{random}"),
		bc(hashes, "cksum", "{random}"),
		bc(hashes, "cksum", "-a", "sha256", "{random}"),
		bc(hashes, "sum", "{random}"),
		bc(hashes, "sum", "-s", "{random}"),
		bc(hashes, "md5sum", "-c", "--quiet", "{tree.md5}"),
		bc(hashes, "base64", "{random}"),
		bc(hashes, "base64", "-d", "{random.b64}"),
		bc(hashes, "base32", "{random}"),
		bc(hashes, "base32", "-d", "{random.b32}"),
		bc(hashes, "basenc", "--base16", "{random-10m}"),
		bc(hashes, "basenc", "--z85", "{random-10m}"),
		bc(hashes, "od", "{random-10m}"),
		bc(hashes, "od", "-An", "-tx1", "{random-10m}"),
		bc(hashes, "od", "-c", "{random-10m}"),
		bc(hashes, "od", "-tx4z", "{random-10m}"),
		bc(hashes, "xxd", "{random-10m}"),
		bc(hashes, "xxd", "-p", "{random-10m}"),
		bc(hashes, "xxd", "-r", "{random-10m.xxd}"),
		bc(hashes, "hexdump", "-C", "{random-10m}"),
		bc(hashes, "hexdump", "{random-10m}"),
		bc(hashes, "hd", "{random-10m}").withRef("hexdump", "-C", "{random-10m}"),

		bc(compress, "gzip", "-c", "{words}").cmp(compareSize),
		bc(compress, "gzip", "-1", "-c", "{words}").cmp(compareSize),
		bc(compress, "gzip", "-9", "-c", "{words-10m}").cmp(compareSize),
		bc(compress, "gzip", "-c", "{random}").cmp(compareSize),
		bc(compress, "gzip", "-d", "-c", "{words.gz}"),
		bc(compress, "gunzip", "-c", "{words.gz}"),
		bc(compress, "zcat", "{words.gz}"),
		bc(compress, "gzip", "-t", "{words.gz}"),
		bc(compress, "bunzip2", "-c", "{words.bz2}"),
		bc(compress, "bzcat", "{words.bz2}"),
		bc(compress, "unxz", "-c", "{words.xz}"),
		bc(compress, "xzcat", "{words.xz}"),
		bc(compress, "lzcat", "{words.lzma}"),
		bc(compress, "unlzma", "-c", "{words.lzma}"),
		bc(compress, "tar", "-cf", "-", "--sort=name", "--owner=0", "--group=0", "--numeric-owner", "-C", "{tree}", ".").cmp(compareSize),
		bc(compress, "tar", "-tf", "{tree.tar}"),
		bc(compress, "tar", "-tvf", "{tree.tar}"),
		bc(compress, "tar", "-xf", "{tree.tar}").files(),
		bc(compress, "tar", "-czf", "-", "-C", "{tree}", "d0").cmp(compareSize),

		bc(files, "cp", "{words}", "copy").files(),
		bc(files, "cp", "-r", "{tree}", "copy").files(),
		bc(files, "cp", "-a", "{tree}", "copy").files(),
		bc(files, "du", "-s", "{tree}"),
		bc(files, "du", "{tree}").cmp(compareSorted),
		bc(files, "du", "-a", "{tree}").cmp(compareSorted),
		bc(files, "find", "{tree}").cmp(compareSorted),
		bc(files, "find", "{tree}", "-name", "*7*").cmp(compareSorted),
		bc(files, "find", "{tree}", "-type", "f", "-size", "+1k").cmp(compareSorted),
		bc(files, "find", "{tree}", "-newer", "{words}", "-o", "-empty").cmp(compareSorted),
		bc(files, "ls", "-lR", "{tree}"),
		bc(files, "ls", "-R", "{tree}"),
		bc(files, "ls", "-l", "{flat}"),
		bc(files, "ls", "-t", "{flat}"),
		bc(files, "ls", "{flat}"),
		bc(files, "rm", "-r", "tree").copied("tree").files(),
		bc(files, "chmod", "-R", "go-r", "tree").copied("tree").files(),
		bc(files, "diff", "{words}", "{words-mod}"),
		bc(files, "diff", "-u", "{words-10m}", "{words}"),
		bc(files, "cmp", "{random}", "{random-mod}"),
		bc(files, "cmp", "-l", "{random}", "{random-mod}"),
		bc(files, "patch", "-s", "-i", "{words.udiff}", "words").copied("words").files(),
		bc(files, "dd", "if={random}", "of=out", "bs=1M").files(),
		bc(files, "dd", "if={random}", "bs=512"),
		bc(files, "split", "-l", "100000", "{words}").files(),
		bc(files, "split", "-b", "10M", "{random}").files(),
		bc(files, "csplit", "-s", "{words}", "/^zz/", "{*}").files(),
		bc(files, "tee", "copy").in("words").files(),
		bc(files, "shred", "-n", "1", "data").copied("random-10m"),
		bc(files, "xargs", "-n", "1000", "md5sum").in("tree.list"),
		bc(files, "tree", "{tree}"),

		bc(other, "seq", "10000000"),
		bc(other, "seq", "0", "0.1", "100000"),
		bc(other, "factor").in("numbers"),
		bc(other, "numfmt", "--to=iec").in("sizes"),
		bc(other, "numfmt", "--from=iec", "--to=si", "--field=1").in("sizes"),
	}
}
