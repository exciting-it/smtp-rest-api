package smtpclient

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/smtp"
	"strconv"
	"time"
)

// Timeouts bounds each phase of an SMTP session so a hung upstream can
// never exhaust server resources.
type Timeouts struct {
	Dial      time.Duration
	Handshake time.Duration
	Send      time.Duration
}

// SendParams is everything needed to relay one already-built message.
type SendParams struct {
	Creds Credentials

	// EnvelopeFrom/EnvelopeTo are bare addresses used for MAIL FROM / RCPT
	// TO — distinct from the formatted header values baked into Message.
	EnvelopeFrom string
	EnvelopeTo   []string

	// Message is the complete RFC 5322 message, e.g. from mailmsg.Build.
	Message []byte
}

// newTLSConfig builds the TLS config used for both implicit TLS and
// STARTTLS. It never sets InsecureSkipVerify. Overridable only by tests in
// this package to inject a trusted test CA — production behavior is
// unchanged.
var newTLSConfig = func(serverName string) *tls.Config {
	return &tls.Config{
		ServerName: serverName,
		MinVersion: tls.VersionTLS12,
	}
}

// Send dials creds.Host, authenticates, and relays the message to every
// EnvelopeTo recipient. ctx bounds the dial phase; the handshake and send
// phases are bounded by their own configured timeouts via connection
// deadlines, independent of ctx, so a caller-side cancellation can't cut
// short a send another idempotency waiter depends on.
func Send(ctx context.Context, params SendParams, timeouts Timeouts) *Error {
	addr := net.JoinHostPort(params.Creds.Host, strconv.Itoa(params.Creds.Port))

	dialCtx, cancel := context.WithTimeout(ctx, timeouts.Dial)
	defer cancel()

	conn, err := dial(dialCtx, addr, params.Creds)
	if err != nil {
		return err
	}
	defer conn.Close()

	client, closeErr := smtp.NewClient(conn, params.Creds.Host)
	if closeErr != nil {
		return newError(KindConnectFailed, "initializing SMTP client: %w", closeErr)
	}
	defer client.Close()

	if err := conn.SetDeadline(time.Now().Add(timeouts.Handshake)); err != nil {
		return newError(KindConnectFailed, "setting handshake deadline: %w", err)
	}

	if err := client.Hello("smtp-rest-api"); err != nil {
		return classify(err, KindConnectFailed)
	}

	if params.Creds.Security == SecurityStartTLS {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return newError(KindTLSFailed, "upstream server does not support STARTTLS")
		}
		if err := client.StartTLS(newTLSConfig(params.Creds.Host)); err != nil {
			return classify(err, KindTLSFailed)
		}
	}

	auth := smtp.PlainAuth("", params.Creds.Username, params.Creds.Password, params.Creds.Host)
	if err := client.Auth(auth); err != nil {
		return classify(err, KindAuthFailed)
	}

	if err := conn.SetDeadline(time.Now().Add(timeouts.Send)); err != nil {
		return newError(KindConnectFailed, "setting send deadline: %w", err)
	}

	if err := client.Mail(params.EnvelopeFrom); err != nil {
		return classify(err, KindRejected)
	}
	for _, rcpt := range params.EnvelopeTo {
		if err := client.Rcpt(rcpt); err != nil {
			return classify(err, KindRejected)
		}
	}
	wc, dataErr := client.Data()
	if dataErr != nil {
		return classify(dataErr, KindRejected)
	}
	if _, werr := wc.Write(params.Message); werr != nil {
		return classify(werr, KindRejected)
	}
	if err := wc.Close(); err != nil {
		return classify(err, KindRejected)
	}

	_ = client.Quit() // best-effort; the message is already queued upstream
	return nil
}

func dial(ctx context.Context, addr string, creds Credentials) (net.Conn, *Error) {
	dialer := &net.Dialer{}

	var conn net.Conn
	var err error
	if creds.Security == SecurityTLS {
		tlsDialer := &tls.Dialer{NetDialer: dialer, Config: newTLSConfig(creds.Host)}
		conn, err = tlsDialer.DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, newError(KindTimeout, "connecting to %s: %w", addr, err)
		}
		var tlsErr *tls.CertificateVerificationError
		if errors.As(err, &tlsErr) {
			return nil, newError(KindTLSFailed, "TLS handshake with %s: %w", addr, err)
		}
		return nil, newError(KindConnectFailed, "connecting to %s: %w", addr, err)
	}
	return conn, nil
}

// classify maps a raw net/smtp error into our typed Error, upgrading it to
// KindTimeout if it was actually a deadline expiring rather than a protocol
// failure.
func classify(err error, defaultKind ErrorKind) *Error {
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return newError(KindTimeout, "smtp: %w", err)
	}
	return newError(defaultKind, "smtp: %w", err)
}
