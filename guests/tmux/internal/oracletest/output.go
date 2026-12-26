package oracletest

import (
	"fmt"
	"math/rand/v2"
	"strings"
)

// Output makes random output of a program in a pane.
type Output struct{ *rand.Rand }

// Pick returns one of the texts.
func (r Output) Pick(list ...string) string { return list[r.IntN(len(list))] }

func (r Output) number() string {
	switch r.IntN(12) {
	case 0:
		return ""
	case 1:
		return "0"
	case 2:
		return r.Pick("255", "256", "9999", "65536", "2147483639", "2147483640", "2147483648", "99999999999")
	case 3:
		return r.Pick("1:2", ":", "4:3", "4:5", "4:0", "38:2:1:2:3", "38:2::1:2:3", "48:5:200", "58:2::9:8:7", "58:5:300", "1:2:3:4:5:6:7:8")
	case 4:
		return fmt.Sprint(r.IntN(300))
	}
	return fmt.Sprint(1 + r.IntN(12))
}

func (r Output) numbers(most int) string {
	list := make([]string, r.IntN(most+1))
	for i := range list {
		list[i] = r.number()
	}
	return strings.Join(list, ";")
}

func (r Output) text() string {
	switch r.IntN(8) {
	case 0:
		return r.Pick("é", "漢字", "👍", "👩\u200d🚀", "e\u0301", "\u3000", "🇩🇪", "ㄱ", "\u200d", "❤\ufe0f", "👍🏽")
	case 1:
		return r.Pick("\xc3", "\xf0\x9f", "\xff", "\x80", "\xe2\x82", "\xed\xa0\x80", "\xf0\x80\x80\x80")
	case 2:
		return strings.Repeat(r.Pick("x", " ", "lqk", "漢"), 1+r.IntN(30))
	}
	return r.Pick("a", "hello world", " ", "  ", "one two three", "tmux", "qqqxxx", "~!@#$%")
}

func (r Output) end() string { return r.Pick("\x1b\\", "\x1b\\", "\a", "\a", "\x18", "\x1b", "") }

func (r Output) colour() string {
	return r.Pick("red", "rgb:11/22/33", "#102030", "rgb:ffff/0000/8080", "?", "?", "none", "grey50", "cmy:0/1/0.5", "")
}

// privateModes holds every private mode that the parser knows, and a few more.
var privateModes = strings.Fields("1 3 6 7 12 25 47 1000 1001 1002 1003 1004 1005 1006 1047 1049 2004 2026 2031 8 1048 5")

func (r Output) command() string {
	switch r.IntN(20) {
	case 0:
		return r.Pick("0", "2", "", "00", "4294967296") + ";" + r.Pick("title", "", "#(id) x", "t\xc3\xa9", "bad\xff", "a\\b", "#{pane_id}")
	case 1, 2:
		s := "4"
		for range 1 + r.IntN(3) {
			s += ";" + r.Pick("1", "2", "255", "256", "-1", "", " 3", "+4", "x", "99999999999999999999") + ";" + r.colour()
		}
		return s
	case 3:
		return "7;" + r.Pick("file:///tmp", "", "/x y", "\xff", "file://h/a#(b)")
	case 4, 5:
		return "8;" + r.Pick("", "id=a", "id=b:x=y", "id=a:id=b", "id=", "x", "id=a:id=") + r.Pick(";", ";", ";", "", ":") + r.Pick("", "", "http://a", "http://b;c", "\xffz")
	case 6:
		return "9;" + r.Pick("4;", "4;", "4", "9;", "5;") + r.Pick("0", "1;50", "2;100", "3;7", "4", "5;1", "1;101", "1;", "1;x", "1;0099", "", ";", "/tmp/a b", "\"/q\"", "\"", "/\xc3\xa9~_-.", "rel")
	case 7, 8:
		return r.Pick("10", "11", "12") + ";" + r.colour()
	case 9:
		return "104" + r.Pick("", ";", ";1", ";1;2;255", ";256", ";x", ";;", ";-1", "; 2", ";1;x;2")
	case 10:
		return r.Pick("110", "111", "112") + r.Pick("", ";", ";x")
	case 11, 12, 13:
		return "133;" + r.Pick("A", "A;k=s", "N;aid=1;k=c;x", "P;k=i", "P;k=ss;k=s", "B", "I", "C", "D", "D;0", "D;1", "D;256", "D;-1", "D;x",
			"D;", "D;=1", "D;1=2", "D;;3", "D;3;x=1", "D; 7", "D;+8", "D;9 ", "C;cmdline_url=ls%20-l", "C;x;cmdline_url=a%5cb", "C;cmdline_url=%", "C;cmdline_url=%00",
			"C;cmdline_url=%2", "C;cmdline_url=%zz", "C;cmdline_url=", "C;cmdline_url=%ff", "C;cmdline_url=%23%28x", "C;cmdline=a", "Cx", "", "Z", "AA")
	case 14, 15, 16:
		return "52;" + r.Pick("c", "", "p", "ccq", "xyz", "s0", "c;") + r.Pick(";", ";", ";", "") +
			r.Pick("?", "?", "SGVsbG8=", "SGVsbG8", "SGVs bG8=", "SGVsbG9=", "QQ==", "QQ= =", "QR==", "QQ==x", "=", "", "@@@", "SGVs", " ")
	case 17, 18:
		return "7501;" + r.status()
	}
	return r.Pick("999;x", "52", "4x;1", "7501;?", "133", "8", ";", "x")
}

func (r Output) status() string {
	list := make([]string, 0, 3)
	list = append(list, "state="+r.Pick("idle", "working", "done", "blocked", "blocked", "error", "clear", "bad", " idle ", ""))
	for range r.IntN(3) {
		list = append(list, r.Pick("kind=input", "kind= x y ", "kind=", "app=vi", "app= #(x)", "app="+strings.Repeat("a", 33), "app=\xff",
			"msg=SGVsbG8=", "msg=SGVsbG8", "msg=QUI", "msg=@", "msg=QQBC", "msg=/w==", "id=1", "id", " id =x", "other=1", "", "x", "kind="+strings.Repeat("k", 33)))
	}
	r.Shuffle(len(list), func(i, j int) { list[i], list[j] = list[j], list[i] })
	return strings.Join(list, ":")
}

// Sequence returns one part of the output, which can be wrong or incomplete.
func (r Output) Sequence() string {
	const esc = "\x1b"
	switch r.IntN(26) {
	case 0, 1, 2, 3, 4:
		return r.text()
	case 5, 6:
		return r.Pick("\r\n", "\n", "\t", "\t", "\b", "\r", "\v", "\f", "\a", "\x0e", "\x0f", "\x00", "\x7f", "\x18", "\x05")
	case 7, 8, 9:
		return esc + "[" + r.numbers(5) + "m"
	case 10, 11, 12, 13:
		return esc + "[" + r.numbers(2) + r.Pick(strings.Split("ABCDEFGHIJKLMPSTXZ@`bbbcdfghlnrsu", "")...)
	case 14, 15:
		return esc + "[?" + r.Pick(privateModes...) + r.Pick("", "", ";"+r.Pick(privateModes...)) + r.Pick("h", "h", "l", "$p")
	case 16:
		return esc + "[" + r.Pick("4", "34", "4;34", "20") + r.Pick("h", "l", "$p")
	case 17:
		return esc + r.Pick("7", "8", "=", ">", "D", "E", "H", "M", "c", "#8", "(0", "(B", ")0", ")B", "(A", "#3", "Z", "%G", "    q", "\\", "(0x\x0ey")
	case 18, 19, 20, 21:
		return esc + "]" + r.command() + r.end()
	case 22:
		return esc + "P" + r.Pick("$q q", "$q", "$qm", "$q qx", "tmux;"+esc+esc+"[31m", "tmux;", "1;2qabc", "q", ":2", "0;1:q", "+qx", "$$q q", "2 3q", "?1q", "1?q",
			"1;2147483648qz", "\x00\x18q\x00x") + r.end()
	case 23:
		return r.Pick(esc+"_Gq=1;x", esc+"_G", esc+"_apc title", esc+"_Gab", esc+"kname", esc+"k", esc+"k\xff", esc+"k#(x) y", esc+"Xsos", esc+"^pm") + r.end()
	case 24:
		return esc + "[" + r.Pick("?996n", "5n", "6n", ">c", ">0q", ">q", ">1c", ">4;1m", ">4;2m", ">4m", ">4n", "?1;1;0S", "?2;1;0S", "?1;3;4S", "?1;2;3;4S",
			"2 q", "5 q", " q", "0 q", "7 q", "3J", "3;1J", "!p", "?c", "1 2m", "1<2m", "<3m", "????m", "1$$$$p", "c", "1c")
	}
	return esc + "[" + r.Pick("14", "15", "16", "18", "19", "22;0", "22;2", "23;0", "23;2", "23;1", "22", "3;1;2;18", "3;1", "8;1;2;14", "9;1;18", "9", "1;18", "99;18", "22;0;23;0;18") + "t"
}

// mutate changes a few bytes.
func (r Output) mutate(s string) string {
	b := []byte(s)
	for range r.IntN(4) {
		if len(b) == 0 {
			break
		}
		i := r.IntN(len(b))
		switch r.IntN(3) {
		case 0:
			b[i] = byte(r.IntN(256))
		case 1:
			b = append(b[:i], b[i+1:]...)
		case 2:
			b = append(b[:i+1], b[i:]...)
		}
	}
	return string(b)
}

// empties are the fields of OSC 7501 in which an empty text differs from none
// for C tmux. The port draws the status line one time less then.
func empties(s string) bool {
	return strings.Contains(s, "app") || strings.Contains(s, "msg")
}

// Part returns a sequence that can have a few wrong bytes.
func (r Output) Part() string {
	part := r.Sequence()
	if r.IntN(6) == 0 && !empties(part) {
		part = r.mutate(part)
	}
	return part
}
