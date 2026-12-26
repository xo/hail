package applet

import "testing"

// TestParseHostAddr checks the forms of an address that inet_aton takes.
func TestParseHostAddr(t *testing.T) {
	for in, want := range map[string]string{
		"127.1": "127.0.0.1", "0x7f000001": "127.0.0.1", "1.2.3": "1.2.0.3", "010.0.0.1": "8.0.0.1", "2130706433": "127.0.0.1",
		"::ffff:1.2.3.4": "1.2.3.4", "fe80::1%eth0": "fe80::1%eth0",
		"": "", "1.2.3.4.5": "", "1.2.3.256": "", "256.1": "", "1..2": "", "a.b": "", "1.2.3.": "", "4294967296": "", "1_0.1": "", "0b1.1": "",
	} {
		got, err := ParseHostAddr(in)
		if want == "" {
			if err == nil {
				t.Errorf("ParseHostAddr(%q) = %v, want an error", in, got)
			}
			continue
		}
		if err != nil || got.String() != want {
			t.Errorf("ParseHostAddr(%q) = %v, %v, want %s", in, got, err, want)
		}
	}
}
