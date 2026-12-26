// This file has the capabilities from tmux.h and the table tty_term_codes of
// tty-term.c of tmux (D107).

package tty

// Cap is a capability of a terminal. Its number shows in show-messages -T.
type Cap uint8

// The capabilities. Each has the name of its constant in tmux.h. terminfo(5)
// describes those of the database, and tmux(1) the others.
const (
	CapACSC Cap = iota
	CapAM
	CapAX
	CapBCE
	CapBEL
	CapBIDI
	CapBLINK
	CapBOLD
	CapCIVIS
	CapCLEAR
	CapCLMG
	CapCMG
	CapCNORM
	CapCOLORS
	CapCR
	CapCS
	CapCSR
	CapCUB
	CapCUB1
	CapCUD
	CapCUD1
	CapCUF
	CapCUF1
	CapCUP
	CapCUU
	CapCUU1
	CapCVVIS
	CapDCH
	CapDCH1
	CapDIM
	CapDL
	CapDL1
	CapDSBP
	CapDSEKS
	CapDSESC
	CapDSFCS
	CapDSMG
	CapE3
	CapECH
	CapED
	CapEL
	CapEL1
	CapENACS
	CapENBP
	CapENEKS
	CapENESC
	CapENFCS
	CapENMG
	CapESGR
	CapFSL
	CapHLS
	CapHOME
	CapHPA
	CapICH
	CapICH1
	CapIL
	CapIL1
	CapIND
	CapINDN
	CapINVIS
	CapISCRL
	CapKCBT
	CapKCUB1
	CapKCUD1
	CapKCUF1
	CapKCUU1
	CapKDC2
	CapKDC3
	CapKDC4
	CapKDC5
	CapKDC6
	CapKDC7
	CapKDCH1
	CapKDN2
	CapKDN3
	CapKDN4
	CapKDN5
	CapKDN6
	CapKDN7
	CapKEND
	CapKEND2
	CapKEND3
	CapKEND4
	CapKEND5
	CapKEND6
	CapKEND7
	CapKF1
	CapKF10
	CapKF11
	CapKF12
	CapKF13
	CapKF14
	CapKF15
	CapKF16
	CapKF17
	CapKF18
	CapKF19
	CapKF2
	CapKF20
	CapKF21
	CapKF22
	CapKF23
	CapKF24
	CapKF25
	CapKF26
	CapKF27
	CapKF28
	CapKF29
	CapKF3
	CapKF30
	CapKF31
	CapKF32
	CapKF33
	CapKF34
	CapKF35
	CapKF36
	CapKF37
	CapKF38
	CapKF39
	CapKF4
	CapKF40
	CapKF41
	CapKF42
	CapKF43
	CapKF44
	CapKF45
	CapKF46
	CapKF47
	CapKF48
	CapKF49
	CapKF5
	CapKF50
	CapKF51
	CapKF52
	CapKF53
	CapKF54
	CapKF55
	CapKF56
	CapKF57
	CapKF58
	CapKF59
	CapKF6
	CapKF60
	CapKF61
	CapKF62
	CapKF63
	CapKF7
	CapKF8
	CapKF9
	CapKHOM2
	CapKHOM3
	CapKHOM4
	CapKHOM5
	CapKHOM6
	CapKHOM7
	CapKHOME
	CapKIC2
	CapKIC3
	CapKIC4
	CapKIC5
	CapKIC6
	CapKIC7
	CapKICH1
	CapKIND
	CapKLFT2
	CapKLFT3
	CapKLFT4
	CapKLFT5
	CapKLFT6
	CapKLFT7
	CapKMOUS
	CapKNP
	CapKNXT2
	CapKNXT3
	CapKNXT4
	CapKNXT5
	CapKNXT6
	CapKNXT7
	CapKPP
	CapKPRV2
	CapKPRV3
	CapKPRV4
	CapKPRV5
	CapKPRV6
	CapKPRV7
	CapKRI
	CapKRIT2
	CapKRIT3
	CapKRIT4
	CapKRIT5
	CapKRIT6
	CapKRIT7
	CapKUP2
	CapKUP3
	CapKUP4
	CapKUP5
	CapKUP6
	CapKUP7
	CapMS
	CapNCV
	CapNOBR
	CapOL
	CapOP
	CapRECT
	CapREV
	CapRGB
	CapRI
	CapRIN
	CapRMACS
	CapRMCUP
	CapRMKX
	CapSE
	CapSETAB
	CapSETAF
	CapSETAL
	CapSETRGBB
	CapSETRGBF
	CapSETULC
	CapSETULC1
	CapSGR0
	CapSITM
	CapSMACS
	CapSMCUP
	CapSMKX
	CapSMOL
	CapSMSO
	CapSMUL
	CapSMULX
	CapSMXX
	CapSPB
	CapSPT
	CapSXL
	CapSS
	CapSWD
	CapSYNC
	CapTC
	CapTSL
	CapU8
	CapVPA
	CapXT

	// NumCaps is the number of capabilities.
	NumCaps
)

type capKind uint8

const (
	capNone capKind = iota
	capString
	capNumber
	capFlag
)

// caps holds the name and the kind of each capability.
var caps = [NumCaps]struct {
	name string
	kind capKind
}{
	CapACSC:    {"acsc", capString},
	CapAM:      {"am", capFlag},
	CapAX:      {"AX", capFlag},
	CapBCE:     {"bce", capFlag},
	CapBEL:     {"bel", capString},
	CapBIDI:    {"Bidi", capString},
	CapBLINK:   {"blink", capString},
	CapBOLD:    {"bold", capString},
	CapCIVIS:   {"civis", capString},
	CapCLEAR:   {"clear", capString},
	CapCLMG:    {"Clmg", capString},
	CapCMG:     {"Cmg", capString},
	CapCNORM:   {"cnorm", capString},
	CapCOLORS:  {"colors", capNumber},
	CapCR:      {"Cr", capString},
	CapCS:      {"Cs", capString},
	CapCSR:     {"csr", capString},
	CapCUB:     {"cub", capString},
	CapCUB1:    {"cub1", capString},
	CapCUD:     {"cud", capString},
	CapCUD1:    {"cud1", capString},
	CapCUF:     {"cuf", capString},
	CapCUF1:    {"cuf1", capString},
	CapCUP:     {"cup", capString},
	CapCUU:     {"cuu", capString},
	CapCUU1:    {"cuu1", capString},
	CapCVVIS:   {"cvvis", capString},
	CapDCH:     {"dch", capString},
	CapDCH1:    {"dch1", capString},
	CapDIM:     {"dim", capString},
	CapDL:      {"dl", capString},
	CapDL1:     {"dl1", capString},
	CapDSBP:    {"Dsbp", capString},
	CapDSEKS:   {"Dseks", capString},
	CapDSESC:   {"Dsesc", capString},
	CapDSFCS:   {"Dsfcs", capString},
	CapDSMG:    {"Dsmg", capString},
	CapE3:      {"E3", capString},
	CapECH:     {"ech", capString},
	CapED:      {"ed", capString},
	CapEL:      {"el", capString},
	CapEL1:     {"el1", capString},
	CapENACS:   {"enacs", capString},
	CapENBP:    {"Enbp", capString},
	CapENEKS:   {"Eneks", capString},
	CapENESC:   {"Enesc", capString},
	CapENFCS:   {"Enfcs", capString},
	CapENMG:    {"Enmg", capString},
	CapESGR:    {"Esgr", capFlag},
	CapFSL:     {"fsl", capString},
	CapHLS:     {"Hls", capString},
	CapHOME:    {"home", capString},
	CapHPA:     {"hpa", capString},
	CapICH:     {"ich", capString},
	CapICH1:    {"ich1", capString},
	CapIL:      {"il", capString},
	CapIL1:     {"il1", capString},
	CapIND:     {"ind", capString},
	CapINDN:    {"indn", capString},
	CapINVIS:   {"invis", capString},
	CapISCRL:   {"Iscrl", capFlag},
	CapKCBT:    {"kcbt", capString},
	CapKCUB1:   {"kcub1", capString},
	CapKCUD1:   {"kcud1", capString},
	CapKCUF1:   {"kcuf1", capString},
	CapKCUU1:   {"kcuu1", capString},
	CapKDC2:    {"kDC", capString},
	CapKDC3:    {"kDC3", capString},
	CapKDC4:    {"kDC4", capString},
	CapKDC5:    {"kDC5", capString},
	CapKDC6:    {"kDC6", capString},
	CapKDC7:    {"kDC7", capString},
	CapKDCH1:   {"kdch1", capString},
	CapKDN2:    {"kDN", capString},
	CapKDN3:    {"kDN3", capString},
	CapKDN4:    {"kDN4", capString},
	CapKDN5:    {"kDN5", capString},
	CapKDN6:    {"kDN6", capString},
	CapKDN7:    {"kDN7", capString},
	CapKEND:    {"kend", capString},
	CapKEND2:   {"kEND", capString},
	CapKEND3:   {"kEND3", capString},
	CapKEND4:   {"kEND4", capString},
	CapKEND5:   {"kEND5", capString},
	CapKEND6:   {"kEND6", capString},
	CapKEND7:   {"kEND7", capString},
	CapKF1:     {"kf1", capString},
	CapKF10:    {"kf10", capString},
	CapKF11:    {"kf11", capString},
	CapKF12:    {"kf12", capString},
	CapKF13:    {"kf13", capString},
	CapKF14:    {"kf14", capString},
	CapKF15:    {"kf15", capString},
	CapKF16:    {"kf16", capString},
	CapKF17:    {"kf17", capString},
	CapKF18:    {"kf18", capString},
	CapKF19:    {"kf19", capString},
	CapKF2:     {"kf2", capString},
	CapKF20:    {"kf20", capString},
	CapKF21:    {"kf21", capString},
	CapKF22:    {"kf22", capString},
	CapKF23:    {"kf23", capString},
	CapKF24:    {"kf24", capString},
	CapKF25:    {"kf25", capString},
	CapKF26:    {"kf26", capString},
	CapKF27:    {"kf27", capString},
	CapKF28:    {"kf28", capString},
	CapKF29:    {"kf29", capString},
	CapKF3:     {"kf3", capString},
	CapKF30:    {"kf30", capString},
	CapKF31:    {"kf31", capString},
	CapKF32:    {"kf32", capString},
	CapKF33:    {"kf33", capString},
	CapKF34:    {"kf34", capString},
	CapKF35:    {"kf35", capString},
	CapKF36:    {"kf36", capString},
	CapKF37:    {"kf37", capString},
	CapKF38:    {"kf38", capString},
	CapKF39:    {"kf39", capString},
	CapKF4:     {"kf4", capString},
	CapKF40:    {"kf40", capString},
	CapKF41:    {"kf41", capString},
	CapKF42:    {"kf42", capString},
	CapKF43:    {"kf43", capString},
	CapKF44:    {"kf44", capString},
	CapKF45:    {"kf45", capString},
	CapKF46:    {"kf46", capString},
	CapKF47:    {"kf47", capString},
	CapKF48:    {"kf48", capString},
	CapKF49:    {"kf49", capString},
	CapKF5:     {"kf5", capString},
	CapKF50:    {"kf50", capString},
	CapKF51:    {"kf51", capString},
	CapKF52:    {"kf52", capString},
	CapKF53:    {"kf53", capString},
	CapKF54:    {"kf54", capString},
	CapKF55:    {"kf55", capString},
	CapKF56:    {"kf56", capString},
	CapKF57:    {"kf57", capString},
	CapKF58:    {"kf58", capString},
	CapKF59:    {"kf59", capString},
	CapKF6:     {"kf6", capString},
	CapKF60:    {"kf60", capString},
	CapKF61:    {"kf61", capString},
	CapKF62:    {"kf62", capString},
	CapKF63:    {"kf63", capString},
	CapKF7:     {"kf7", capString},
	CapKF8:     {"kf8", capString},
	CapKF9:     {"kf9", capString},
	CapKHOM2:   {"kHOM", capString},
	CapKHOM3:   {"kHOM3", capString},
	CapKHOM4:   {"kHOM4", capString},
	CapKHOM5:   {"kHOM5", capString},
	CapKHOM6:   {"kHOM6", capString},
	CapKHOM7:   {"kHOM7", capString},
	CapKHOME:   {"khome", capString},
	CapKIC2:    {"kIC", capString},
	CapKIC3:    {"kIC3", capString},
	CapKIC4:    {"kIC4", capString},
	CapKIC5:    {"kIC5", capString},
	CapKIC6:    {"kIC6", capString},
	CapKIC7:    {"kIC7", capString},
	CapKICH1:   {"kich1", capString},
	CapKIND:    {"kind", capString},
	CapKLFT2:   {"kLFT", capString},
	CapKLFT3:   {"kLFT3", capString},
	CapKLFT4:   {"kLFT4", capString},
	CapKLFT5:   {"kLFT5", capString},
	CapKLFT6:   {"kLFT6", capString},
	CapKLFT7:   {"kLFT7", capString},
	CapKMOUS:   {"kmous", capString},
	CapKNP:     {"knp", capString},
	CapKNXT2:   {"kNXT", capString},
	CapKNXT3:   {"kNXT3", capString},
	CapKNXT4:   {"kNXT4", capString},
	CapKNXT5:   {"kNXT5", capString},
	CapKNXT6:   {"kNXT6", capString},
	CapKNXT7:   {"kNXT7", capString},
	CapKPP:     {"kpp", capString},
	CapKPRV2:   {"kPRV", capString},
	CapKPRV3:   {"kPRV3", capString},
	CapKPRV4:   {"kPRV4", capString},
	CapKPRV5:   {"kPRV5", capString},
	CapKPRV6:   {"kPRV6", capString},
	CapKPRV7:   {"kPRV7", capString},
	CapKRI:     {"kri", capString},
	CapKRIT2:   {"kRIT", capString},
	CapKRIT3:   {"kRIT3", capString},
	CapKRIT4:   {"kRIT4", capString},
	CapKRIT5:   {"kRIT5", capString},
	CapKRIT6:   {"kRIT6", capString},
	CapKRIT7:   {"kRIT7", capString},
	CapKUP2:    {"kUP", capString},
	CapKUP3:    {"kUP3", capString},
	CapKUP4:    {"kUP4", capString},
	CapKUP5:    {"kUP5", capString},
	CapKUP6:    {"kUP6", capString},
	CapKUP7:    {"kUP7", capString},
	CapMS:      {"Ms", capString},
	CapNCV:     {"ncv", capNumber},
	CapNOBR:    {"Nobr", capString},
	CapOL:      {"ol", capString},
	CapOP:      {"op", capString},
	CapRECT:    {"Rect", capString},
	CapREV:     {"rev", capString},
	CapRGB:     {"RGB", capFlag},
	CapRI:      {"ri", capString},
	CapRIN:     {"rin", capString},
	CapRMACS:   {"rmacs", capString},
	CapRMCUP:   {"rmcup", capString},
	CapRMKX:    {"rmkx", capString},
	CapSE:      {"Se", capString},
	CapSETAB:   {"setab", capString},
	CapSETAF:   {"setaf", capString},
	CapSETAL:   {"setal", capString},
	CapSETRGBB: {"setrgbb", capString},
	CapSETRGBF: {"setrgbf", capString},
	CapSETULC:  {"Setulc", capString},
	CapSETULC1: {"Setulc1", capString},
	CapSGR0:    {"sgr0", capString},
	CapSITM:    {"sitm", capString},
	CapSMACS:   {"smacs", capString},
	CapSMCUP:   {"smcup", capString},
	CapSMKX:    {"smkx", capString},
	CapSMOL:    {"Smol", capString},
	CapSMSO:    {"smso", capString},
	CapSMUL:    {"smul", capString},
	CapSMULX:   {"Smulx", capString},
	CapSMXX:    {"smxx", capString},
	CapSPB:     {"Spb", capString},
	CapSPT:     {"Spt", capString},
	CapSXL:     {"Sxl", capFlag},
	CapSS:      {"Ss", capString},
	CapSWD:     {"Swd", capString},
	CapSYNC:    {"Sync", capString},
	CapTC:      {"Tc", capFlag},
	CapTSL:     {"tsl", capString},
	CapU8:      {"U8", capNumber},
	CapVPA:     {"vpa", capString},
	CapXT:      {"XT", capFlag},
}
