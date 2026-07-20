package smtpclient

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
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

	// RequestID correlates transport log lines below with the HTTP
	// request/response that triggered them. Optional.
	RequestID string

	// Logger receives one line per SMTP phase (dial, EHLO, STARTTLS, AUTH,
	// MAIL/RCPT/DATA, QUIT) so connection problems with a given upstream
	// mail server can be diagnosed from `docker logs` alone. Only
	// operational metadata is ever logged here — never Creds.Username/
	// Password, never recipient addresses (just a count), never message
	// content. Defaults to slog.Default() if nil.
	Logger *slog.Logger
}

func (p SendParams) logger() *slog.Logger {
	if p.Logger != nil {
		return p.Logger
	}
	return slog.Default()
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
	log := params.logger()
	start := time.Now()
	addr := net.JoinHostPort(params.Creds.Host, strconv.Itoa(params.Creds.Port))
	attrs := []any{
		"request_id", params.RequestID,
		"smtp_host", params.Creds.Host,
		"smtp_port", params.Creds.Port,
		"security", securityLabel(params.Creds.Security),
	}
	elapsed := func() int64 { return time.Since(start).Milliseconds() }

	log.Info("smtp: dialing", attrs...)

	dialCtx, cancel := context.WithTimeout(ctx, timeouts.Dial)
	defer cancel()

	conn, err := dial(dialCtx, addr, params.Creds)
	if err != nil {
		log.Warn("smtp: dial failed", append(attrs, "error", err.Error(), "duration_ms", elapsed())...)
		return err
	}
	log.Info("smtp: connected", append(attrs, "duration_ms", elapsed())...)
	defer conn.Close()

	client, closeErr := smtp.NewClient(conn, params.Creds.Host)
	if closeErr != nil {
		log.Warn("smtp: client init failed", append(attrs, "error", closeErr.Error())...)
		return newError(KindConnectFailed, "initializing SMTP client: %w", closeErr)
	}
	defer client.Close()

	if err := conn.SetDeadline(time.Now().Add(timeouts.Handshake)); err != nil {
		return newError(KindConnectFailed, "setting handshake deadline: %w", err)
	}

	if err := client.Hello("smtp-rest-api"); err != nil {
		log.Warn("smtp: EHLO failed", append(attrs, "error", err.Error())...)
		return classify(err, KindConnectFailed)
	}

	if params.Creds.Security == SecurityStartTLS {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			log.Warn("smtp: STARTTLS not supported by upstream", attrs...)
			return newError(KindTLSFailed, "upstream server does not support STARTTLS")
		}
		if err := client.StartTLS(newTLSConfig(params.Creds.Host)); err != nil {
			log.Warn("smtp: STARTTLS failed", append(attrs, "error", err.Error())...)
			return classify(err, KindTLSFailed)
		}
		if state, ok := client.TLSConnectionState(); ok {
			log.Info("smtp: starttls established", append(attrs,
				"tls_version", tls.VersionName(state.Version),
				"cipher_suite", tls.CipherSuiteName(state.CipherSuite))...)
		}
	}

	auth := smtp.PlainAuth("", params.Creds.Username, params.Creds.Password, params.Creds.Host)
	if err := client.Auth(auth); err != nil {
		log.Warn("smtp: authentication failed", append(attrs, "error", err.Error())...)
		return classify(err, KindAuthFailed)
	}
	log.Info("smtp: authenticated", attrs...)

	if err := conn.SetDeadline(time.Now().Add(timeouts.Send)); err != nil {
		return newError(KindConnectFailed, "setting send deadline: %w", err)
	}

	if err := client.Mail(params.EnvelopeFrom); err != nil {
		log.Warn("smtp: MAIL FROM rejected", append(attrs, "error", err.Error())...)
		return classify(err, KindRejected)
	}
	for _, rcpt := range params.EnvelopeTo {
		if err := client.Rcpt(rcpt); err != nil {
			log.Warn("smtp: RCPT TO rejected", append(attrs, "error", err.Error(), "recipient_count", len(params.EnvelopeTo))...)
			return classify(err, KindRejected)
		}
	}
	wc, dataErr := client.Data()
	if dataErr != nil {
		log.Warn("smtp: DATA rejected", append(attrs, "error", dataErr.Error())...)
		return classify(dataErr, KindRejected)
	}
	if _, werr := wc.Write(params.Message); werr != nil {
		log.Warn("smtp: writing message body failed", append(attrs, "error", werr.Error())...)
		return classify(werr, KindRejected)
	}
	if err := wc.Close(); err != nil {
		log.Warn("smtp: message not accepted", append(attrs, "error", err.Error())...)
		return classify(err, KindRejected)
	}

	log.Info("smtp: message accepted", append(attrs,
		"recipient_count", len(params.EnvelopeTo),
		"message_bytes", len(params.Message),
		"duration_ms", elapsed())...)

	_ = client.Quit() // best-effort; the message is already queued upstream
	return nil
}

func securityLabel(s Security) string {
	if s == SecurityTLS {
		return "tls"
	}
	return "starttls"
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
