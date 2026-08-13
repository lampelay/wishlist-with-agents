package credential_test

import (
	"strings"
	"testing"

	"github.com/wishlist/identity/internal/domain/credential"
)

func TestValidatePassword_AcceptsValid(t *testing.T) {
	t.Parallel()
	good := []string{
		"correct-horse-battery-staple-42",
		"P@ssw0rd12345",
		"abcdefghij1A",
	}
	for _, pw := range good {
		if err := credential.ValidatePassword(pw); err != nil {
			t.Fatalf("ValidatePassword(%q) = %v; want nil", pw, err)
		}
	}
}

func TestValidatePassword_RejectsInvalid(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		pw   string
	}{
		{"empty", ""},
		{"too short", "Ab1"},
		{"no lowercase", "ABCDEFGHIJK1"},
		{"no uppercase", "abcdefghijk1"},
		{"no digit", "Abcdefghijkl"},
		{"too long", strings.Repeat("a", 257) + "A1"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := credential.ValidatePassword(tc.pw); err == nil {
				t.Fatalf("expected error for %q", tc.pw)
			}
		})
	}
}

func TestHashAndVerify_Positive(t *testing.T) {
	t.Parallel()
	pw := "correct-horse-battery-staple-42"
	h, err := credential.HashPassword(pw)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	encoded := h.Encode()
	if !strings.HasPrefix(encoded, "$argon2id$") {
		t.Fatalf("encoded hash missing argon2id prefix: %s", encoded)
	}
	ok, err := credential.VerifyPassword(pw, encoded)
	if err != nil {
		t.Fatalf("VerifyPassword: %v", err)
	}
	if !ok {
		t.Fatal("VerifyPassword returned false")
	}
}

func TestVerifyPassword_Negative(t *testing.T) {
	t.Parallel()
	h, err := credential.HashPassword("correct-horse-battery-staple-42")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	encoded := h.Encode()
	ok, err := credential.VerifyPassword("wrong-password", encoded)
	if err != nil {
		t.Fatalf("VerifyPassword: %v", err)
	}
	if ok {
		t.Fatal("VerifyPassword returned true for wrong password")
	}
}

func TestDecode_RoundTrip(t *testing.T) {
	t.Parallel()
	h, err := credential.HashPassword("correct-horse-battery-staple-42")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	encoded := h.Encode()
	decoded, err := credential.Decode(encoded)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if decoded.Encode() != encoded {
		t.Fatalf("encode round-trip mismatch: %s vs %s", decoded.Encode(), encoded)
	}
}
