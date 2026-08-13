package user_test

import (
	"testing"
	"time"

	"github.com/wishlist/identity/internal/domain/user"
)

func TestParseEmail_LowercasesAndTrims(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"already clean", "alex@example.com", "alex@example.com"},
		{"upper case", "ALEX@EXAMPLE.COM", "alex@example.com"},
		{"mixed case", "Alex@Example.com", "alex@example.com"},
		{"leading whitespace", "   alex@example.com", "alex@example.com"},
		{"trailing whitespace", "alex@example.com\t", "alex@example.com"},
		{"both", "  Alex@Example.com\n", "alex@example.com"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e, err := user.ParseEmail(tc.in)
			if err != nil {
				t.Fatalf("ParseEmail(%q): %v", tc.in, err)
			}
			if got := e.String(); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseEmail_RejectsInvalid(t *testing.T) {
	t.Parallel()
	cases := []string{
		"",
		"   ",
		"alexexample.com",
		"alex@@example.com",
		"@example.com",
		"alex@",
	}
	for _, in := range cases {
		t.Run(in, func(t *testing.T) {
			if _, err := user.ParseEmail(in); err == nil {
				t.Fatalf("ParseEmail(%q) returned nil error; want error", in)
			}
		})
	}
}

func TestParseDisplayName_Validates(t *testing.T) {
	t.Parallel()
	if _, err := user.ParseDisplayName(""); err == nil {
		t.Fatal("empty name should fail")
	}
	if _, err := user.ParseDisplayName("a"); err != nil {
		t.Fatalf("one-char name should pass: %v", err)
	}
	if _, err := user.ParseDisplayName(string(make([]byte, 65))); err == nil {
		t.Fatal("65-char name should fail")
	}
}

func TestNew_RejectsBadEmail(t *testing.T) {
	t.Parallel()
	if _, err := user.New("01HQ3G4F2NA8E2W7XYZB3PNQ8K", "not-an-email", "Alex", "en-US", time.Now().UTC()); err == nil {
		t.Fatal("invalid email should fail")
	}
}

func TestNew_DefaultsLocale(t *testing.T) {
	t.Parallel()
	u, err := user.New("01HQ3G4F2NA8E2W7XYZB3PNQ8K", "alex@example.com", "Alex", "", time.Now().UTC())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if u.Locale() != "en-US" {
		t.Fatalf("locale default: got %q, want en-US", u.Locale())
	}
}
