package jwt_test

import (
	"context"
	"testing"
	"time"

	"github.com/wishlist/identity/internal/domain/identifier"
	"github.com/wishlist/identity/internal/jwt"
)

// memKeyStore is an in-memory implementation of jwt.KeyStore for tests.
type memKeyStore struct {
	keys map[string]*jwt.StoredKey
}

func (m *memKeyStore) LoadOrCreate(ctx context.Context) (*jwt.StoredKey, error) {
	if k, ok := m.keys["test-kid"]; ok {
		return k, nil
	}
	// Lazy-init for the no-target tests.
	k, _, err := jwt.GenerateTestKey()
	if err != nil {
		return nil, err
	}
	m.keys["test-kid"] = k
	return k, nil
}

func (m *memKeyStore) FindByKID(ctx context.Context, kid string) (*jwt.StoredKey, error) {
	k, ok := m.keys[kid]
	if !ok {
		return nil, jwt.ErrTokenInvalid
	}
	return k, nil
}

func TestIssueAndVerify_JWTRoundTrip(t *testing.T) {
	t.Parallel()
	// Generate a keypair directly.
	priv, _, err := jwt.GenerateTestKey()
	if err != nil {
		t.Fatalf("GenerateTestKey: %v", err)
	}
	store := &memKeyStore{keys: map[string]*jwt.StoredKey{
		"test-kid": priv,
	}}
	svc := &jwt.Service{Keys: store, Issuer: "identity"}
	uid, _ := identifier.ParseUserID("01HQ3G4F2NA8E2W7XYZB3PNQ8K")
	tok, _, err := svc.IssueToken(context.Background(), uid, "bff", 1*time.Minute)
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}
	claims, err := svc.Verify(context.Background(), tok, "bff")
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if claims.Subject != "01HQ3G4F2NA8E2W7XYZB3PNQ8K" {
		t.Errorf("Subject: got %s, want 01HQ3G4F2NA8E2W7XYZB3PNQ8K", claims.Subject)
	}
	if claims.Audience != "bff" {
		t.Errorf("Audience: got %s, want bff", claims.Audience)
	}
}

func TestVerify_RejectsExpired(t *testing.T) {
	t.Parallel()
	// Issue a token with a tiny TTL and let it expire.
	priv, _, err := jwt.GenerateTestKey()
	if err != nil {
		t.Fatalf("GenerateTestKey: %v", err)
	}
	store := &memKeyStore{keys: map[string]*jwt.StoredKey{
		"test-kid": priv,
	}}
	svc := &jwt.Service{Keys: store, Issuer: "identity"}
	uid, _ := identifier.ParseUserID("01HQ3G4F2NA8E2W7XYZB3PNQ8K")
	tok, _, err := svc.IssueToken(context.Background(), uid, "bff", -1*time.Minute)
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}
	if _, err := svc.Verify(context.Background(), tok, "bff"); err == nil {
		t.Fatal("expected verify to fail for expired token")
	}
}

func TestVerify_RejectsWrongAudience(t *testing.T) {
	t.Parallel()
	priv, _, err := jwt.GenerateTestKey()
	if err != nil {
		t.Fatalf("GenerateTestKey: %v", err)
	}
	store := &memKeyStore{keys: map[string]*jwt.StoredKey{
		"test-kid": priv,
	}}
	svc := &jwt.Service{Keys: store, Issuer: "identity"}
	uid, _ := identifier.ParseUserID("01HQ3G4F2NA8E2W7XYZB3PNQ8K")
	tok, _, err := svc.IssueToken(context.Background(), uid, "bff", 1*time.Minute)
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}
	if _, err := svc.Verify(context.Background(), tok, "different-aud"); err == nil {
		t.Fatal("expected verify to fail for wrong audience")
	}
}
