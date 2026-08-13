// Package user holds the User aggregate. The aggregate keeps
// invariants about the email and display name that the persistence
// layer is too low-level to enforce.
package user

import (
	"errors"
	"net/mail"
	"strings"
	"time"

	"github.com/wishlist/identity/internal/domain/identifier"
)

// Aggregate invariants and limits.
const (
	DisplayNameMin = 1
	DisplayNameMax = 64
	EmailMaxLen    = 320
	// The default locale when the client does not specify one.
	defaultLocale = "en-US"
)

// User is the aggregate root. Email is normalised (lowercased, trimmed)
// at the edge and never carries PII outside the trust boundary.
type User struct {
	id          identifier.UserID
	email       Email
	displayName DisplayName
	locale      string
	createdAt   time.Time
	deletedAt   *time.Time
}

// New constructs a new user. Email and displayName are validated.
func New(id identifier.UserID, rawEmail string, displayName string, locale string, now time.Time) (*User, error) {
	email, err := ParseEmail(rawEmail)
	if err != nil {
		return nil, err
	}
	dn, err := ParseDisplayName(displayName)
	if err != nil {
		return nil, err
	}
	if locale == "" {
		locale = defaultLocale
	}
	return &User{
		id:          id,
		email:       email,
		displayName: dn,
		locale:      locale,
		createdAt:   now,
	}, nil
}

// Reconstruct rebuilds a user from persistence. Skips validation
// because the data is already known good; the persistence layer
// guarantees the column shapes.
func Reconstruct(id identifier.UserID, email Email, displayName DisplayName, locale string, createdAt time.Time, deletedAt *time.Time) *User {
	return &User{
		id:          id,
		email:       email,
		displayName: displayName,
		locale:      locale,
		createdAt:   createdAt,
		deletedAt:   deletedAt,
	}
}

// ID returns the user id.
func (u *User) ID() identifier.UserID { return u.id }

// Email returns the validated email value object.
func (u *User) Email() Email { return u.email }

// DisplayName returns the validated display name.
func (u *User) DisplayName() DisplayName { return u.displayName }

// Locale returns the BCP-47 locale.
func (u *User) Locale() string { return u.locale }

// CreatedAt returns the creation timestamp.
func (u *User) CreatedAt() time.Time { return u.createdAt }

// DeletedAt returns the deletion timestamp if soft-deleted.
func (u *User) DeletedAt() *time.Time { return u.deletedAt }

// Email is a lowercased, trimmed RFC 5322 email address.
type Email string

// ParseEmail validates and normalises an email address.
func ParseEmail(s string) (Email, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", errors.New("email is required")
	}
	if len(s) > EmailMaxLen {
		return "", errors.New("email too long")
	}
	addr, err := mail.ParseAddress(s)
	if err != nil {
		return "", err
	}
	return Email(strings.ToLower(addr.Address)), nil
}

// String returns the email as a string.
func (e Email) String() string { return string(e) }

// DisplayName is a non-empty, length-bounded display name.
type DisplayName string

// ParseDisplayName validates a display name.
func ParseDisplayName(s string) (DisplayName, error) {
	t := strings.TrimSpace(s)
	if len(t) < DisplayNameMin {
		return "", errors.New("displayName is required")
	}
	if len(t) > DisplayNameMax {
		return "", errors.New("displayName too long")
	}
	return DisplayName(t), nil
}

// String returns the display name as a string.
func (d DisplayName) String() string { return string(d) }
