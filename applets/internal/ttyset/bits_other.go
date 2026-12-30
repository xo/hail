//go:build !linux || wasip2

package ttyset

// The bits of the flags and the places of the control characters, as Linux
// defines them on x86 and ARM. applet.Invocation.TerminalAttr gives them on
// every system. tab3 is the value of tabdly that writes a tab as spaces.
const (
	ignbrk   = 0x1
	brkint   = 0x2
	ignpar   = 0x4
	parmrk   = 0x8
	inpck    = 0x10
	istrip   = 0x20
	inlcr    = 0x40
	igncr    = 0x80
	iuclc    = 0x200
	icrnl    = 0x100
	ixon     = 0x400
	ixany    = 0x800
	ixoff    = 0x1000
	imaxbel  = 0x2000
	opost    = 0x1
	olcuc    = 0x2
	onlcr    = 0x4
	ocrnl    = 0x8
	onocr    = 0x10
	onlret   = 0x20
	ofill    = 0x40
	ofdel    = 0x80
	nldly    = 0x100
	crdly    = 0x600
	tabdly   = 0x1800
	bsdly    = 0x2000
	vtdly    = 0x4000
	ffdly    = 0x8000
	csize    = 0x30
	cs8      = 0x30
	cstopb   = 0x40
	cread    = 0x80
	parenb   = 0x100
	parodd   = 0x200
	clocal   = 0x800
	isig     = 0x1
	icanon   = 0x2
	xcase    = 0x4
	echo     = 0x8
	echoe    = 0x10
	echok    = 0x20
	echonl   = 0x40
	noflsh   = 0x80
	tostop   = 0x100
	echoctl  = 0x200
	echoprt  = 0x400
	echoke   = 0x800
	vintr    = 0x0
	vquit    = 0x1
	verase   = 0x2
	vkill    = 0x3
	veof     = 0x4
	vstart   = 0x8
	vstop    = 0x9
	vsusp    = 0xa
	vreprint = 0xc
	vdiscard = 0xd
	vwerase  = 0xe
	vlnext   = 0xf
	tab3     = 0x1800
)

// hasOxtabs is true: macOS and the BSD systems have the flag OXTABS, so ncurses
// lets the terminal expand tabs when its entry cannot set them.
const hasOxtabs = true
