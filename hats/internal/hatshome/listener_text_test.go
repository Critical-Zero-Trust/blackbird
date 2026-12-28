package hatshome

import (
	"net"
	"strings"
	"testing"
)

// Two listeners of one address family are refused with a sentence that names the
// family. The listeners are in-memory stand-ins, so no socket is bound and the test
// does not depend on the Mac having an IPv6 loopback address.
func TestListeners_TwoOfOneFamilyRefusedWithText(t *testing.T) {
	tk, _ := NewTicket()
	for _, c := range []struct {
		name string
		ls   []net.Listener
		text string
	}{
		{"two IPv4", []net.Listener{newStubListener(4000), newStubListener(4000)}, "hatshome: two IPv4 listeners"},
		{"two IPv6", []net.Listener{newStubListener6(4000), newStubListener6(4000)}, "hatshome: two IPv6 listeners"},
	} {
		_, err := New(Options{Listeners: c.ls, Name: testName, Ticket: tk, Hat: "work", Backend: newFakeBackend()})
		if err == nil {
			t.Errorf("%s: accepted", c.name)
			continue
		}
		if !strings.Contains(err.Error(), c.text) {
			t.Errorf("%s: error %q does not hold %q", c.name, err.Error(), c.text)
		}
	}
	// Control: one of each family on one port is accepted.
	if _, err := New(Options{Listeners: []net.Listener{newStubListener(4000), newStubListener6(4000)}, Name: testName, Ticket: tk, Hat: "work", Backend: newFakeBackend()}); err != nil {
		t.Errorf("control: %v", err)
	}
}
