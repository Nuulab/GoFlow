package receipt

// Code names one way a receipt can fail. The codes are stable strings, safe
// to store, return from an API and match on.
type Code string

// The failure codes, in the order Verify checks them (CodeMalformed and
// CodeFloat can come from any step that encodes the statement).
const (
	CodeVersion      Code = "receipt_version_unsupported"
	CodeScope        Code = "receipt_scope_invalid"
	CodeIDFormat     Code = "receipt_id_invalid"
	CodeKeyID        Code = "receipt_key_id_mismatch"
	CodeUntrustedKey Code = "receipt_unknown_key"
	CodeIssuedAt     Code = "receipt_issued_at_skew"
	CodeSignature    Code = "receipt_signature_invalid"
	CodeStale        Code = "receipt_stale"
	CodeMalformed    Code = "receipt_malformed"
	CodeFloat        Code = "receipt_float_not_allowed"
)

// Error is the one error type of this package: a code and a detail.
// errors.Is(err, ErrSignature) matches any *Error with the same code.
type Error struct {
	Code   Code
	Detail string
}

func (e *Error) Error() string {
	if e.Detail == "" {
		return string(e.Code)
	}
	return string(e.Code) + ": " + e.Detail
}

// Is reports whether target is an *Error with the same code.
func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t.Code == e.Code
}

func newError(c Code, detail string) *Error { return &Error{Code: c, Detail: detail} }

// Sentinels for errors.Is, one per failure.
var (
	ErrVersion      = &Error{Code: CodeVersion}
	ErrScope        = &Error{Code: CodeScope}
	ErrIDFormat     = &Error{Code: CodeIDFormat}
	ErrKeyID        = &Error{Code: CodeKeyID}
	ErrUntrustedKey = &Error{Code: CodeUntrustedKey}
	ErrIssuedAt     = &Error{Code: CodeIssuedAt}
	ErrSignature    = &Error{Code: CodeSignature}
	ErrStale        = &Error{Code: CodeStale}
	ErrMalformed    = &Error{Code: CodeMalformed}
	ErrFloat        = &Error{Code: CodeFloat}
)
