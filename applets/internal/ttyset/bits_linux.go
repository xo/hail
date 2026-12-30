//go:build !wasip2

package ttyset

import "golang.org/x/sys/unix"

// The bits of the flags and the places of the control characters of the
// terminals of this system. tab3 is the value of tabdly that writes a tab as
// spaces.
const (
	ignbrk   = unix.IGNBRK
	brkint   = unix.BRKINT
	ignpar   = unix.IGNPAR
	parmrk   = unix.PARMRK
	inpck    = unix.INPCK
	istrip   = unix.ISTRIP
	inlcr    = unix.INLCR
	igncr    = unix.IGNCR
	iuclc    = unix.IUCLC
	icrnl    = unix.ICRNL
	ixon     = unix.IXON
	ixany    = unix.IXANY
	ixoff    = unix.IXOFF
	imaxbel  = unix.IMAXBEL
	opost    = unix.OPOST
	olcuc    = unix.OLCUC
	onlcr    = unix.ONLCR
	ocrnl    = unix.OCRNL
	onocr    = unix.ONOCR
	onlret   = unix.ONLRET
	ofill    = unix.OFILL
	ofdel    = unix.OFDEL
	nldly    = unix.NLDLY
	crdly    = unix.CRDLY
	tabdly   = unix.TABDLY
	bsdly    = unix.BSDLY
	vtdly    = unix.VTDLY
	ffdly    = unix.FFDLY
	csize    = unix.CSIZE
	cs8      = unix.CS8
	cstopb   = unix.CSTOPB
	cread    = unix.CREAD
	parenb   = unix.PARENB
	parodd   = unix.PARODD
	clocal   = unix.CLOCAL
	isig     = unix.ISIG
	icanon   = unix.ICANON
	xcase    = unix.XCASE
	echo     = unix.ECHO
	echoe    = unix.ECHOE
	echok    = unix.ECHOK
	echonl   = unix.ECHONL
	noflsh   = unix.NOFLSH
	tostop   = unix.TOSTOP
	echoctl  = unix.ECHOCTL
	echoprt  = unix.ECHOPRT
	echoke   = unix.ECHOKE
	vintr    = unix.VINTR
	vquit    = unix.VQUIT
	verase   = unix.VERASE
	vkill    = unix.VKILL
	veof     = unix.VEOF
	vstart   = unix.VSTART
	vstop    = unix.VSTOP
	vsusp    = unix.VSUSP
	vreprint = unix.VREPRINT
	vdiscard = unix.VDISCARD
	vwerase  = unix.VWERASE
	vlnext   = unix.VLNEXT
	tab3     = unix.TAB3
)

// hasOxtabs is false: glibc has no name OXTABS, so ncurses leaves the tabs of a
// terminal alone.
const hasOxtabs = false
