package smtpclient

import "fmt"

// ErrorKind classifies a failure so the HTTP layer can map it to the right
// status code and error code without string-matching messages.
type ErrorKind int

const (
	// KindValidation covers malformed/missing X-SMTP-* headers — a client
	// mistake, not an upstream failure. Maps to HTTP 400.
	KindValidation ErrorKind = iota
	// KindConnectFailed covers DNS/dial/EHLO failures reaching the SMTP host.
	KindConnectFailed
	// KindTLSFailed covers STARTTLS/implicit-TLS handshake or certificate
	// verification failures.
	KindTLSFailed
	// KindAuthFailed covers the upstream SMTP server rejecting AUTH.
	KindAuthFailed
	// KindRejected covers the upstream SMTP server rejecting MAIL/RCPT/DATA.
	KindRejected
	// KindTimeout covers any phase exceeding its configured deadline.
	KindTimeout
)

// Error wraps an underlying error with a Kind the caller can switch on.
type Error struct {
	Kind ErrorKind
	Err  error
}

func (e *Error) Error() string { return e.Err.Error() }
func (e *Error) Unwrap() error { return e.Err }

func newError(kind ErrorKind, format string, args ...any) *Error {
	return &Error{Kind: kind, Err: fmt.Errorf(format, args...)}
}
