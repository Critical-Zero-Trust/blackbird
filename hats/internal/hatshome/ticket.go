package hatshome

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
)

// NewTicket returns a one-time ticket of 256 random bits, base64url without
// padding (43 characters).
func NewTicket() (string, error) { return randomToken() }

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// secretEqual compares two secrets in constant time, whatever their lengths.
func secretEqual(a, b string) bool {
	ha := sha256.Sum256([]byte(a))
	hb := sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(ha[:], hb[:]) == 1
}

func validTicketText(t string) bool {
	if len(t) < 32 || len(t) > 128 {
		return false
	}
	for _, c := range t {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}

var hexDigits = "0123456789abcdef"

// NewName returns the page's host label for one start: "h-" and 32 random hex
// digits (128 bits).
func NewName() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	out := make([]byte, 0, 34)
	out = append(out, 'h', '-')
	for _, v := range b {
		out = append(out, hexDigits[v>>4], hexDigits[v&15])
	}
	return string(out), nil
}

func validName(n string) bool {
	if len(n) != 34 || n[:2] != "h-" {
		return false
	}
	for _, c := range n[2:] {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
