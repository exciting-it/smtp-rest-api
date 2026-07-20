// Package config loads runtime configuration from environment variables.
package config

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

// Config holds every tunable used by the server, HTTP middleware, and SMTP client.
type Config struct {
	Port    string
	APIKey  string // empty disables the X-Api-Key gate

	MaxRequestBodyBytes int64
	MaxRecipients       int
	MaxAttachments      int

	IdempotencyTTL time.Duration

	RateLimitRPS   float64
	RateLimitBurst int

	SMTPDialTimeout      time.Duration
	SMTPHandshakeTimeout time.Duration
	SMTPSendTimeout      time.Duration

	HTTPReadTimeout  time.Duration
	HTTPWriteTimeout time.Duration
	HTTPIdleTimeout  time.Duration

	TLSCertFile string // optional: enables ListenAndServeTLS when set with TLSKeyFile
	TLSKeyFile  string
}

// Load reads configuration from the environment, applying documented defaults
// for anything unset. It returns an error if a set value fails to parse.
func Load() (Config, error) {
	var cfg Config
	var err error

	cfg.Port = getString("PORT", "8080")
	cfg.APIKey = getString("API_KEY", "")

	if cfg.MaxRequestBodyBytes, err = getInt64("MAX_REQUEST_BODY_BYTES", 10*1024*1024); err != nil {
		return Config{}, err
	}
	if cfg.MaxRecipients, err = getInt("MAX_RECIPIENTS", 50); err != nil {
		return Config{}, err
	}
	if cfg.MaxAttachments, err = getInt("MAX_ATTACHMENTS", 10); err != nil {
		return Config{}, err
	}
	if cfg.IdempotencyTTL, err = getDuration("IDEMPOTENCY_TTL", 24*time.Hour); err != nil {
		return Config{}, err
	}
	if cfg.RateLimitRPS, err = getFloat64("RATE_LIMIT_RPS", 20); err != nil {
		return Config{}, err
	}
	if cfg.RateLimitBurst, err = getInt("RATE_LIMIT_BURST", 40); err != nil {
		return Config{}, err
	}
	if cfg.SMTPDialTimeout, err = getDuration("SMTP_DIAL_TIMEOUT", 10*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.SMTPHandshakeTimeout, err = getDuration("SMTP_HANDSHAKE_TIMEOUT", 10*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.SMTPSendTimeout, err = getDuration("SMTP_SEND_TIMEOUT", 20*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.HTTPReadTimeout, err = getDuration("HTTP_READ_TIMEOUT", 10*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.HTTPWriteTimeout, err = getDuration("HTTP_WRITE_TIMEOUT", 30*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.HTTPIdleTimeout, err = getDuration("HTTP_IDLE_TIMEOUT", 60*time.Second); err != nil {
		return Config{}, err
	}

	cfg.TLSCertFile = getString("TLS_CERT_FILE", "")
	cfg.TLSKeyFile = getString("TLS_KEY_FILE", "")

	return cfg, nil
}

func getString(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return def
}

func getInt64(key string, def int64) (int64, error) {
	v, ok := os.LookupEnv(key)
	if !ok {
		return def, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("config: invalid %s=%q: %w", key, v, err)
	}
	return n, nil
}

func getInt(key string, def int) (int, error) {
	v, ok := os.LookupEnv(key)
	if !ok {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, fmt.Errorf("config: invalid %s=%q: %w", key, v, err)
	}
	return n, nil
}

func getFloat64(key string, def float64) (float64, error) {
	v, ok := os.LookupEnv(key)
	if !ok {
		return def, nil
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return 0, fmt.Errorf("config: invalid %s=%q: %w", key, v, err)
	}
	return f, nil
}

func getDuration(key string, def time.Duration) (time.Duration, error) {
	v, ok := os.LookupEnv(key)
	if !ok {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("config: invalid %s=%q: %w", key, v, err)
	}
	return d, nil
}
