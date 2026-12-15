package auth

import (
	"crypto/rand"
	"strings"
	"time"
)

// Link codes join a browser and a terminal: "K7Q-2MX", single use.
const (
	LinkTTL    = 2 * time.Minute
	SessionTTL = 30 * 24 * time.Hour
)

const linkAlphabet = "ABCDEFGHJKMNPQRSTVWXYZ23456789" // no 0/O, 1/I/L, U

// NewLinkCode returns a fresh code.
func NewLinkCode() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = linkAlphabet[int(b[i])%len(linkAlphabet)]
	}
	return string(b[:3]) + "-" + string(b[3:])
}

// NormalizeLinkCode accepts a code typed in any case, with or without the
// dash; anything else becomes "".
func NormalizeLinkCode(c string) string {
	c = strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(c), "-", ""))
	if len(c) != 6 || strings.Trim(c, linkAlphabet) != "" {
		return ""
	}
	return c[:3] + "-" + c[3:]
}
