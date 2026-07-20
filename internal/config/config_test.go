package config

import "testing"

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v, want nil", err)
	}
	if cfg.Port != "8080" {
		t.Errorf("Port = %q, want 8080", cfg.Port)
	}
	if cfg.APIKey != "" {
		t.Errorf("APIKey = %q, want empty", cfg.APIKey)
	}
	if cfg.MaxRequestBodyBytes != 10*1024*1024 {
		t.Errorf("MaxRequestBodyBytes = %d, want %d", cfg.MaxRequestBodyBytes, 10*1024*1024)
	}
	if cfg.MaxRecipients != 50 {
		t.Errorf("MaxRecipients = %d, want 50", cfg.MaxRecipients)
	}
	if cfg.MaxAttachments != 10 {
		t.Errorf("MaxAttachments = %d, want 10", cfg.MaxAttachments)
	}
	if cfg.IdempotencyTTL.String() != "24h0m0s" {
		t.Errorf("IdempotencyTTL = %v, want 24h", cfg.IdempotencyTTL)
	}
	if cfg.RateLimitRPS != 20 {
		t.Errorf("RateLimitRPS = %v, want 20", cfg.RateLimitRPS)
	}
	if cfg.RateLimitBurst != 40 {
		t.Errorf("RateLimitBurst = %v, want 40", cfg.RateLimitBurst)
	}
	if cfg.SMTPDialTimeout.String() != "10s" {
		t.Errorf("SMTPDialTimeout = %v, want 10s", cfg.SMTPDialTimeout)
	}
	if cfg.SMTPHandshakeTimeout.String() != "10s" {
		t.Errorf("SMTPHandshakeTimeout = %v, want 10s", cfg.SMTPHandshakeTimeout)
	}
	if cfg.SMTPSendTimeout.String() != "20s" {
		t.Errorf("SMTPSendTimeout = %v, want 20s", cfg.SMTPSendTimeout)
	}
}

func TestLoadOverrides(t *testing.T) {
	t.Setenv("PORT", "9090")
	t.Setenv("API_KEY", "secret123")
	t.Setenv("MAX_REQUEST_BODY_BYTES", "1024")
	t.Setenv("MAX_RECIPIENTS", "5")
	t.Setenv("MAX_ATTACHMENTS", "2")
	t.Setenv("IDEMPOTENCY_TTL", "1h")
	t.Setenv("RATE_LIMIT_RPS", "5.5")
	t.Setenv("RATE_LIMIT_BURST", "10")
	t.Setenv("SMTP_DIAL_TIMEOUT", "3s")
	t.Setenv("SMTP_HANDSHAKE_TIMEOUT", "4s")
	t.Setenv("SMTP_SEND_TIMEOUT", "5s")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v, want nil", err)
	}
	if cfg.Port != "9090" {
		t.Errorf("Port = %q, want 9090", cfg.Port)
	}
	if cfg.APIKey != "secret123" {
		t.Errorf("APIKey = %q, want secret123", cfg.APIKey)
	}
	if cfg.MaxRequestBodyBytes != 1024 {
		t.Errorf("MaxRequestBodyBytes = %d, want 1024", cfg.MaxRequestBodyBytes)
	}
	if cfg.MaxRecipients != 5 {
		t.Errorf("MaxRecipients = %d, want 5", cfg.MaxRecipients)
	}
	if cfg.MaxAttachments != 2 {
		t.Errorf("MaxAttachments = %d, want 2", cfg.MaxAttachments)
	}
	if cfg.IdempotencyTTL.String() != "1h0m0s" {
		t.Errorf("IdempotencyTTL = %v, want 1h", cfg.IdempotencyTTL)
	}
	if cfg.RateLimitRPS != 5.5 {
		t.Errorf("RateLimitRPS = %v, want 5.5", cfg.RateLimitRPS)
	}
	if cfg.RateLimitBurst != 10 {
		t.Errorf("RateLimitBurst = %v, want 10", cfg.RateLimitBurst)
	}
}

func TestLoadInvalidValues(t *testing.T) {
	cases := map[string]string{
		"MAX_REQUEST_BODY_BYTES": "not-a-number",
		"MAX_RECIPIENTS":         "not-a-number",
		"MAX_ATTACHMENTS":        "not-a-number",
		"IDEMPOTENCY_TTL":        "not-a-duration",
		"RATE_LIMIT_RPS":         "not-a-float",
		"RATE_LIMIT_BURST":       "not-a-number",
		"SMTP_DIAL_TIMEOUT":      "not-a-duration",
		"SMTP_HANDSHAKE_TIMEOUT": "not-a-duration",
		"SMTP_SEND_TIMEOUT":      "not-a-duration",
	}
	for key, badValue := range cases {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, badValue)
			if _, err := Load(); err == nil {
				t.Errorf("Load() with %s=%q: want error, got nil", key, badValue)
			}
		})
	}
}
