package smtpclient

import (
	"net/http"
	"strconv"
	"strings"
)

// Security selects how the client secures its connection to the upstream
// SMTP server.
type Security int

const (
	SecurityStartTLS Security = iota // default: plaintext connect, then STARTTLS
	SecurityTLS                      // implicit TLS from the first byte (e.g. port 465)
)

// Credentials is what the client supplied on X-SMTP-* headers for a single
// request. Never logged, never persisted — held only for the request's
// duration.
type Credentials struct {
	Host     string
	Port     int
	Security Security
	Username string
	Password string
}

// ParseCredentials extracts and validates the X-SMTP-* headers. Username
// and password are always required — this service does not support
// anonymous relay. Because credentials are always present, "none" is not a
// valid X-SMTP-Security value: there is no way to send them without TLS.
func ParseCredentials(h http.Header) (Credentials, error) {
	host := strings.TrimSpace(h.Get("X-SMTP-Host"))
	if host == "" {
		return Credentials{}, newError(KindValidation, "X-SMTP-Host header is required")
	}

	portStr := strings.TrimSpace(h.Get("X-SMTP-Port"))
	if portStr == "" {
		return Credentials{}, newError(KindValidation, "X-SMTP-Port header is required")
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return Credentials{}, newError(KindValidation, "X-SMTP-Port must be an integer between 1 and 65535")
	}

	var security Security
	switch strings.ToLower(strings.TrimSpace(h.Get("X-SMTP-Security"))) {
	case "", "starttls":
		security = SecurityStartTLS
	case "tls":
		security = SecurityTLS
	default:
		return Credentials{}, newError(KindValidation, "X-SMTP-Security must be one of: starttls, tls")
	}

	username := h.Get("X-SMTP-Username")
	password := h.Get("X-SMTP-Password")
	if username == "" || password == "" {
		return Credentials{}, newError(KindValidation, "X-SMTP-Username and X-SMTP-Password headers are required")
	}

	return Credentials{
		Host:     host,
		Port:     port,
		Security: security,
		Username: username,
		Password: password,
	}, nil
}
