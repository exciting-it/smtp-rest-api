package mailmsg

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"strings"
	"testing"
)

func parseMessage(t *testing.T, raw []byte) (*mail.Message, string, map[string]string) {
	t.Helper()
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("mail.ReadMessage() error = %v\n---\n%s", err, raw)
	}
	ct := msg.Header.Get("Content-Type")
	return msg, ct, nil
}

// capturedPart holds a MIME part's header and body, read eagerly during
// iteration since multipart.Part becomes invalid once NextPart is called
// again. Note: mime/multipart already transparently decodes a part whose
// Content-Transfer-Encoding is quoted-printable during Read, so Raw is the
// decoded text in that case; base64 parts are NOT auto-decoded and are left
// for the caller to decode explicitly.
type capturedPart struct {
	Header textproto.MIMEHeader
	Raw    []byte
}

func readAllParts(t *testing.T, body io.Reader, boundary string) []capturedPart {
	t.Helper()
	mr := multipart.NewReader(body, boundary)
	var parts []capturedPart
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("NextPart() error = %v", err)
		}
		raw, err := io.ReadAll(p)
		if err != nil {
			t.Fatalf("reading part body: %v", err)
		}
		parts = append(parts, capturedPart{Header: p.Header, Raw: raw})
	}
	return parts
}

func decodePart(t *testing.T, p capturedPart) string {
	t.Helper()
	return string(p.Raw)
}

func TestBuild_TextOnly(t *testing.T) {
	raw, err := Build(Message{
		From:      "Sender <sender@example.com>",
		To:        []string{"a@example.com"},
		Subject:   "Hello",
		Text:      "plain body",
		MessageID: "abc-123",
	})
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	msg, ct, _ := parseMessage(t, raw)
	if !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("Content-Type = %q, want text/plain prefix", ct)
	}
	if got := msg.Header.Get("Subject"); got != "Hello" {
		t.Errorf("Subject = %q, want Hello", got)
	}
	if got := msg.Header.Get("Message-Id"); got != "<abc-123>" {
		t.Errorf("Message-Id = %q, want <abc-123>", got)
	}
	body, err := io.ReadAll(quotedprintable.NewReader(msg.Body))
	if err != nil {
		t.Fatalf("decoding body: %v", err)
	}
	if string(body) != "plain body" {
		t.Errorf("body = %q, want %q", body, "plain body")
	}
}

func TestBuild_HTMLOnly(t *testing.T) {
	raw, err := Build(Message{
		From:      "sender@example.com",
		To:        []string{"a@example.com"},
		Subject:   "Hello",
		HTML:      "<p>hi</p>",
		MessageID: "abc-124",
	})
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	_, ct, _ := parseMessage(t, raw)
	if !strings.HasPrefix(ct, "text/html") {
		t.Errorf("Content-Type = %q, want text/html prefix", ct)
	}
}

func TestBuild_TextAndHTML_MultipartAlternative(t *testing.T) {
	raw, err := Build(Message{
		From:      "sender@example.com",
		To:        []string{"a@example.com"},
		Subject:   "Hello",
		Text:      "plain body",
		HTML:      "<p>html body</p>",
		MessageID: "abc-125",
	})
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	msg, ct, _ := parseMessage(t, raw)
	mediaType, params, err := mime.ParseMediaType(ct)
	if err != nil {
		t.Fatalf("ParseMediaType() error = %v", err)
	}
	if mediaType != "multipart/alternative" {
		t.Fatalf("mediaType = %q, want multipart/alternative", mediaType)
	}
	parts := readAllParts(t, msg.Body, params["boundary"])
	if len(parts) != 2 {
		t.Fatalf("got %d parts, want 2", len(parts))
	}
	if !strings.HasPrefix(parts[0].Header.Get("Content-Type"), "text/plain") {
		t.Errorf("part[0] Content-Type = %q, want text/plain prefix", parts[0].Header.Get("Content-Type"))
	}
	if !strings.HasPrefix(parts[1].Header.Get("Content-Type"), "text/html") {
		t.Errorf("part[1] Content-Type = %q, want text/html prefix", parts[1].Header.Get("Content-Type"))
	}
	if got := decodePart(t, parts[0]); got != "plain body" {
		t.Errorf("part[0] body = %q, want %q", got, "plain body")
	}
	if got := decodePart(t, parts[1]); got != "<p>html body</p>" {
		t.Errorf("part[1] body = %q, want %q", got, "<p>html body</p>")
	}
}

func TestBuild_WithAttachment(t *testing.T) {
	attachmentContent := []byte("%PDF-1.4 fake pdf content for test")
	raw, err := Build(Message{
		From:      "sender@example.com",
		To:        []string{"a@example.com"},
		Subject:   "Hello",
		Text:      "plain body",
		HTML:      "<p>html body</p>",
		MessageID: "abc-126",
		Attachments: []Attachment{
			{Filename: "invoice.pdf", ContentType: "application/pdf", Content: attachmentContent},
		},
	})
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	msg, ct, _ := parseMessage(t, raw)
	mediaType, params, err := mime.ParseMediaType(ct)
	if err != nil {
		t.Fatalf("ParseMediaType() error = %v", err)
	}
	if mediaType != "multipart/mixed" {
		t.Fatalf("mediaType = %q, want multipart/mixed", mediaType)
	}
	parts := readAllParts(t, msg.Body, params["boundary"])
	if len(parts) != 2 {
		t.Fatalf("got %d top-level parts, want 2 (alternative body + attachment)", len(parts))
	}

	bodyMediaType, bodyParams, err := mime.ParseMediaType(parts[0].Header.Get("Content-Type"))
	if err != nil {
		t.Fatalf("ParseMediaType(part[0]) error = %v", err)
	}
	if bodyMediaType != "multipart/alternative" {
		t.Fatalf("part[0] mediaType = %q, want multipart/alternative", bodyMediaType)
	}
	nested := readAllParts(t, bytes.NewReader(parts[0].Raw), bodyParams["boundary"])
	if len(nested) != 2 {
		t.Fatalf("got %d nested parts, want 2", len(nested))
	}

	att := parts[1]
	if !strings.HasPrefix(att.Header.Get("Content-Type"), "application/pdf") {
		t.Errorf("attachment Content-Type = %q, want application/pdf prefix", att.Header.Get("Content-Type"))
	}
	if att.Header.Get("Content-Transfer-Encoding") != "base64" {
		t.Errorf("attachment Content-Transfer-Encoding = %q, want base64", att.Header.Get("Content-Transfer-Encoding"))
	}
	disp := att.Header.Get("Content-Disposition")
	if !strings.Contains(disp, `attachment`) || !strings.Contains(disp, `invoice.pdf`) {
		t.Errorf("Content-Disposition = %q, want attachment + invoice.pdf", disp)
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(string(att.Raw), "\r\n", ""))
	if err != nil {
		t.Fatalf("base64-decoding attachment part: %v", err)
	}
	if !bytes.Equal(decoded, attachmentContent) {
		t.Errorf("attachment content = %q, want %q", decoded, attachmentContent)
	}
}

func TestBuild_RejectsHeaderInjection(t *testing.T) {
	_, err := Build(Message{
		From:      "sender@example.com",
		To:        []string{"a@example.com"},
		Subject:   "Hello\r\nX-Injected: evil",
		Text:      "body",
		MessageID: "abc-127",
	})
	if err == nil {
		t.Fatal("Build() with CRLF in subject: want error, got nil")
	}
}

func TestBuild_RejectsAttachmentFilenameInjection(t *testing.T) {
	_, err := Build(Message{
		From:      "sender@example.com",
		To:        []string{"a@example.com"},
		Subject:   "Hello",
		Text:      "body",
		MessageID: "abc-128",
		Attachments: []Attachment{
			{Filename: "evil\r\nContent-Type: text/html", ContentType: "application/pdf", Content: []byte("x")},
		},
	})
	if err == nil {
		t.Fatal("Build() with CRLF in filename: want error, got nil")
	}
}

func TestBuild_RequiresTextOrHTML(t *testing.T) {
	_, err := Build(Message{
		From:      "sender@example.com",
		To:        []string{"a@example.com"},
		Subject:   "Hello",
		MessageID: "abc-129",
	})
	if err == nil {
		t.Fatal("Build() with neither text nor html: want error, got nil")
	}
}
