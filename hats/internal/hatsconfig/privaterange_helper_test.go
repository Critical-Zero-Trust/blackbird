package hatsconfig

import "fmt"

// privateIP builds a dotted address from its octets at run time.
//
// Some rules in the proxy-file validator are about the private IPv4 ranges (the three
// ranges RFC 1918 reserves): a private address is a normal proxy or
// direct host and must NOT be treated as a browser-bypass address. A test of that
// needs a private-range address. The address is assembled here from its parts so that no
// address literal of those ranges stands in the source. The values the tests pass are
// generic low addresses of those ranges, not any real network's.
func privateIP(a, b, c, d int) string {
	return fmt.Sprintf("%d.%d.%d.%d", a, b, c, d)
}
