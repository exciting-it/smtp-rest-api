package smtpclient

import (
	"net/http"
	"testing"
)

func headers(kv map[string]string) http.Header {
	h := http.Header{}
	for k, v := range kv {
		h.Set(k, v)
	}
	return h
}

func TestParseCredentials_ValidDefaultsToStartTLS(t *testing.T) {
	creds, err := ParseCredentials(headers(map[string]string{
		"X-SMTP-Host":     "smtp.example.com",
		"X-SMTP-Port":     "587",
		"X-SMTP-Username": "user",
		"X-SMTP-Password": "pass",
	}))
	if err != nil {
		t.Fatalf("ParseCredentials() error = %v", err)
	}
	if creds.Host != "smtp.example.com" || creds.Port != 587 {
		t.Errorf("got host=%q port=%d", creds.Host, creds.Port)
	}
	if creds.Security != SecurityStartTLS {
		t.Errorf("Security = %v, want SecurityStartTLS", creds.Security)
	}
	if creds.Username != "user" || creds.Password != "pass" {
		t.Errorf("got username=%q password=%q", creds.Username, creds.Password)
	}
}

func TestParseCredentials_ExplicitTLS(t *testing.T) {
	creds, err := ParseCredentials(headers(map[string]string{
		"X-SMTP-Host":     "smtp.example.com",
		"X-SMTP-Port":     "465",
		"X-SMTP-Security": "TLS",
		"X-SMTP-Username": "user",
		"X-SMTP-Password": "pass",
	}))
	if err != nil {
		t.Fatalf("ParseCredentials() error = %v", err)
	}
	if creds.Security != SecurityTLS {
		t.Errorf("Security = %v, want SecurityTLS", creds.Security)
	}
}

func TestParseCredentials_CaseInsensitiveSecurity(t *testing.T) {
	creds, err := ParseCredentials(headers(map[string]string{
		"X-SMTP-Host":     "smtp.example.com",
		"X-SMTP-Port":     "587",
		"X-SMTP-Security": "StartTLS",
		"X-SMTP-Username": "user",
		"X-SMTP-Password": "pass",
	}))
	if err != nil {
		t.Fatalf("ParseCredentials() error = %v", err)
	}
	if creds.Security != SecurityStartTLS {
		t.Errorf("Security = %v, want SecurityStartTLS", creds.Security)
	}
}

func TestParseCredentials_Errors(t *testing.T) {
	base := map[string]string{
		"X-SMTP-Host":     "smtp.example.com",
		"X-SMTP-Port":     "587",
		"X-SMTP-Username": "user",
		"X-SMTP-Password": "pass",
	}
	cases := []struct {
		name   string
		mutate func(map[string]string)
	}{
		{"missing host", func(m map[string]string) { delete(m, "X-SMTP-Host") }},
		{"missing port", func(m map[string]string) { delete(m, "X-SMTP-Port") }},
		{"non-numeric port", func(m map[string]string) { m["X-SMTP-Port"] = "abc" }},
		{"port too low", func(m map[string]string) { m["X-SMTP-Port"] = "0" }},
		{"port too high", func(m map[string]string) { m["X-SMTP-Port"] = "70000" }},
		{"missing username", func(m map[string]string) { delete(m, "X-SMTP-Username") }},
		{"missing password", func(m map[string]string) { delete(m, "X-SMTP-Password") }},
		{"unsupported security value", func(m map[string]string) { m["X-SMTP-Security"] = "none" }},
		{"garbage security value", func(m map[string]string) { m["X-SMTP-Security"] = "plaintext" }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := map[string]string{}
			for k, v := range base {
				m[k] = v
			}
			c.mutate(m)
			_, err := ParseCredentials(headers(m))
			if err == nil {
				t.Fatalf("ParseCredentials() error = nil, want error")
			}
			smtpErr, ok := err.(*Error)
			if !ok {
				t.Fatalf("error type = %T, want *Error", err)
			}
			if smtpErr.Kind != KindValidation {
				t.Errorf("Kind = %v, want KindValidation", smtpErr.Kind)
			}
		})
	}
}
