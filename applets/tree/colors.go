package tree

import (
	"io"
	"io/fs"
	"strings"
)

// colors holds the colors of LS_COLORS or TREE_COLORS.
type colors struct {
	// types holds the codes by the keys of two letters, such as "di".
	types map[string]string
	// exts holds the codes of the patterns *SUFFIX, in order.
	exts []ext
}

// ext is one pattern *SUFFIX of the colors.
type ext struct {
	suffix, code string
}

// defaultColors holds the colors of tree when LS_COLORS and TREE_COLORS
// are empty or unset. They are what tree 2.3.2 gave on 2026-12-06.
const defaultColors = "no=00:fi=00:di=01;34:ln=01;36:pi=40;33:so=01;35:bd=40;33;01:cd=40;33;01:or=40;31;01:ex=01;32:" +
	"*.bat=01;32:*.btm=01;32:*.cmd=01;32:*.com=01;32:*.exe=01;32:" +
	"*.arj=01;31:*.bz2=01;31:*.deb=01;31:*.gz=01;31:*.lzh=01;31:*.rpm=01;31:*.tar=01;31:*.taz=01;31:" +
	"*.tbz=01;31:*.tbz2=01;31:*.tgz=01;31:*.z=01;31:*.Z=01;31:*.zip=01;31:*.zoo=01;31:" +
	"*.asf=01;35:*.avi=01;35:*.bmp=01;35:*.flac=01;35:*.gif=01;35:*.jpeg=01;35:*.jpg=01;35:" +
	"*.m2v=01;35:*.mov=01;35:*.mp3=01;35:*.mpeg=01;35:*.mpg=01;35:*.ogg=01;35:*.ppm=01;35:" +
	"*.rm=01;35:*.tga=01;35:*.tif=01;35:*.wav=01;35:*.wmv=01;35:*.xbm=01;35:*.xpm=01;35"

// chooseColors returns the colors of the run, or nil when tree does not
// color. These are the rules of tree 2.3.2 on the host:
//
//   - tree never colors when TERM is unset, and any value of TERM will do.
//   - The colors come from TREE_COLORS when it is set, even empty, and
//     else from LS_COLORS.
//   - -C colors and wins over -n. With -C, CLICOLOR_FORCE or CLICOLOR set
//     to any value, empty colors are the colors of tree.
//   - Without -C, tree colors when the colors are not empty, -n is not
//     given, NO_COLOR is unset or empty, and CLICOLOR_FORCE is set or the
//     standard output is a terminal, even with -o.
func (t *tree) chooseColors(out io.Writer) *colors {
	env := t.inv.Env
	if _, ok := env.Lookup("TERM"); !ok {
		return nil
	}
	if t.o.json || t.o.xml || t.o.html {
		return nil
	}
	spec, ok := env.Lookup("TREE_COLORS")
	if !ok {
		spec = env.Get("LS_COLORS")
	}
	_, force := env.Lookup("CLICOLOR_FORCE")
	_, cli := env.Lookup("CLICOLOR")
	if spec == "" && (t.o.colorOn || force || cli) {
		spec = defaultColors
	}
	on := t.o.colorOn
	if !on && !t.o.colorOff && env.Get("NO_COLOR") == "" {
		on = spec != "" && (force || t.inv.IsTerminal(1))
	}
	if !on {
		return nil
	}
	return parseColors(spec)
}

// parseColors reads the colors of the value spec of LS_COLORS.
func parseColors(spec string) *colors {
	c := &colors{types: make(map[string]string)}
	for _, f := range strings.Split(spec, ":") {
		key, code, ok := strings.Cut(f, "=")
		if !ok {
			continue
		}
		if s, ok := strings.CutPrefix(key, "*"); ok {
			c.exts = append(c.exts, ext{s, code})
			continue
		}
		c.types[key] = code
	}
	return c
}

// of returns the code of the color of n, or of the target of its link
// when target is true. It returns "" for no color.
func (c *colors) of(n *node, target bool) string {
	if c == nil {
		return ""
	}
	if n.virtual {
		if n.dir {
			return c.types["di"]
		}
		return c.file(n.name, 0)
	}
	fi := n.fi
	name := n.name
	if target {
		fi = n.tfi
		name = n.link
		if fi == nil {
			if code, ok := c.types["mi"]; ok {
				return code
			}
			return c.types["no"]
		}
	}
	if fi == nil {
		return c.types["no"]
	}
	m := fi.Mode()
	switch {
	case m&fs.ModeSymlink != 0:
		if code, ok := c.types["or"]; ok && n.tfi == nil {
			return code
		}
		code := c.types["ln"]
		switch {
		case code != "target":
			return code
		case n.tfi == nil:
			return ""
		}
		// ln=target colors a link as its target.
		return c.mode(n.tfi.Mode(), n.link)
	}
	return c.mode(m, name)
}

// mode returns the code of the color of a file that is not a link, with
// the mode m and the name name.
func (c *colors) mode(m fs.FileMode, name string) string {
	switch {
	case m.IsDir():
		// A sticky folder that others can write takes tw, then ow. A
		// sticky folder that others cannot write takes st.
		sticky, other := m&fs.ModeSticky != 0, m&0o002 != 0
		if code, ok := c.types["tw"]; ok && sticky && other {
			return code
		}
		if code, ok := c.types["ow"]; ok && other {
			return code
		}
		if code, ok := c.types["st"]; ok && sticky && !other {
			return code
		}
		return c.types["di"]
	case m&fs.ModeNamedPipe != 0:
		return c.types["pi"]
	case m&fs.ModeSocket != 0:
		return c.types["so"]
	case m&fs.ModeCharDevice != 0:
		return c.types["cd"]
	case m&fs.ModeDevice != 0:
		return c.types["bd"]
	}
	return c.file(name, m)
}

// file returns the code of a regular file with the name name and the mode
// m. su and sg come before ex, and a file that no other key names takes
// fi, and no color without it.
func (c *colors) file(name string, m fs.FileMode) string {
	if code, ok := c.types["su"]; ok && m&fs.ModeSetuid != 0 {
		return code
	}
	if code, ok := c.types["sg"]; ok && m&fs.ModeSetgid != 0 {
		return code
	}
	if m&0o111 != 0 {
		if code, ok := c.types["ex"]; ok {
			return code
		}
	}
	for _, e := range c.exts {
		if strings.HasSuffix(name, e.suffix) {
			return e.code
		}
	}
	return c.types["fi"]
}

// wrap returns the text s in the color code.
func (c *colors) wrap(code, s string) string {
	if c == nil || code == "" {
		return s
	}
	lc, ok := c.types["lc"]
	if !ok {
		lc = "\x1b["
	}
	rc, ok := c.types["rc"]
	if !ok {
		rc = "m"
	}
	ec, ok := c.types["ec"]
	if !ok {
		rs, ok := c.types["rs"]
		if !ok {
			rs = "0"
		}
		ec = lc + rs + rc
	}
	return lc + code + rc + s + ec
}
