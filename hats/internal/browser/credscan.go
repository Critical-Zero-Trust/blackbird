package browser

import (
	"fmt"
	"regexp"
)

// secretPatterns are the shapes of secret values; they are kept in this package so that
// it imports nothing outside itself.
var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`-----BEGIN`),
	regexp.MustCompile(`PRIVATE KEY`),
	// value = 6+ chars that are neither quotes nor whitespace, so a surrounding
	// "…" doesn't inflate the count (a 4-char quoted secret must not slip through).
	regexp.MustCompile(`(?i)\b(?:password|passphrase|passwd)\b["\s]*[:=]\s*"?[^"\s]{6,}`),
	regexp.MustCompile(`\b[0-9a-fA-F]{32,}\b`),     // long hex token
	regexp.MustCompile(`[A-Za-z0-9+/]{40,}={0,2}`), // long base64 token
	regexp.MustCompile(`\.p12\b`),
}

// scanSecrets fails closed if b contains a secret-shaped value.
func scanSecrets(b []byte) error {
	for _, re := range secretPatterns {
		if loc := re.FindIndex(b); loc != nil {
			return fmt.Errorf("fail-closed: projection contains a secret-shaped value matching %q — refusing (no secrets in the output)", re.String())
		}
	}
	return nil
}
