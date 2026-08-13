package testkit

// Sample emails used by unit + integration tests. They are intentionally
// stable so cross-service snapshots don't shift. None of these resolve to a
// real mailbox; tests must never send real email.
var (
	// SampleUserEmail is a typical "good" email used by registration happy-path
	// tests. It is lowercased and has a single label on each side.
	SampleUserEmail = "alex@example.com"

	// SampleUserEmailMixedCase is the same mailbox in mixed case; the server
	// MUST normalize to lowercased and treat it as a duplicate of
	// SampleUserEmail at the credentials lookup layer.
	SampleUserEmailMixedCase = "Alex@Example.COM"

	// SampleUserEmailWithSpaces has trailing/leading whitespace; the server
	// MUST trim before storing.
	SampleUserEmailWithSpaces = "  alex@example.com  "

	// SampleUnknownEmail is used to test the "always 202" password-reset
	// endpoint (no email enumeration).
	SampleUnknownEmail = "ghost@example.com"
)

// SampleEmailSalt is the deterministic salt unit tests use when asserting
// the canonical `EmailHash` shape. Integration tests pass through the real
// server-side salt configured in the test environment; the value below is
// only used by `internal/domain/emailhash` tests when there is no live
// config to read.
const SampleEmailSalt = "test-salt-do-not-use-in-prod"
