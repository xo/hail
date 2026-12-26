package feature

// table holds the features. The place of a feature is its bit in a Set, and the
// client sends such a set, so the order is part of the protocol.
var table = [...]Feature{
	{Name: "256", Flags: Colours256, Capabilities: []string{
		`AX`,
		`setab=\E[%?%p1%{8}%<%t4%p1%d%e%p1%{16}%<%t10%p1%{8}%-%d%e48;5;%p1%d%;m`,
		`setaf=\E[%?%p1%{8}%<%t3%p1%d%e%p1%{16}%<%t9%p1%{8}%-%d%e38;5;%p1%d%;m`,
	}},
	{Name: "appesc", Capabilities: []string{
		`Enesc=\E[?7727h`,
		`Dsesc=\E[?7727l`,
	}},
	{Name: "bpaste", Capabilities: []string{
		`Enbp=\E[?2004h`,
		`Dsbp=\E[?2004l`,
	}},
	{Name: "ccolour", Capabilities: []string{
		`Cs=\E]12;%p1%s\a`,
		`Cr=\E]112\a`,
	}},
	{Name: "clipboard", Capabilities: []string{
		`Ms=\E]52;%p1%s;%p2%s\a`,
	}},
	{Name: "cstyle", Flags: NoReplace, Capabilities: []string{
		`Ss=\E[%p1%d q`,
		`Se=\E[2 q`,
	}},
	{Name: "ecmasgr", Capabilities: []string{
		`Esgr`,
	}},
	{Name: "extkeys", Capabilities: []string{
		`Eneks=\E[>4;2m`,
		`Dseks=\E[>4m`,
	}},
	{Name: "focus", Capabilities: []string{
		`Enfcs=\E[?1004h`,
		`Dsfcs=\E[?1004l`,
	}},
	{Name: "hyperlinks", Capabilities: []string{
		`Hls=\E]8;%?%p1%l%tid=%p1%s%;;%p2%s\E\\`,
	}},
	{Name: "ignorefkeys", Capabilities: []string{
		`kf0@`,
		`kf1@`,
		`kf2@`,
		`kf3@`,
		`kf4@`,
		`kf5@`,
		`kf6@`,
		`kf7@`,
		`kf8@`,
		`kf9@`,
		`kf10@`,
		`kf11@`,
		`kf12@`,
		`kf13@`,
		`kf14@`,
		`kf15@`,
		`kf16@`,
		`kf17@`,
		`kf18@`,
		`kf19@`,
		`kf20@`,
		`kf21@`,
		`kf22@`,
		`kf23@`,
		`kf24@`,
		`kf25@`,
		`kf26@`,
		`kf27@`,
		`kf28@`,
		`kf29@`,
		`kf30@`,
		`kf31@`,
		`kf32@`,
		`kf33@`,
		`kf34@`,
		`kf35@`,
		`kf36@`,
		`kf37@`,
		`kf38@`,
		`kf39@`,
		`kf40@`,
		`kf41@`,
		`kf42@`,
		`kf43@`,
		`kf44@`,
		`kf45@`,
		`kf46@`,
		`kf47@`,
		`kf48@`,
		`kf49@`,
		`kf50@`,
		`kf51@`,
		`kf52@`,
		`kf53@`,
		`kf54@`,
		`kf55@`,
		`kf56@`,
		`kf57@`,
		`kf58@`,
		`kf59@`,
		`kf60@`,
		`kf61@`,
		`kf62@`,
		`kf63@`,
	}},
	{Name: "imagescroll", Capabilities: []string{
		`Iscrl`,
	}},
	{Name: "kittygraphics", Flags: KittyGraphics},
	{Name: "margins", Flags: Margins, Capabilities: []string{
		`Enmg=\E[?69h`,
		`Dsmg=\E[?69l`,
		`Clmg=\E[s`,
		`Cmg=\E[%i%p1%d;%p2%ds`,
	}},
	{Name: "mouse", Capabilities: []string{
		`kmous=\E[M`,
	}},
	{Name: "osc7", Capabilities: []string{
		`Swd=\E]7;`,
		`fsl=\a`,
	}},
	{Name: "overline", Capabilities: []string{
		`Smol=\E[53m`,
	}},
	{Name: "programstatus", Flags: ProgramStatus},
	{Name: "pointer", Capabilities: []string{
		`Spt=\E]22;%p1%s\a`,
	}},
	{Name: "progressbar", Capabilities: []string{
		`Spb=\E]9;4;%p1%d;%p2%d\E\\`,
	}},
	{Name: "rectfill", Flags: RectFill, Capabilities: []string{
		`Rect`,
	}},
	{Name: "RGB", Flags: Colours256 | ColoursRGB, Capabilities: []string{
		`AX`,
		`setrgbf=\E[38;2;%p1%d;%p2%d;%p3%dm`,
		`setrgbb=\E[48;2;%p1%d;%p2%d;%p3%dm`,
		`setab=\E[%?%p1%{8}%<%t4%p1%d%e%p1%{16}%<%t10%p1%{8}%-%d%e48;5;%p1%d%;m`,
		`setaf=\E[%?%p1%{8}%<%t3%p1%d%e%p1%{16}%<%t9%p1%{8}%-%d%e38;5;%p1%d%;m`,
	}},
	{Name: "sixel", Flags: Sixel, Capabilities: []string{
		`Sxl`,
	}},
	{Name: "strikethrough", Capabilities: []string{
		`smxx=\E[9m`,
	}},
	{Name: "sync", Capabilities: []string{
		`Sync=\E[?2026%?%p1%{1}%-%tl%eh%;`,
	}},
	{Name: "title", Capabilities: []string{
		`tsl=\E]0;`,
		`fsl=\a`,
	}},
	{Name: "usstyle", Capabilities: []string{
		`Smulx=\E[4::%p1%dm`,
		`Setulc=\E[58::2::%p1%{65536}%/%d::%p1%{256}%/%{255}%&%d::%p1%{255}%&%dm`,
		`Setulc1=\E[58::5::%p1%dm`,
		`ol=\E[59m`,
	}},
	{Name: "utf8"},
}

// modern are the features that most terminals of today have.
const modern = "256,RGB,bpaste,clipboard,ecmasgr,mouse,strikethrough,title"

// defaults holds the features of the terminals that say who they are.
var defaults = map[string]string{
	"mintty":       modern + ",appesc,ccolour,cstyle,extkeys,margins,overline,usstyle",
	"tmux":         modern + ",ccolour,cstyle,extkeys,focus,hyperlinks,overline,progressbar,usstyle",
	"rxvt-unicode": "256,bpaste,ccolour,cstyle,ignorefkeys,mouse,title",
	"iTerm2":       modern + ",cstyle,extkeys,hyperlinks,margins,osc7,pointer,progressbar,sync,usstyle",
	"foot":         modern + ",ccolour,cstyle,extkeys,hyperlinks,osc7,pointer,sync,usstyle",
	"WezTerm":      modern + ",ccolour,cstyle,extkeys,focus,hyperlinks,imagescroll,overline,sixel,sync,usstyle",
	"ghostty":      modern + ",ccolour,cstyle,extkeys,focus,hyperlinks,imagescroll,kittygraphics,margins,osc7,overline,progressbar,sync,usstyle",
	"kitty":        modern + ",ccolour,cstyle,extkeys,focus,hyperlinks,imagescroll,kittygraphics,osc7,pointer,progressbar,sync,usstyle",
	"Rio":          modern + ",ccolour,cstyle,focus,hyperlinks,osc7,overline,progressbar,sync,usstyle",
	"XTerm":        modern + ",ccolour,cstyle,extkeys,focus,pointer",
}
