package api

import (
	"encoding/base64"
	"strings"
	"testing"
)

func validRequest() SendRequest {
	return SendRequest{
		From:    "Sender <sender@example.com>",
		To:      []string{"a@example.com"},
		Subject: "Hello",
		Text:    "body",
	}
}

func TestValidateSendRequest_Valid(t *testing.T) {
	v, err := ValidateSendRequest(validRequest(), Limits{MaxRecipients: 50, MaxAttachments: 10})
	if err != nil {
		t.Fatalf("ValidateSendRequest() error = %v", err)
	}
	if v.FromHeader != "Sender <sender@example.com>" && v.FromHeader != `"Sender" <sender@example.com>` {
		t.Errorf("FromHeader = %q", v.FromHeader)
	}
	if v.FromEnvelope != "sender@example.com" {
		t.Errorf("FromEnvelope = %q, want sender@example.com", v.FromEnvelope)
	}
	if len(v.EnvelopeRecipients) != 1 || v.EnvelopeRecipients[0] != "a@example.com" {
		t.Errorf("EnvelopeRecipients = %v", v.EnvelopeRecipients)
	}
}

func TestValidateSendRequest_BccNotInHeadersButInEnvelope(t *testing.T) {
	req := validRequest()
	req.Cc = []string{"c@example.com"}
	req.Bcc = []string{"secret@example.com"}
	v, err := ValidateSendRequest(req, Limits{MaxRecipients: 50, MaxAttachments: 10})
	if err != nil {
		t.Fatalf("ValidateSendRequest() error = %v", err)
	}
	if len(v.EnvelopeRecipients) != 3 {
		t.Fatalf("EnvelopeRecipients = %v, want 3 entries", v.EnvelopeRecipients)
	}
	found := false
	for _, r := range v.EnvelopeRecipients {
		if r == "secret@example.com" {
			found = true
		}
	}
	if !found {
		t.Errorf("bcc address missing from envelope recipients")
	}
	for _, h := range v.CcHeader {
		if strings.Contains(h, "secret@example.com") {
			t.Errorf("bcc address leaked into Cc header: %v", v.CcHeader)
		}
	}
}

func TestValidateSendRequest_Errors(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*SendRequest)
	}{
		{"missing from", func(r *SendRequest) { r.From = "" }},
		{"invalid from", func(r *SendRequest) { r.From = "not-an-address" }},
		{"missing to", func(r *SendRequest) { r.To = nil }},
		{"invalid to address", func(r *SendRequest) { r.To = []string{"not-an-address"} }},
		{"invalid cc address", func(r *SendRequest) { r.Cc = []string{"not-an-address"} }},
		{"invalid bcc address", func(r *SendRequest) { r.Bcc = []string{"not-an-address"} }},
		{"invalid replyTo", func(r *SendRequest) { r.ReplyTo = "not-an-address" }},
		{"missing subject", func(r *SendRequest) { r.Subject = "" }},
		{"subject too long", func(r *SendRequest) { r.Subject = strings.Repeat("x", 501) }},
		{"subject CRLF injection", func(r *SendRequest) { r.Subject = "Hi\r\nX-Injected: evil" }},
		{"neither text nor html", func(r *SendRequest) { r.Text = ""; r.HTML = "" }},
		{"too many recipients", func(r *SendRequest) { r.To = []string{"a@example.com", "b@example.com", "c@example.com"} }},
		{"attachment filename CRLF", func(r *SendRequest) {
			r.Attachments = []AttachmentRequest{{Filename: "evil\r\nX: y", ContentBase64: base64.StdEncoding.EncodeToString([]byte("x"))}}
		}},
		{"attachment invalid base64", func(r *SendRequest) {
			r.Attachments = []AttachmentRequest{{Filename: "a.txt", ContentBase64: "not-base64!!"}}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := validRequest()
			c.mutate(&req)
			_, err := ValidateSendRequest(req, Limits{MaxRecipients: 2, MaxAttachments: 10})
			if err == nil {
				t.Fatalf("ValidateSendRequest() error = nil, want error")
			}
			if _, ok := err.(*ValidationError); !ok {
				t.Errorf("error type = %T, want *ValidationError", err)
			}
		})
	}
}

func TestValidateSendRequest_AttachmentDecoded(t *testing.T) {
	req := validRequest()
	content := []byte("hello attachment")
	req.Attachments = []AttachmentRequest{{
		Filename:      "note.txt",
		ContentType:   "text/plain",
		ContentBase64: base64.StdEncoding.EncodeToString(content),
	}}
	v, err := ValidateSendRequest(req, Limits{MaxRecipients: 50, MaxAttachments: 10})
	if err != nil {
		t.Fatalf("ValidateSendRequest() error = %v", err)
	}
	if len(v.Attachments) != 1 || string(v.Attachments[0].Content) != string(content) {
		t.Errorf("Attachments = %+v", v.Attachments)
	}
}
