package zstd

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// This file holds the names of the inputs and the outputs.

// link reports whether name is a symbolic link that zstd leaves out without
// -f.
func (p *prog) link(name string) bool {
	info, err := p.inv.Lstat(name)
	if err != nil || info.Mode()&fs.ModeSymlink == 0 {
		return false
	}
	to, err := p.inv.Stat(name)
	return err != nil || to.Mode()&fs.ModeNamedPipe == 0
}

// readList reads the names in the file name, one on each line, for
// --filelist. ok is false for a file that zstd does not read.
func (p *prog) readList(name string) (names []string, ok bool) {
	const limit = 50 << 20
	info, err := p.inv.Stat(name)
	if err != nil || !info.Mode().IsRegular() && info.Mode()&fs.ModeNamedPipe == 0 && !descriptorPipe(name) {
		return nil, false
	}
	f, err := p.inv.Open(name)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(&input{ctx: p.ctx, r: f}, limit))
	if err != nil || len(b) == 0 || len(b) == limit {
		return nil, false
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n"), true
}

// expand returns names with each directory replaced by the files in it, at
// any depth. The entries of a directory are in the order of their names.
func (p *prog) expand(names []string) []string {
	var out []string
	var parents []fs.FileInfo
	var add func(name string)
	add = func(name string) {
		info, err := p.inv.Stat(name)
		if name == stdinName || err != nil || !info.IsDir() {
			out = append(out, name)
			return
		}
		// A link can lead back to a directory above it.
		if slices.ContainsFunc(parents, func(d fs.FileInfo) bool { return vfs.SameFile(d, info) }) || p.ctx.Err() != nil {
			return
		}
		fsys, rel, err := p.inv.Resolve(name)
		if err != nil {
			return
		}
		entries, err := fs.ReadDir(fsys, rel)
		if err != nil {
			p.log(showErrors, "Cannot open directory '%s': %s\n", name, applet.ErrorText(err))
			return
		}
		parents = append(parents, info)
		for _, e := range entries {
			child := name + "/" + e.Name()
			if !p.o.followLinks && e.Type()&fs.ModeSymlink != 0 {
				p.log(showNormal, "Warning : %s is a symbolic link, ignoring\n", child)
				continue
			}
			add(child)
		}
		parents = parents[:len(parents)-1]
	}
	for _, name := range names {
		add(name)
	}
	return out
}

// join returns the path of name in the directory dir, as zstd writes it.
func join(dir, name string) string {
	if strings.HasSuffix(dir, "/") {
		return dir + name
	}
	return dir + "/" + name
}

// base returns the part of name after the last slash.
func base(name string) string {
	return name[strings.LastIndexByte(name, '/')+1:]
}

// trim returns name without a leading "./" or "/".
func trim(name string) string {
	return strings.TrimPrefix(strings.TrimPrefix(name, "./"), "/")
}

// parent returns the directory of the file name, as zstd finds it for
// --output-dir-mirror.
func parent(name string) string {
	name = strings.TrimRight(name, "/")
	if name == "" {
		return ""
	}
	i := strings.LastIndexByte(name, '/')
	if i < 0 {
		return "."
	}
	return name[:i]
}

// hasDots reports whether a part of name is "..".
func hasDots(name string) bool {
	return slices.Contains(strings.Split(name, "/"), "..")
}

// mirrorDirs makes the directories of the inputs in the directory of
// --output-dir-mirror, with the modes of the directories of the inputs.
func (p *prog) mirrorDirs() {
	var dirs []string
	for _, name := range p.files {
		if !hasDots(name) {
			dirs = append(dirs, parent(name))
		}
	}
	if len(dirs) == 0 {
		return
	}
	_ = p.mkdir(p.o.mirror, 0o755)
	slices.SortFunc(dirs, func(a, b string) int { return strings.Compare(trim(a), trim(b)) })
	for i, dir := range dirs {
		// The directories above the next one come with it.
		if i+1 < len(dirs) && inside(trim(dir), trim(dirs[i+1])) {
			continue
		}
		start := len(dir) - len(strings.TrimPrefix(dir, "./"))
		for j := start; j <= len(dir); j++ {
			if j < len(dir) && (dir[j] != '/' || j == start || dir[j-1] == '/') {
				continue
			}
			part := dir[:j]
			mode := fs.FileMode(0o755)
			switch info, err := p.inv.Stat(part); {
			case part == "":
			case err != nil:
				fmt.Fprintf(p.inv.Stderr, "zstd: failed to get DIR stats %s: %s\n", part, applet.ErrorText(err))
			case !info.IsDir():
				fmt.Fprintf(p.inv.Stderr, "zstd: expected directory: %s\n", part)
			default:
				mode = info.Mode()
			}
			if !p.mkdir(join(p.o.mirror, trim(part)), mode) {
				break
			}
		}
	}
}

// inside reports whether the directory name is dir or is inside it.
func inside(dir, name string) bool {
	rest, ok := strings.CutPrefix(name, dir)
	return ok && (rest == "" || rest[0] == '/')
}

// mkdir makes the directory name. ok is false after a message.
func (p *prog) mkdir(name string, mode fs.FileMode) (ok bool) {
	fsys, rel, err := p.inv.Resolve(name)
	if err == nil {
		err = vfs.Mkdir(fsys, rel, mode&(fs.ModePerm|fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky)&^p.inv.Umask)
	}
	if err != nil && !errors.Is(err, fs.ErrExist) {
		fmt.Fprintf(p.inv.Stderr, "zstd: failed to create DIR %s: %s\n", name, applet.ErrorText(err))
		return false
	}
	return true
}

// collide reports, with messages, whether two outputs of --output-dir-flat
// have one name.
func (p *prog) collide(names []string) bool {
	slices.Sort(names)
	found := false
	for i := 1; i < len(names); i++ {
		if names[i] == names[i-1] {
			p.log(showErrors, "zstd: %s: multiple input files map to the same output file name\n", names[i])
			found = true
		}
	}
	if found {
		p.log(showErrors, "zstd: no files were processed; --output-dir-mirror can preserve the input directory structure\n")
	}
	return found
}

// packedName returns the name of the compressed file for the input in, in
// the directory dir, or beside the input without dir.
func (p *prog) packedName(in, dir string) (string, bool) {
	if in == stdinName {
		return stdoutName, true
	}
	if dir != "" {
		in = join(dir, base(in))
	}
	return in + p.o.suffix, true
}

// The suffixes that zstd removes, and the list of them in a message.
var packedSuffixes = [...]string{".zst", ".tzst", ".zstd", ".gz", ".tgz", ".lzma", ".xz", ".txz", ".lz4", ".tlz4"}

const packedText = ".zst/.tzst/.gz/.tgz/.lzma/.xz/.txz/.lz4/.tlz4"

// plainName returns the name of the decompressed file for the input in, in
// the directory dir, or beside the input without dir. ok is false after a
// message.
func (p *prog) plainName(in, dir string) (name string, ok bool) {
	if in == stdinName {
		return stdoutName, true
	}
	i := strings.LastIndexByte(in, '.')
	if i <= 0 || !slices.Contains(packedSuffixes[:], in[i:]) {
		p.log(showErrors, "zstd: %s: unknown suffix (%s expected). Can't derive the output file name. "+
			"Specify it with -o dstFileName. Ignoring.\n", in, packedText)
		return "", false
	}
	name = in[:i]
	if dir != "" {
		name = join(dir, base(name))
	}
	if in[i+1] == 't' {
		name += ".tar"
	}
	return name, true
}

// compressedSuffixes holds the suffixes that --exclude-compressed leaves
// out, besides packedSuffixes.
const compressedSuffixes = " .7z .aa3 .aac .aar .ace .alac .ape .apk .apng .arc .archive .arj .ark .asf .avi .avif .ba .br .bz2" +
	" .cab .cdx .chm .cr2 .divx .dmg .dng .docm .docx .dotm .dotx .dsft .ear .eftx .emz .eot .epub .f4v .flac .flv" +
	" .gho .gif .gifv .gnp .iso .jar .jpeg .jpg .jxl .lz .lzh .m4a .m4v .mkv .mov .mp2 .mp3 .mp4 .mpa .mpc .mpe" +
	" .mpeg .mpg .mpl .mpv .msi .odp .ods .odt .ogg .ogv .otp .ots .ott .pea .png .pptx .qt .rar .s7z .sfx .sit" +
	" .sitx .sqx .svgz .swf .tbz2 .tib .tlz .vob .war .webm .webp .wma .wmv .woff .woff2 .wvl .xlsx .xpi .xps" +
	" .zip .zipx .zoo .zpaq "

// compressed reports whether name has the suffix of a compressed format.
func compressed(name string) bool {
	i := strings.LastIndexByte(name, '.')
	if i <= 0 {
		return false
	}
	ext := name[i:]
	if ext == ".zstd" || strings.Contains(ext, " ") {
		return false
	}
	return slices.Contains(packedSuffixes[:], ext) || strings.Contains(compressedSuffixes, " "+ext+" ")
}
