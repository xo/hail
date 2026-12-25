package applet

import (
	"reflect"
	"slices"
	"testing"
)

// TestSIDNumber checks the numbers of SIDs with those that id of Git Bash
// prints, and the way back from each number.
func TestSIDNumber(t *testing.T) {
	machine := sidValue{5, []uint32{21, 1, 2, 3}}
	domain := sidValue{5, []uint32{21, 7, 8, 9}}
	for _, tt := range []struct {
		name string
		sid  sidValue
		id   int
		// back is true when the number leads back to the SID.
		back bool
	}{
		{"SYSTEM", sidValue{5, []uint32{18}}, 18, true},
		{"INTERACTIVE", sidValue{5, []uint32{4}}, 4, true},
		{"Local account", sidValue{5, []uint32{113}}, 113, true},
		{"Administrators", sidValue{5, []uint32{32, 544}}, 544, true},
		{"Users", sidValue{5, []uint32{32, 545}}, 545, true},
		{"a user of the machine", machine.child(1001), 197609, true},
		{"None", machine.child(513), 197121, true},
		{"a user of the domain", domain.child(1105), 1049681, true},
		{"NTLM Authentication", sidValue{5, []uint32{64, 10}}, 262154, true},
		{"Everyone", sidValue{1, []uint32{0}}, 65792, true},
		{"LOCAL", sidValue{2, []uint32{0}}, 66048, true},
		{"CONSOLE LOGON", sidValue{2, []uint32{1}}, 66049, true},
		{"Medium Mandatory Level", sidValue{16, []uint32{8192}}, 401408, true},
		{"High Mandatory Level", sidValue{16, []uint32{12288}}, 405504, true},
		{"a logon session", sidValue{5, []uint32{5, 0, 123456}}, 4095, false},
		{"Microsoft Entra ID", sidValue{12, []uint32{1, 2, 3, 4, 5}}, 4096, false},
		{"a service", sidValue{5, []uint32{80, 1, 2, 3, 4, 5}}, noID, false},
		{"no numbers", sidValue{5, nil}, noID, false},
	} {
		if got := sidNumber(tt.sid, machine); got != tt.id {
			t.Errorf("%s: got %d, want %d", tt.name, got, tt.id)
		}
		back := slices.ContainsFunc(numberSIDs(tt.id, machine, domain), func(s sidValue) bool {
			return reflect.DeepEqual(s, tt.sid)
		})
		if back != tt.back {
			t.Errorf("%s: %d leads back: %v, want %v", tt.name, tt.id, back, tt.back)
		}
	}
	if got := numberSIDs(sidDomain+500, machine, sidValue{}); got != nil {
		t.Errorf("without a domain, got %v", got)
	}
}
