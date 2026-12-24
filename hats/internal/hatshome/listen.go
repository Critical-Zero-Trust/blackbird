package hatshome

import (
	"errors"
	"fmt"
	"net"
	"syscall"
)

type listenFunc func(network, address string) (net.Listener, error)

// Listen opens the loopback listeners: 127.0.0.1 on a port the system picks and
// [::1] on the same port. If another program holds that port on [::1], it tries
// another port. If the Mac has no IPv6 loopback, 127.0.0.1 alone is returned.
func Listen() ([]net.Listener, error) { return listenWith(net.Listen) }

func listenWith(lf listenFunc) ([]net.Listener, error) {
	var last error
	for attempt := 0; attempt < 20; attempt++ {
		l4, err := lf("tcp4", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		port := l4.Addr().(*net.TCPAddr).Port
		l6, err := lf("tcp6", fmt.Sprintf("[::1]:%d", port))
		if err == nil {
			return []net.Listener{l4, l6}, nil
		}
		if noIPv6(err) {
			return []net.Listener{l4}, nil
		}
		last = err
		_ = l4.Close()
	}
	_ = last
	return nil, errors.New("no port was free on both loopback addresses after 20 tries; another program on this Mac is holding ports. Close it and run the command again")
}

func noIPv6(err error) bool {
	return errors.Is(err, syscall.EADDRNOTAVAIL) || errors.Is(err, syscall.EAFNOSUPPORT) || errors.Is(err, syscall.EPROTONOSUPPORT)
}
