package identifier_test

import (
	"testing"

	"github.com/wishlist/identity/internal/domain/identifier"
)

func TestParseUserID(t *testing.T) {
	t.Parallel()
	if _, err := identifier.ParseUserID(""); err == nil {
		t.Fatal("empty should fail")
	}
	if _, err := identifier.ParseUserID("not-a-ulid"); err == nil {
		t.Fatal("invalid format should fail")
	}
	if _, err := identifier.ParseUserID("01HQ3G4F2NA8E2W7XYZB3PNQ8K"); err != nil {
		t.Fatalf("valid ULID should pass: %v", err)
	}
}

func TestNewUserID(t *testing.T) {
	t.Parallel()
	a := identifier.NewUserID()
	b := identifier.NewUserID()
	if a == b {
		t.Fatal("two new user ids should differ")
	}
	if _, err := identifier.ParseUserID(a.String()); err != nil {
		t.Fatalf("minted id should validate: %v", err)
	}
}
