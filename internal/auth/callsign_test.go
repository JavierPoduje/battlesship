package auth

import (
	"errors"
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
