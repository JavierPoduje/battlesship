// Package auth owns identity: callsign rules now; sessions, link codes and
// GitHub sign-in arrive in Phase 5.
package auth

import (
	"errors"
	"strings"
)

// Callsign errors, worded for the player.
var (
	ErrCallsignShape    = errors.New("3-16 chars · a-z 0-9 _ - · starts with a letter")
	ErrCallsignReserved = errors.New("that callsign is reserved")
	ErrCallsignTaken    = errors.New("that callsign is taken")
)

// reserved names could pass for the house, a bot or a role.
var reserved = map[string]bool{
	"admin": true, "administrator": true, "root": true, "system": true, "server": true,
	"battlesship": true, "moderator": true, "mod": true, "support": true, "staff": true,
	"guest": true, "anonymous": true, "deleted": true, "bot": true, "null": true, "undefined": true,
	"dinghy": true, "sonar": true, "kraken": true, "you": true, "me": true,
}

// NormalizeCallsign lowercases and trims; callsigns compare case-insensitively.
func NormalizeCallsign(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// ValidateCallsign checks a normalized callsign against the rules on the
// claim screen.
func ValidateCallsign(s string) error {
	if len(s) < 3 || len(s) > 16 || s[0] < 'a' || s[0] > 'z' {
		return ErrCallsignShape
	}
	for i := range len(s) {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' && c != '-' {
			return ErrCallsignShape
		}
	}
	if reserved[s] || strings.HasPrefix(s, "guest") {
		return ErrCallsignReserved
	}
	return nil
}
