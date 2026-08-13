// Package apperrors defines the application-level errors that the domain
// and application layers can return. Handlers map these to HTTP Problem
// responses. The domain layer does NOT import any HTTP framework and
// therefore must not produce HTTP-specific types.
package apperrors

import (
	"errors"
	"fmt"
)

// Kind is a small, stable taxonomy of failure modes. Mapping Kind to
// HTTP status happens in the HTTP adapter, not here. This is the
// "domain decides, adapter translates" pattern.
type Kind int

const (
	KindUnknown Kind = iota
	KindValidation
	KindNotFound
	KindConflict
	KindUnauthorized
	KindForbidden
	KindRateLimited
	KindIdempotencyConflict
	KindInternal
)

// Error is a typed application error. The fields are public to keep
// the type cheap; the rules for how they are interpreted live in the
// HTTP adapter.
type Error struct {
	Kind    Kind
	Code    string // stable machine-readable sub-code, see contracts
	Message string // human-readable, may change wording
	Cause   error  // wrapped lower-level error, never serialized
	Fields  []FieldError
}

// FieldError mirrors the per-field validation issue used by the
// Problem schema in contracts/common/errors.yaml.
type FieldError struct {
	Field   string
	Code    string
	Message string
}

// Error implements the error interface.
func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	if e.Cause != nil {
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Message, e.Cause)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// Unwrap exposes the underlying cause for errors.Is/As.
func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// Is allows errors.Is to match by Kind.
func (e *Error) Is(target error) bool {
	var other *Error
	if !errors.As(target, &other) {
		return false
	}
	return e.Kind == other.Kind
}

// New constructs an application error from the given parts.
func New(kind Kind, code, message string) *Error {
	return &Error{Kind: kind, Code: code, Message: message}
}

// Wrap wraps a lower-level error with a Kind and code.
func Wrap(kind Kind, code, message string, cause error) *Error {
	return &Error{Kind: kind, Code: code, Message: message, Cause: cause}
}

// WithFields attaches field-level validation issues.
func (e *Error) WithFields(fields ...FieldError) *Error {
	e.Fields = append([]FieldError(nil), fields...)
	return e
}

// As is a convenience over errors.As.
func As(err error) (*Error, bool) {
	var e *Error
	if errors.As(err, &e) {
		return e, true
	}
	return nil, false
}
