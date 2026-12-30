package ldouble

import (
	"strconv"
	"strings"
	"testing"
)

// row is a number and what printf of glibc 2.42 gave for it as a long
// double, in each format of a list.
type row struct {
	in   string
	want []string
}

// The tables below come from a program of C that read each number with
// strtold and printed it with printf.
var formats1 = []string{"%Lf", "%.0Lf", "%.30Lf", "%Le", "%.0Le", "%#.0Le", "%Lg", "%.20Lg", "%#Lg", "%.3Lg", "%La", "%.2La", "%.0La", "%#.0La", "%+010.2Lf", "%-12Le|", "% Lg", "%LA", "%012La", "%LG", "%LE", "%#.0Lf", "%.1Lg", "%010Lg"}

var values1 = []row{
	{"0.1", []string{"0.100000", "0", "0.100000000000000000001355252716", "1.000000e-01", "1e-01", "1.e-01", "0.1", "0.1", "0.100000", "0.1", "0xc.ccccccccccccccdp-7", "0xc.cdp-7", "0xdp-7", "0xd.p-7", "+000000.10", "1.000000e-01|", " 0.1", "0XC.CCCCCCCCCCCCCCDP-7", "0xc.ccccccccccccccdp-7", "0.1", "1.000000E-01", "0.", "0.1", "00000000.1"}},
	{"1", []string{"1.000000", "1", "1.000000000000000000000000000000", "1.000000e+00", "1e+00", "1.e+00", "1", "1", "1.00000", "1", "0x8p-3", "0x8.00p-3", "0x8p-3", "0x8.p-3", "+000001.00", "1.000000e+00|", " 1", "0X8P-3", "0x0000008p-3", "1", "1.000000E+00", "1.", "1", "0000000001"}},
	{"3", []string{"3.000000", "3", "3.000000000000000000000000000000", "3.000000e+00", "3e+00", "3.e+00", "3", "3", "3.00000", "3", "0xcp-2", "0xc.00p-2", "0xcp-2", "0xc.p-2", "+000003.00", "3.000000e+00|", " 3", "0XCP-2", "0x000000cp-2", "3", "3.000000E+00", "3.", "3", "0000000003"}},
	{"8.5", []string{"8.500000", "8", "8.500000000000000000000000000000", "8.500000e+00", "8e+00", "8.e+00", "8.5", "8.5", "8.50000", "8.5", "0x8.8p+0", "0x8.80p+0", "0x8p+0", "0x8.p+0", "+000008.50", "8.500000e+00|", " 8.5", "0X8.8P+0", "0x00008.8p+0", "8.5", "8.500000E+00", "8.", "8", "00000008.5"}},
	{"15.97", []string{"15.970000", "16", "15.970000000000000000242861286637", "1.597000e+01", "2e+01", "2.e+01", "15.97", "15.97", "15.9700", "16", "0xf.f851eb851eb851fp+0", "0xf.f8p+0", "0x1p+4", "0x1.p+4", "+000015.97", "1.597000e+01|", " 15.97", "0XF.F851EB851EB851FP+0", "0xf.f851eb851eb851fp+0", "15.97", "1.597000E+01", "16.", "2e+01", "0000015.97"}},
	{"-0", []string{"-0.000000", "-0", "-0.000000000000000000000000000000", "-0.000000e+00", "-0e+00", "-0.e+00", "-0", "-0", "-0.00000", "-0", "-0x0p+0", "-0x0.00p+0", "-0x0p+0", "-0x0.p+0", "-000000.00", "-0.000000e+00|", "-0", "-0X0P+0", "-0x000000p+0", "-0", "-0.000000E+00", "-0.", "-0", "-000000000"}},
	{"2.5", []string{"2.500000", "2", "2.500000000000000000000000000000", "2.500000e+00", "2e+00", "2.e+00", "2.5", "2.5", "2.50000", "2.5", "0xap-2", "0xa.00p-2", "0xap-2", "0xa.p-2", "+000002.50", "2.500000e+00|", " 2.5", "0XAP-2", "0x000000ap-2", "2.5", "2.500000E+00", "2.", "2", "00000002.5"}},
	{"1e-20", []string{"0.000000", "0", "0.000000000000000000010000000000", "1.000000e-20", "1e-20", "1.e-20", "1e-20", "1e-20", "1.00000e-20", "1e-20", "0xb.ce5086492111aebp-70", "0xb.cep-70", "0xcp-70", "0xc.p-70", "+000000.00", "1.000000e-20|", " 1e-20", "0XB.CE5086492111AEBP-70", "0xb.ce5086492111aebp-70", "1E-20", "1.000000E-20", "0.", "1e-20", "000001e-20"}},
	{"1234.5", []string{"1234.500000", "1234", "1234.500000000000000000000000000000", "1.234500e+03", "1e+03", "1.e+03", "1234.5", "1234.5", "1234.50", "1.23e+03", "0x9.a5p+7", "0x9.a5p+7", "0xap+7", "0xa.p+7", "+001234.50", "1.234500e+03|", " 1234.5", "0X9.A5P+7", "0x0009.a5p+7", "1234.5", "1.234500E+03", "1234.", "1e+03", "00001234.5"}},
	{"123456789", []string{"123456789.000000", "123456789", "123456789.000000000000000000000000000000", "1.234568e+08", "1e+08", "1.e+08", "1.23457e+08", "123456789", "1.23457e+08", "1.23e+08", "0xe.b79a2ap+23", "0xe.b8p+23", "0xfp+23", "0xf.p+23", "+123456789.00", "1.234568e+08|", " 1.23457e+08", "0XE.B79A2AP+23", "0xe.b79a2ap+23", "1.23457E+08", "1.234568E+08", "123456789.", "1e+08", "1.23457e+08"}},
	{"0x1.8p3", []string{"12.000000", "12", "12.000000000000000000000000000000", "1.200000e+01", "1e+01", "1.e+01", "12", "12", "12.0000", "12", "0xcp+0", "0xc.00p+0", "0xcp+0", "0xc.p+0", "+000012.00", "1.200000e+01|", " 12", "0XCP+0", "0x000000cp+0", "12", "1.200000E+01", "12.", "1e+01", "0000000012"}},
	{"-7.25", []string{"-7.250000", "-7", "-7.250000000000000000000000000000", "-7.250000e+00", "-7e+00", "-7.e+00", "-7.25", "-7.25", "-7.25000", "-7.25", "-0xe.8p-1", "-0xe.80p-1", "-0xep-1", "-0xe.p-1", "-000007.25", "-7.250000e+00|", "-7.25", "-0XE.8P-1", "-0x000e.8p-1", "-7.25", "-7.250000E+00", "-7.", "-7", "-000007.25"}},
	{"1e-5", []string{"0.000010", "0", "0.000009999999999999999999948913", "1.000000e-05", "1e-05", "1.e-05", "1e-05", "9.9999999999999999999e-06", "1.00000e-05", "1e-05", "0xa.7c5ac471b478423p-20", "0xa.7cp-20", "0xap-20", "0xa.p-20", "+000000.00", "1.000000e-05|", " 1e-05", "0XA.7C5AC471B478423P-20", "0xa.7c5ac471b478423p-20", "1E-05", "1.000000E-05", "0.", "1e-05", "000001e-05"}},
	{"0.000001", []string{"0.000001", "0", "0.000001000000000000000000036250", "1.000000e-06", "1e-06", "1.e-06", "1e-06", "1e-06", "1.00000e-06", "1e-06", "0x8.637bd05af6c69b6p-23", "0x8.63p-23", "0x8p-23", "0x8.p-23", "+000000.00", "1.000000e-06|", " 1e-06", "0X8.637BD05AF6C69B6P-23", "0x8.637bd05af6c69b6p-23", "1E-06", "1.000000E-06", "0.", "1e-06", "000001e-06"}},
	{"100", []string{"100.000000", "100", "100.000000000000000000000000000000", "1.000000e+02", "1e+02", "1.e+02", "100", "100", "100.000", "100", "0xc.8p+3", "0xc.80p+3", "0xcp+3", "0xc.p+3", "+000100.00", "1.000000e+02|", " 100", "0XC.8P+3", "0x0000c.8p+3", "100", "1.000000E+02", "100.", "1e+02", "0000000100"}},
	{"inf", []string{"inf", "inf", "inf", "inf", "inf", "inf", "inf", "inf", "inf", "inf", "inf", "inf", "inf", "inf", "      +inf", "inf         |", " inf", "INF", "         inf", "INF", "INF", "inf", "inf", "       inf"}},
	{"-inf", []string{"-inf", "-inf", "-inf", "-inf", "-inf", "-inf", "-inf", "-inf", "-inf", "-inf", "-inf", "-inf", "-inf", "-inf", "      -inf", "-inf        |", "-inf", "-INF", "        -inf", "-INF", "-INF", "-inf", "-inf", "      -inf"}},
	{"0.5", []string{"0.500000", "0", "0.500000000000000000000000000000", "5.000000e-01", "5e-01", "5.e-01", "0.5", "0.5", "0.500000", "0.5", "0x8p-4", "0x8.00p-4", "0x8p-4", "0x8.p-4", "+000000.50", "5.000000e-01|", " 0.5", "0X8P-4", "0x0000008p-4", "0.5", "5.000000E-01", "0.", "0.5", "00000000.5"}},
	{"9.9999995", []string{"10.000000", "10", "9.999999500000000000367317287697", "1.000000e+01", "1e+01", "1.e+01", "10", "9.9999995000000000004", "10.0000", "10", "0x9.fffff79c842fa51p+0", "0xa.00p+0", "0xap+0", "0xa.p+0", "+000010.00", "1.000000e+01|", " 10", "0X9.FFFFF79C842FA51P+0", "0x9.fffff79c842fa51p+0", "10", "1.000000E+01", "10.", "1e+01", "0000000010"}},
	{"99999.95", []string{"99999.950000", "100000", "99999.950000000000002842170943040401", "9.999995e+04", "1e+05", "1.e+05", "100000", "99999.950000000000003", "100000.", "1e+05", "0xc.34ff9999999999ap+13", "0xc.35p+13", "0xcp+13", "0xc.p+13", "+099999.95", "9.999995e+04|", " 100000", "0XC.34FF9999999999AP+13", "0xc.34ff9999999999ap+13", "100000", "9.999995E+04", "100000.", "1e+05", "0000100000"}},
}

var formats2 = []string{"%Le", "%.25Le", "%Lg", "%La", "%.3La"}

var values2 = []row{
	{"1e300", []string{"1.000000e+300", "1.0000000000000000000089973e+300", "1e+300", "0xb.f21e44003acdd2dp+993", "0xb.f22p+993"}},
	{"1e4000", []string{"1.000000e+4000", "9.9999999999999999999654639e+3999", "1e+4000", "0xd.1ba8323fe558c61p+13284", "0xd.1bbp+13284"}},
	{"0x1p-16382", []string{"3.362103e-4932", "3.3621031431120935062626778e-4932", "3.3621e-4932", "0x8p-16385", "0x8.000p-16385"}},
	{"0x1p-16400", []string{"1.282541e-4937", "1.2825405666778921151209556e-4937", "1.28254e-4937", "0x0.0002p-16385", "0x0.000p-16385"}},
	{"1.18973149535723176502e+4932", []string{"1.189731e+4932", "1.1897314953572317650212639e+4932", "1.18973e+4932", "0xf.fffffffffffffffp+16380", "0x1.000p+16384"}},
	{"3.6e-4951", []string{"3.645200e-4951", "3.6451995318824746025284059e-4951", "3.6452e-4951", "0x0.000000000000001p-16385", "0x0.000p-16385"}},
	{"1e-4940", []string{"1.000000e-4940", "9.9999999999605325200118565e-4941", "1e-4940", "0x0.000000663278e62p-16385", "0x0.000p-16385"}},
}

// spec reads a format such as "%-08.2Lf" into a spec and a conversion.
func spec(t *testing.T, f string) (Spec, byte, string) {
	t.Helper()
	f = strings.TrimPrefix(f, "%")
	var s Spec
	i := 0
	for i < len(f) && strings.IndexByte("-+ #0", f[i]) >= 0 {
		i++
	}
	s.Flags = f[:i]
	j := i
	for j < len(f) && f[j] >= '0' && f[j] <= '9' {
		j++
	}
	s.Width, _ = strconv.Atoi(f[i:j])
	if j < len(f) && f[j] == '.' {
		j++
		k := j
		for k < len(f) && f[k] >= '0' && f[k] <= '9' {
			k++
		}
		s.Prec, _ = strconv.Atoi(f[j:k])
		s.HasPrec = true
		j = k
	}
	if f[j] != 'L' {
		t.Fatalf("format %q has no L", f)
	}
	return s, f[j+1], f[j+2:]
}

// TestFormat compares Format with printf of glibc.
func TestFormat(t *testing.T) {
	for _, table := range []struct {
		formats []string
		values  []row
	}{{formats1, values1}, {formats2, values2}} {
		for _, r := range table.values {
			v, err := Parse(r.in)
			if err != nil {
				t.Fatalf("Parse(%q): %v", r.in, err)
			}
			for i, f := range table.formats {
				s, conv, rest := spec(t, f)
				if got := Format(s, conv, v) + rest; got != r.want[i] {
					t.Errorf("%s of %s = %q, want %q", f, r.in, got, r.want[i])
				}
			}
		}
	}
}

// TestParse checks what Parse takes and refuses, as strtold of glibc
// does.
func TestWidth(t *testing.T) {
	tests := []struct {
		goos, in string
		want     int
	}{
		{"linux", "1.0", 3},
		{"linux", "1\u066b0", 3},
		{"windows", "1\u066b0", 3},
		{"darwin", "1.0", 3},
		{"darwin", "1\u066b0", 4},
		{"freebsd", "1\u066b0", 4},
		{"netbsd", "1\u066b0", 4},
	}
	for _, tt := range tests {
		if got := width(tt.goos, tt.in); got != tt.want {
			t.Errorf("width(%s, %q) = %d, want %d", tt.goos, tt.in, got, tt.want)
		}
	}
}

func TestParse(t *testing.T) {
	for _, tt := range []struct {
		in  string
		err error
	}{
		{"1", nil},
		{" \t1", nil},
		{"+1", nil},
		{"-.5", nil},
		{"5.", nil},
		{"1e5", nil},
		{"1E-5", nil},
		{"0x1p3", nil},
		{"0X.8", nil},
		{"0x10", nil},
		{"INF", nil},
		{"-Infinity", nil},
		{"1e-5000", nil},
		{"nan", ErrNaN},
		{"-NaN", ErrNaN},
		{"nan(123)", ErrNaN},
		{"1e5000", ErrRange},
		{"0x1p16384", ErrRange},
		{"", ErrSyntax},
		{" ", ErrSyntax},
		{"1 ", ErrSyntax},
		{"1e", ErrSyntax},
		{"1e+", ErrSyntax},
		{"0x", ErrSyntax},
		{"0x1p", ErrSyntax},
		{".", ErrSyntax},
		{"1_0", ErrSyntax},
		{"0b11", ErrSyntax},
		{"1,5", ErrSyntax},
		{"++1", ErrSyntax},
		{"infx", ErrSyntax},
	} {
		if _, err := Parse(tt.in); err != tt.err {
			t.Errorf("Parse(%q) = %v, want %v", tt.in, err, tt.err)
		}
	}
}

// TestArithmetic checks sums and products in a long double.
func TestArithmetic(t *testing.T) {
	a, _ := Parse("0.1")
	b, _ := Parse("3")
	s := Spec{Prec: 25, HasPrec: true}
	if got, want := Format(s, 'f', Mul(a, b)), "0.3000000000000000000108420"; got != want {
		t.Errorf("0.1*3 = %s, want %s", got, want)
	}
	big, _ := Parse("1e20")
	one, _ := Parse("1")
	if got, want := Format(Spec{}, 'g', Add(big, one)), "1e+20"; got != want {
		t.Errorf("1e20+1 = %s, want %s", got, want)
	}
	huge, _ := Parse("1e4932")
	if got := Mul(huge, b); !got.IsInf() {
		t.Errorf("1e4932*3 = %s, want inf", Format(Spec{}, 'g', got))
	}
}

// TestScan compares the numbers that Scan reads for each Kind with those of
// the printf of bash 5.3 on Linux on amd64, which formats a double in POSIX
// mode. A number too small or too large is ErrRange.
func TestScan(t *testing.T) {
	formats := []string{"%.20Le", "%La", "%.0La", "%.3La"}
	for _, tt := range []struct {
		kind string
		in   string
		err  error
		want []string
	}{
		{"long", "0.1", nil, []string{"1.00000000000000000001e-01", "0xc.ccccccccccccccdp-7", "0xdp-7", "0xc.ccdp-7"}},
		{"long", "9.5", nil, []string{"9.50000000000000000000e+00", "0x9.8p+0", "0xap+0", "0x9.800p+0"}},
		{"long", "1e400", nil, []string{"1.00000000000000000003e+400", "0xd.a763fc8cb9ff9e6p+1325", "0xep+1325", "0xd.a76p+1325"}},
		{"long", "1e-310", nil, []string{"9.99999999999999999955e-311", "0x9.3445b8731587ea3p-1033", "0x9p-1033", "0x9.344p-1033"}},
		{"long", "0x1.921fb54442d18469898cc51701b839p+1", nil, []string{"3.14159265358979323851e+00", "0xc.90fdaa22168c235p-2", "0xdp-2", "0xc.910p-2"}},
		{"long", "0x1.fffffffffffff8p1023", nil, []string{"1.79769313486231580794e+308", "0xf.ffffffffffffcp+1020", "0x1p+1024", "0x1.000p+1024"}},
		{"long", "0x1.fffffffffffff7p1023", nil, []string{"1.79769313486231579546e+308", "0xf.ffffffffffffb8p+1020", "0x1p+1024", "0x1.000p+1024"}},
		{"long", "0x1.fffffffffffffffep16383", nil, []string{"1.18973149535723176502e+4932", "0xf.fffffffffffffffp+16380", "0x1p+16384", "0x1.000p+16384"}},
		{"long", "0x1.ffffffffffffffffp16383", ErrRange, []string{"inf", "inf", "inf", "inf"}},
		{"long", "4.9406564584124654e-324", nil, []string{"4.94065645841246539998e-324", "0xf.fffffffffffff64p-1078", "0x1p-1074", "0x1.000p-1074"}},
		{"long", "0x1.8p-1074", nil, []string{"7.41098468761869816265e-324", "0xcp-1077", "0xcp-1077", "0xc.000p-1077"}},
		{"long", "0x1p-1075", nil, []string{"2.47032822920623272088e-324", "0x8p-1078", "0x8p-1078", "0x8.000p-1078"}},
		{"long", "0x1.00000000000000001p-1075", nil, []string{"2.47032822920623272088e-324", "0x8p-1078", "0x8p-1078", "0x8.000p-1078"}},
		{"long", "0x1.ffffffffffffffp-1023", nil, []string{"2.22507385850720136765e-308", "0xf.fffffffffffff8p-1026", "0x1p-1022", "0x1.000p-1022"}},
		{"long", "3.6451995318824746025e-4951", ErrRange, []string{"3.64519953188247460253e-4951", "0x0.000000000000001p-16385", "0x0p-16385", "0x0.000p-16385"}},
		{"long", "0x1.8p-16445", ErrRange, []string{"7.29039906376494920506e-4951", "0x0.000000000000002p-16385", "0x0p-16385", "0x0.000p-16385"}},
		{"long", "0x1p-16446", ErrRange, []string{"0.00000000000000000000e+00", "0x0p+0", "0x0p+0", "0x0.000p+0"}},
		{"long", "0x1.00000000000000001p-16446", ErrRange, []string{"3.64519953188247460253e-4951", "0x0.000000000000001p-16385", "0x0p-16385", "0x0.000p-16385"}},
		{"long", "0x1p-16400", nil, []string{"1.28254056667789211512e-4937", "0x0.0002p-16385", "0x0p-16385", "0x0.000p-16385"}},
		{"long", "1e-5000", ErrRange, []string{"0.00000000000000000000e+00", "0x0p+0", "0x0p+0", "0x0.000p+0"}},
		{"long", "1.0000000000000000000542101086242752217003726400434970855712890625001", nil, []string{"1.00000000000000000011e+00", "0x8.000000000000001p-3", "0x8p-3", "0x8.000p-3"}},
		{"long", "1.0000000000000000000542101086242752217003726400434970855712890625", nil, []string{"1.00000000000000000000e+00", "0x8p-3", "0x8p-3", "0x8.000p-3"}},
		{"double", "0.1", nil, []string{"1.00000000000000005551e-01", "0x1.999999999999ap-4", "0x2p-4", "0x1.99ap-4"}},
		{"double", "9.5", nil, []string{"9.50000000000000000000e+00", "0x1.3p+3", "0x1p+3", "0x1.300p+3"}},
		{"double", "1e400", ErrRange, []string{"inf", "inf", "inf", "inf"}},
		{"double", "1e-310", ErrRange, []string{"9.99999999999996944933e-311", "0x0.012688b70e62bp-1022", "0x0p-1022", "0x0.012p-1022"}},
		{"double", "0x1.921fb54442d18469898cc51701b839p+1", nil, []string{"3.14159265358979311600e+00", "0x1.921fb54442d18p+1", "0x2p+1", "0x1.922p+1"}},
		{"double", "0x1.fffffffffffff8p1023", ErrRange, []string{"inf", "inf", "inf", "inf"}},
		{"double", "0x1.fffffffffffff7p1023", nil, []string{"1.79769313486231570815e+308", "0x1.fffffffffffffp+1023", "0x2p+1023", "0x2.000p+1023"}},
		{"double", "0x1.fffffffffffffffep16383", ErrRange, []string{"inf", "inf", "inf", "inf"}},
		{"double", "0x1.ffffffffffffffffp16383", ErrRange, []string{"inf", "inf", "inf", "inf"}},
		{"double", "4.9406564584124654e-324", ErrRange, []string{"4.94065645841246544177e-324", "0x0.0000000000001p-1022", "0x0p-1022", "0x0.000p-1022"}},
		{"double", "0x1.8p-1074", ErrRange, []string{"9.88131291682493088353e-324", "0x0.0000000000002p-1022", "0x0p-1022", "0x0.000p-1022"}},
		{"double", "0x1p-1075", ErrRange, []string{"0.00000000000000000000e+00", "0x0p+0", "0x0p+0", "0x0.000p+0"}},
		{"double", "0x1.00000000000000001p-1075", ErrRange, []string{"4.94065645841246544177e-324", "0x0.0000000000001p-1022", "0x0p-1022", "0x0.000p-1022"}},
		{"double", "0x1.ffffffffffffffp-1023", nil, []string{"2.22507385850720138309e-308", "0x1p-1022", "0x1p-1022", "0x1.000p-1022"}},
		{"double", "3.6451995318824746025e-4951", ErrRange, []string{"0.00000000000000000000e+00", "0x0p+0", "0x0p+0", "0x0.000p+0"}},
		{"double", "0x1.8p-16445", ErrRange, []string{"0.00000000000000000000e+00", "0x0p+0", "0x0p+0", "0x0.000p+0"}},
		{"double", "0x1p-16446", ErrRange, []string{"0.00000000000000000000e+00", "0x0p+0", "0x0p+0", "0x0.000p+0"}},
		{"double", "0x1.00000000000000001p-16446", ErrRange, []string{"0.00000000000000000000e+00", "0x0p+0", "0x0p+0", "0x0.000p+0"}},
		{"double", "0x1p-16400", ErrRange, []string{"0.00000000000000000000e+00", "0x0p+0", "0x0p+0", "0x0.000p+0"}},
		{"double", "1e-5000", ErrRange, []string{"0.00000000000000000000e+00", "0x0p+0", "0x0p+0", "0x0.000p+0"}},
		{"double", "1.0000000000000000000542101086242752217003726400434970855712890625001", nil, []string{"1.00000000000000000000e+00", "0x1p+0", "0x1p+0", "0x1.000p+0"}},
		{"double", "1.0000000000000000000542101086242752217003726400434970855712890625", nil, []string{"1.00000000000000000000e+00", "0x1p+0", "0x1p+0", "0x1.000p+0"}},
	} {
		kind := Long
		if tt.kind == "double" {
			kind = Double
		}
		v, n, err := kind.Scan(tt.in)
		if err != tt.err || n != len(tt.in) {
			t.Errorf("Scan(%q) of a %s gives the length %d and the error %v, want %d and %v", tt.in, tt.kind, n, err, len(tt.in), tt.err)
		}
		for i, f := range formats {
			s, conv, _ := spec(t, f)
			if got := kind.Format(s, conv, v); got != tt.want[i] {
				t.Errorf("%s of the %s %s = %q, want %q", f, tt.kind, tt.in, got, tt.want[i])
			}
		}
	}
}

// TestScanLength checks how much of a string Scan reads.
func TestScanLength(t *testing.T) {
	for in, want := range map[string]int{
		"": 0, " ": 0, "x": 0, ".": 0, "+": 0, "--1": 0, "0x": 1, "0x.p1": 1,
		"1e": 1, "1e+": 1, " 12.5x": 5, "0x1.8p": 5, "0b1": 1, "1,5": 1,
		"infin": 3, "infinity1": 8, "nano": 3, "nan(a_1)": 8, "-nan()x": 6,
		"nan(": 3, "nan(a-b)": 3,
	} {
		if _, n, _ := Long.Scan(in); n != want {
			t.Errorf("Scan(%q) reads %d bytes, want %d", in, n, want)
		}
	}
}

// TestScanLong checks a number with more digits than Scan keeps.
func TestScanLong(t *testing.T) {
	// 1 + 2^-64 is halfway between two long doubles, and rounds down to the
	// even one, 1. A digit far behind it raises the number.
	half := "1.0000000000000000000542101086242752217003726400434970855712890625"
	zeros := strings.Repeat("0", 2*maxDigits)
	for in, want := range map[string]string{
		half + zeros:                 "0x8p-3",
		half + zeros + "1":           "0x8.000000000000001p-3",
		"1" + zeros + "e-" + "24000": "0x8p-3",
	} {
		v, _, err := Long.Scan(in)
		if got := Format(Spec{}, 'a', v); got != want || err != nil {
			t.Errorf("Scan of %d digits gives %s and the error %v, want %s", len(in), got, err, want)
		}
	}
}

// TestFormatHugePrecision checks that %g makes no zeros that it drops.
func TestFormatHugePrecision(t *testing.T) {
	v, _, _ := Long.Scan("1.5")
	if got := Format(Spec{Prec: 1<<31 - 1, HasPrec: true}, 'g', v); got != "1.5" {
		t.Errorf("Format gives %d bytes, want 1.5", len(got))
	}
}
