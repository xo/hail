package interp

import (
	"testing"
	"time"
)

// TestPrintf runs printf with the conversions and the rules of bash.
func TestPrintf(t *testing.T) {
	check(t, []scriptTest{
		{name: "integers", script: `printf '%d|%i|%o|%x|%X|%u\n' 10 -3 8 255 255 -1`,
			stdout: "10|-3|10|ff|FF|18446744073709551615\n"},
		{name: "number forms", script: `printf '%d ' 0x1f 010 "'A" " 12"; echo`,
			stdout: "31 8 65 12 \n"},
		{name: "invalid number", script: `printf '%d\n' 12abc; echo $?`,
			stdout: "12\n1\n", stderr: "bash: line 1: printf: 12abc: invalid number\n"},
		{name: "out of range", script: `printf '%d\n' 99999999999999999999`,
			stdout: "9223372036854775807\n", status: 1, stderr: "bash: line 1: printf: 99999999999999999999: Numerical result out of range\n"},
		{name: "flags", script: `printf '%.3d|%+d|% d|%05d|%#x|%#o|%-5d|\n' 5 5 5 5 255 8 3`,
			stdout: "005|+5| 5|00005|0xff|010|3    |\n"},
		{name: "floats", script: `printf '%5.2f|%e|%g|%G|%g\n' 3.14159 1234.5 0.0001 1e20 1234567`,
			stdout: " 3.14|1.234500e+03|0.0001|1E+20|1.23457e+06\n"},
		{name: "hex float", script: `printf '%a\n' 1`, stdout: "0x8p-3\n"},
		{name: "long double", script: `printf '%.0f|%g|%.20f|%.0a\n' 18446744073709551615 1e400 0.1 9.5`,
			stdout: "18446744073709551615|1e+400|0.10000000000000000000|0xap+0\n"},
		{name: "double in POSIX mode", script: `set -o posix; printf '%.0f|%.20f|%.20Lf|%a\n' 18446744073709551615 0.1 0.1 1; printf '%g\n' 1e400`,
			stdout: "18446744073709551616|0.10000000000000000555|0.10000000000000000000|0x1p+0\ninf\n", status: 1,
			stderr: "bash: line 1: printf: 1e400: Numerical result out of range\n"},
		{name: "float out of range", script: `printf '%g|' 1e5000 -1e5000 1e-5000 0x1p-16400; echo $?`,
			stdout: "inf|-inf|0|1.28254e-4937|1\n",
			stderr: "bash: line 1: printf: 1e5000: Numerical result out of range\n" +
				"bash: line 1: printf: -1e5000: Numerical result out of range\n" +
				"bash: line 1: printf: 1e-5000: Numerical result out of range\n"},
		{name: "invalid float", script: `printf '%g|' 1.5x 0x1p 08x 1,5 '' "'a"; echo $?`,
			stdout: "1.5|1|8|1|0|97|1\n",
			stderr: "bash: line 1: printf: 1.5x: invalid number\n" +
				"bash: line 1: printf: 0x1p: invalid hex number\n" +
				"bash: line 1: printf: 08x: invalid octal number\n" +
				"bash: line 1: printf: 1,5: invalid number\n" +
				"bash: line 1: printf: : invalid number\n"},
		{name: "inf and nan", script: `printf '%f|%5g|%-5F|%+f|%05f|%g\n' -nan 'nan(1)' inf nan -INFINITY +inf`,
			stdout: "-nan|  nan|INF  |+nan| -inf|inf\n"},
		{name: "float with a star", script: `printf '%*.*f|%-*.*f|\n' 10 3 3.14159 -10 -3 3.14159`,
			stdout: "     3.142|3.141590  |\n"},
		{name: "strings", script: `printf '%s|%10s|%-10s|%.2s|\n' abc def ghi jklmn`,
			stdout: "abc|       def|ghi       |jk|\n"},
		{name: "reuse of the format", script: `printf '%s %s\n' 1 2 3`, stdout: "1 2\n3 \n"},
		{name: "no conversion", script: `printf 'x\n' 1 2`, stdout: "x\n"},
		{name: "%b", script: `printf '%b|' 'a\tb' '\101' '\0101'; echo`, stdout: "a\tb|A|A|\n"},
		{name: "%b stops at \\c", script: `printf '%b|%s\n' 'a\cb' x; echo end`, stdout: "aend\n"},
		{name: "%q", script: `printf '%q\n' 'a b' '' "x'y" $'\t' '~a' 'a,b' 'x=~'`,
			stdout: "a\\ b\n''\nx\\'y\n$'\\t'\n\\~a\na\\,b\nx=\\~\n"},
		{name: "%#q", script: `printf '%#q\n' 'a b'`, stdout: "'a b'\n"},
		{name: "star width", script: `printf '%*d|%-*d|\n' 5 1 4 2`, stdout: "    1|2   |\n"},
		// A width or a precision past the range of an int of C is an error,
		// as in printf7.sub of the tests of bash. hail once padded to it,
		// and ran out of memory.
		{name: "star width out of range", script: `printf '[%*s]\n' 21474836470 X; echo $?`,
			stdout: "[X]\n1\n", stderr: "bash: line 1: printf: 21474836470: Numerical result out of range\n"},
		{name: "star precision out of range", script: `printf '[%.*s]\n' 9223372036854775825 XY; echo $?`,
			stdout: "[XY]\n1\n", stderr: "bash: line 1: printf: 9223372036854775825: Numerical result out of range\n"},
		{name: "width in the format out of range", script: `printf 'a%2147483648d\n' 1; echo $?`,
			stdout: "a1\n", stderr: "bash: line 1: printf: Value too large for defined data type\n"},
		{name: "precision of %Q out of range", script: `printf '%.21474836470Q\n' XY; echo $?`,
			stdout: "XY\n1\n", stderr: "bash: line 1: printf: 21474836470: Numerical result out of range\n"},
		{name: "escapes of the format", script: `printf '\x41\101\u00e9|\c|\n'`, stdout: "AA\u00e9|\\c|\n"},
		{name: "invalid conversion", script: `printf 'a%zk\n'; echo $?`,
			stdout: "a1\n", stderr: "bash: line 1: printf: `k': invalid format character\n"},
		{name: "missing conversion", script: `printf '%'; echo $?`,
			stdout: "1\n", stderr: "bash: line 1: printf: `%': missing format character\n"},
		{name: "-v", script: `printf -v x '%s-%s' a b c; echo "[$x]"`, stdout: "[a-bc-]\n"},
		{name: "-v element", script: `printf -v 'a[3]' %s x; declare -p a`, stdout: "declare -a a=([3]=\"x\")\n"},
		{name: "-v invalid", script: `printf -v 1x %s x; echo $?`,
			stdout: "2\n", stderr: "bash: line 1: printf: `1x': not a valid identifier\n"},
		{name: "usage", script: `printf; echo $?`,
			stdout: "2\n", stderr: "printf: usage: printf [-v var] format [arguments]\n"},
		{name: "time", script: `TZ=UTC printf '%(%Y-%m-%d %H:%M:%S)T\n' 86400`, stdout: "1970-01-02 00:00:00\n"},
	})
}

// TestStrftime checks the conversions of strftime.
func TestStrftime(t *testing.T) {
	tm := time.Date(2026, time.March, 5, 14, 7, 9, 0, time.UTC)
	for layout, want := range map[string]string{
		"%a %A %b %B":    "Thu Thursday Mar March",
		"%d %e %j %m %y": "05  5 064 03 26",
		"%H %I %k %l %p": "14 02 14  2 PM",
		"%M %S %s":       "07 09 1772719629",
		"%F %T %D":       "2026-03-05 14:07:09 03/05/26",
		"%u %w %V %%":    "4 4 10 %",
		"%-d %_m %q":     "5  3 %q",
	} {
		if got := strftime(layout, tm); got != want {
			t.Errorf("strftime(%q) = %q, want %q", layout, got, want)
		}
	}
}
