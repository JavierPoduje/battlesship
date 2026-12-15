package auth

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateCallsign(t *testing.T) {
	for in, want := range map[string]error{
		"kestrel": nil, "k3_-x": nil, "abc": nil, "abcdefghijklmnop": nil,
		"ab": ErrCallsignShape, "abcdefghijklmnopq": ErrCallsignShape, "1abc": ErrCallsignShape,
		"Kestrel": ErrCallsignShape, "kes trel": ErrCallsignShape, "kés": ErrCallsignShape, "\x1b[31m": ErrCallsignShape,
		"admin": ErrCallsignReserved, "kraken": ErrCallsignReserved, "guest-42": ErrCallsignReserved,
	} {
		if got := ValidateCallsign(in); !errors.Is(got, want) {
			t.Errorf("%q: %v, want %v", in, got, want)
		}
	}
	if NormalizeCallsign("  KesTrel ") != "kestrel" {
		t.Fatal("normalize")
	}
}

func TestLinkCodes(t *testing.T) {
	seen := map[string]bool{}
	for range 1000 {
		c := NewLinkCode()
		if NormalizeLinkCode(c) != c || NormalizeLinkCode(strings.ToLower(strings.ReplaceAll(c, "-", ""))) != c {
			t.Fatalf("%q does not round-trip", c)
		}
		seen[c] = true
	}
	if len(seen) < 990 {
		t.Fatalf("only %d distinct codes in 1000", len(seen))
	}
	for _, bad := range []string{"", "K7Q-2M", "K7Q-2MXX", "K0Q-2MX", "K7Q 2MX", "<script>"} {
		if NormalizeLinkCode(bad) != "" {
			t.Fatalf("%q accepted", bad)
		}
	}
}
