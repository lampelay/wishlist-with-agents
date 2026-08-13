package session_test

import (
	"net"
	"testing"
	"time"

	"github.com/wishlist/identity/internal/domain/identifier"
	"github.com/wishlist/identity/internal/domain/session"
)

func TestNew_CreatesActiveSession(t *testing.T) {
	t.Parallel()
	uid, err := identifier.ParseUserID("01HQ3G4F2NA8E2W7XYZB3PNQ8K")
	if err != nil {
		t.Fatalf("ParseUserID: %v", err)
	}
	now := time.Now().UTC()
	ip := net.ParseIP("127.0.0.1")
	s, err := session.New(uid, ip, "ua", now)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if !s.IsActive(now) {
		t.Fatal("fresh session should be active")
	}
	if s.RevokedAt() != nil {
		t.Fatal("fresh session should not be revoked")
	}
	if s.CSRFToken() == "" {
		t.Fatal("CSRF token should be set")
	}
}

func TestTouch_AdvancesLastSeen(t *testing.T) {
	t.Parallel()
	uid, _ := identifier.ParseUserID("01HQ3G4F2NA8E2W7XYZB3PNQ8K")
	now := time.Now().UTC()
	s, err := session.New(uid, nil, "", now)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	before := s.LastSeenAt()
	later := now.Add(1 * time.Hour)
	s.Touch(later)
	if !s.LastSeenAt().After(before) {
		t.Fatalf("LastSeenAt should advance: was %v, now %v", before, s.LastSeenAt())
	}
}

func TestRevoke_Idempotent(t *testing.T) {
	t.Parallel()
	uid, _ := identifier.ParseUserID("01HQ3G4F2NA8E2W7XYZB3PNQ8K")
	now := time.Now().UTC()
	s, err := session.New(uid, nil, "", now)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	s.Revoke(now)
	if s.IsActive(now) {
		t.Fatal("revoked session should be inactive")
	}
	s.Revoke(now) // idempotent
	if s.IsActive(now) {
		t.Fatal("revoked session should be inactive after second revoke")
	}
}

func TestIsActive_AfterExpiry(t *testing.T) {
	t.Parallel()
	uid, _ := identifier.ParseUserID("01HQ3G4F2NA8E2W7XYZB3PNQ8K")
	now := time.Now().UTC()
	s, err := session.New(uid, nil, "", now)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if !s.IsActive(now.Add(15 * 24 * time.Hour)) {
		t.Fatal("session should be active within TTL")
	}
	if s.IsActive(now.Add(15 * 24 * time.Hour + time.Second)) {
		t.Fatal("session should be inactive past TTL")
	}
}

func TestCheckCSRF_ConstantTime(t *testing.T) {
	t.Parallel()
	uid, _ := identifier.ParseUserID("01HQ3G4F2NA8E2W7XYZB3PNQ8K")
	now := time.Now().UTC()
	s, err := session.New(uid, nil, "", now)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if s.CheckCSRF("") {
		t.Fatal("empty csrf should fail")
	}
	if s.CheckCSRF("not-the-token") {
		t.Fatal("wrong csrf should fail")
	}
	if !s.CheckCSRF(s.CSRFToken()) {
		t.Fatal("matching csrf should pass")
	}
}

func TestParseSessionID_Validates(t *testing.T) {
	t.Parallel()
	if _, err := identifier.ParseSessionID(""); err == nil {
		t.Fatal("empty should fail")
	}
	if _, err := identifier.ParseSessionID("short"); err == nil {
		t.Fatal("too-short should fail")
	}
	if _, err := identifier.ParseSessionID("this-has-invalid-chars!@#"); err == nil {
		t.Fatal("invalid chars should fail")
	}
	if _, err := identifier.ParseSessionID("abcdefghijklmnopqrstuv"); err != nil {
		t.Fatalf("valid 22-char should pass: %v", err)
	}
}
