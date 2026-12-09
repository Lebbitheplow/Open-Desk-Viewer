package enrollment

import (
	"strings"
	"testing"
)

func TestRandomClaimCodeShape(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 500; i++ {
		code, err := randomClaimCode()
		if err != nil {
			t.Fatalf("randomClaimCode: %v", err)
		}
		if len(code) != claimCodeLen+1 || code[4] != '-' {
			t.Fatalf("code %q is not XXXX-XXXX", code)
		}
		for _, r := range strings.ReplaceAll(code, "-", "") {
			if !strings.ContainsRune(claimAlphabet, r) {
				t.Fatalf("code %q has %q, outside the unambiguous alphabet", code, r)
			}
		}
		// Round-trips through the normaliser unchanged.
		if got := NormalizeClaimCode(code); got != code {
			t.Fatalf("NormalizeClaimCode(%q) = %q", code, got)
		}
		seen[code] = true
	}
	if len(seen) < 495 {
		t.Fatalf("only %d distinct codes in 500; generator is not random enough", len(seen))
	}
}

func TestNormalizeClaimCode(t *testing.T) {
	for in, want := range map[string]string{
		"ABCD-EFGH":                            "ABCD-EFGH",
		"abcd-efgh":                            "ABCD-EFGH",
		"abcdefgh":                             "ABCD-EFGH",
		" ab cd-ef gh ":                        "ABCD-EFGH",
		"ABCD" + string(rune(0x2014)) + "EFGH": "ABCD-EFGH", // a long dash pasted from a chat message
		// Symbols outside the alphabet are dropped, so an ambiguous 0 or 1
		// typed by mistake leaves a short code that matches nothing rather
		// than a different claim.
		"ABC0-EFGH": "ABCEFGH",
		"":          "",
	} {
		if got := NormalizeClaimCode(in); got != want {
			t.Errorf("NormalizeClaimCode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRandomSecretIsLongAndDistinct(t *testing.T) {
	a, err := randomSecret()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := randomSecret()
	if len(a) < 40 || a == b {
		t.Fatalf("secrets %q and %q are too short or equal", a, b)
	}
	// The minted enrollment token's display prefix is the first eight bytes.
	if len(a[:8]) != 8 {
		t.Fatal("secret shorter than its prefix")
	}
}
