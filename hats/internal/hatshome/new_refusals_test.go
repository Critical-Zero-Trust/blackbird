package hatshome

import (
	"net"
	"testing"
)

// otherAddr is an address that is not a TCP address.
type otherAddr struct{}

func (otherAddr) Network() string { return "unix" }
func (otherAddr) String() string  { return "/x" }

type oddListener struct {
	*stubListener
	addr net.Addr
}

func (l oddListener) Addr() net.Addr { return l.addr }

// Every refusal of New is driven with the input that causes it and its sentence is read.
func TestNewRefusalsAndTheirSentences(t *testing.T) {
	tk, _ := NewTicket()
	ok4 := func() net.Listener { return newStubListener(4000) }
	odd := func(a net.Addr) net.Listener { return oddListener{newStubListener(4000), a} }
	good := Options{Listeners: []net.Listener{ok4()}, Name: testName, Ticket: tk, Hat: "work", Backend: newFakeBackend()}
	cases := []struct {
		name string
		mod  func(o *Options)
		want string
	}{
		{"no listener", func(o *Options) { o.Listeners = nil }, "hatshome: one or two listeners are needed"},
		{"three listeners", func(o *Options) {
			o.Listeners = []net.Listener{ok4(), newStubListener6(4000), ok4()}
		}, "hatshome: one or two listeners are needed"},
		{"no backend", func(o *Options) { o.Backend = nil }, "hatshome: no backend"},
		{"short ticket", func(o *Options) { o.Ticket = "short" }, "hatshome: ticket must be 32 to 128 characters of letters, digits, '-' and '_'"},
		{"bad name", func(o *Options) { o.Name = "not-from-newname" }, "hatshome: name must come from NewName"},
		{"no hat", func(o *Options) { o.Hat = "" }, "hatshome: the hat the page is started for must be named"},
		{"not a TCP listener", func(o *Options) { o.Listeners = []net.Listener{odd(otherAddr{})} }, "hatshome: listener is not a TCP listener"},
		{"port zero", func(o *Options) { o.Listeners = []net.Listener{newStubListener(0)} }, "hatshome: listener must be bound to a loopback address on a port, not 127.0.0.1:0"},
		{"zone", func(o *Options) {
			o.Listeners = []net.Listener{odd(&net.TCPAddr{IP: net.IPv6loopback, Port: 4000, Zone: "en0"})}
		}, "hatshome: listener must be bound to a loopback address on a port, not [::1%en0]:4000"},
		{"not loopback", func(o *Options) {
			o.Listeners = []net.Listener{odd(&net.TCPAddr{IP: net.IPv4(192, 0, 2, 7), Port: 4000})}
		}, "hatshome: listener must be bound to 127.0.0.1 or [::1], not 192.0.2.7:4000"},
		{"two ports", func(o *Options) {
			o.Listeners = []net.Listener{newStubListener(4000), newStubListener6(4001)}
		}, "hatshome: the listeners must share one port"},
	}
	for _, c := range cases {
		o := good
		o.Listeners = []net.Listener{ok4()}
		c.mod(&o)
		_, err := New(o)
		if err == nil || err.Error() != c.want {
			t.Errorf("%s: got %v, want %q", c.name, err, c.want)
		}
	}
	// control: the unmodified options are accepted
	o := good
	o.Listeners = []net.Listener{ok4()}
	if _, err := New(o); err != nil {
		t.Errorf("control: %v", err)
	}
}
