package apperrors_test

import (
	"errors"
	"testing"

	"github.com/wishlist/identity/internal/domain/apperrors"
)

func TestAs_MatchesTypedError(t *testing.T) {
	t.Parallel()
	err := apperrors.New(apperrors.KindNotFound, "user_not_found", "user not found")
	var got *apperrors.Error
	if !errors.As(err, &got) {
		t.Fatal("expected errors.As to match")
	}
	if got.Kind != apperrors.KindNotFound {
		t.Fatalf("got kind %v, want NotFound", got.Kind)
	}
}

func TestAs_NilWhenOtherError(t *testing.T) {
	t.Parallel()
	if _, ok := apperrors.As(errors.New("plain")); ok {
		t.Fatal("expected errors.As to fail on plain error")
	}
}

func TestWithFields_AttachesFields(t *testing.T) {
	t.Parallel()
	err := apperrors.New(apperrors.KindValidation, "validation_failed", "bad input").
		WithFields(apperrors.FieldError{Field: "email", Code: "invalid"})
	if len(err.Fields) != 1 {
		t.Fatalf("expected 1 field, got %d", len(err.Fields))
	}
}
