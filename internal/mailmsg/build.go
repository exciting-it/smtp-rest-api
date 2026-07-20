// Package mailmsg builds RFC 5322 MIME messages (multipart/alternative for
// text+HTML, nested inside multipart/mixed when attachments are present)
// using only the standard library.
//
// Address fields (From, To, Cc, ReplyTo) are expected to already be parsed
// and formatted by the caller (via net/mail) — this package treats them as
// opaque, pre-validated header values and only re-checks them for raw CR/LF
// as a defense-in-depth measure independent of the caller's own validation.
package mailmsg

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"mime/multipart"
	"mime/quotedprintable"
	"net/textproto"
	"strings"
	"time"
)

// Attachment is a single file to embed in the outgoing message.
type Attachment struct {
	Filename    string
	ContentType string // defaults to application/octet-stream if empty
	Content     []byte
}

// Message describes the email to build. From/To/Cc/ReplyTo/Subject must not
// contain raw CR or LF. At least one of Text or HTML is required.
type Message struct {
	From        string
	To          []string
	Cc          []string
	ReplyTo     string
	Subject     string
	Text        string
	HTML        string
	Attachments []Attachment
	MessageID   string // used verbatim inside "<...>" for the Message-Id header
}

// part is an internal MIME tree node: either a leaf (header+body) or a
// multipart group (subtype+children), rendered recursively by render.
type part struct {
	header           textproto.MIMEHeader
	body             []byte
	children         []part
	multipartSubtype string
}

// Build renders m into a complete RFC 5322 message ready to hand to an SMTP
// DATA command.
func Build(m Message) ([]byte, error) {
	if m.Text == "" && m.HTML == "" {
		return nil, fmt.Errorf("mailmsg: at least one of Text or HTML is required")
	}

	headerValues := []string{m.From, m.Subject, m.ReplyTo, strings.Join(m.To, ", "), strings.Join(m.Cc, ", ")}
	for _, v := range headerValues {
		if strings.ContainsAny(v, "\r\n") {
			return nil, fmt.Errorf("mailmsg: header value contains CR/LF")
		}
	}
	for _, a := range m.Attachments {
		if strings.ContainsAny(a.Filename, "\r\n") {
			return nil, fmt.Errorf("mailmsg: attachment filename contains CR/LF")
		}
	}

	root := bodyGroup(m.Text, m.HTML)
	if len(m.Attachments) > 0 {
		children := append([]part{root}, attachmentLeaves(m.Attachments)...)
		root = part{multipartSubtype: "mixed", children: children}
	}

	buf := &bytes.Buffer{}
	writeHeader(buf, "From", m.From)
	writeHeader(buf, "To", strings.Join(m.To, ", "))
	if len(m.Cc) > 0 {
		writeHeader(buf, "Cc", strings.Join(m.Cc, ", "))
	}
	if m.ReplyTo != "" {
		writeHeader(buf, "Reply-To", m.ReplyTo)
	}
	writeHeader(buf, "Subject", m.Subject)
	writeHeader(buf, "Date", time.Now().Format(time.RFC1123Z))
	writeHeader(buf, "Message-Id", "<"+m.MessageID+">")
	writeHeader(buf, "MIME-Version", "1.0")

	if root.children == nil {
		for k, values := range root.header {
			for _, v := range values {
				writeHeader(buf, k, v)
			}
		}
		buf.WriteString("\r\n")
		buf.Write(root.body)
		return buf.Bytes(), nil
	}

	contentType, body, err := render(root)
	if err != nil {
		return nil, err
	}
	writeHeader(buf, "Content-Type", contentType)
	buf.WriteString("\r\n")
	buf.Write(body)
	return buf.Bytes(), nil
}

func writeHeader(buf *bytes.Buffer, key, value string) {
	buf.WriteString(key)
	buf.WriteString(": ")
	buf.WriteString(value)
	buf.WriteString("\r\n")
}

// bodyGroup returns the text/html leaf, or a multipart/alternative group of
// both, in the conventional least-preferred-first order.
func bodyGroup(text, html string) part {
	switch {
	case text != "" && html != "":
		return part{multipartSubtype: "alternative", children: []part{textLeaf(text), htmlLeaf(html)}}
	case text != "":
		return textLeaf(text)
	default:
		return htmlLeaf(html)
	}
}

func textLeaf(text string) part {
	h := textproto.MIMEHeader{}
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("Content-Transfer-Encoding", "quoted-printable")
	return part{header: h, body: quotedPrintableEncode(text)}
}

func htmlLeaf(html string) part {
	h := textproto.MIMEHeader{}
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Transfer-Encoding", "quoted-printable")
	return part{header: h, body: quotedPrintableEncode(html)}
}

func attachmentLeaves(attachments []Attachment) []part {
	leaves := make([]part, len(attachments))
	for i, a := range attachments {
		ct := a.ContentType
		if ct == "" {
			ct = "application/octet-stream"
		}
		h := textproto.MIMEHeader{}
		h.Set("Content-Type", fmt.Sprintf(`%s; name="%s"`, ct, a.Filename))
		h.Set("Content-Transfer-Encoding", "base64")
		h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, a.Filename))
		leaves[i] = part{header: h, body: base64Wrap(a.Content)}
	}
	return leaves
}

// render recursively writes a multipart group (and any nested groups) into
// a MIME body, returning the Content-Type header value (with boundary) that
// the caller must set on the enclosing part or top-level message.
func render(p part) (contentType string, body []byte, err error) {
	buf := &bytes.Buffer{}
	w := multipart.NewWriter(buf)
	for _, child := range p.children {
		if child.children == nil {
			pw, err := w.CreatePart(child.header)
			if err != nil {
				return "", nil, err
			}
			if _, err := pw.Write(child.body); err != nil {
				return "", nil, err
			}
			continue
		}
		childCT, childBody, err := render(child)
		if err != nil {
			return "", nil, err
		}
		h := textproto.MIMEHeader{}
		h.Set("Content-Type", childCT)
		pw, err := w.CreatePart(h)
		if err != nil {
			return "", nil, err
		}
		if _, err := pw.Write(childBody); err != nil {
			return "", nil, err
		}
	}
	if err := w.Close(); err != nil {
		return "", nil, err
	}
	return fmt.Sprintf("multipart/%s; boundary=%s", p.multipartSubtype, w.Boundary()), buf.Bytes(), nil
}

func quotedPrintableEncode(s string) []byte {
	buf := &bytes.Buffer{}
	w := quotedprintable.NewWriter(buf)
	_, _ = w.Write([]byte(s))
	_ = w.Close()
	return buf.Bytes()
}

// base64Wrap encodes data as standard base64, wrapped at the RFC 2045
// recommended 76 characters per line.
func base64Wrap(data []byte) []byte {
	encoded := base64.StdEncoding.EncodeToString(data)
	buf := &bytes.Buffer{}
	for i := 0; i < len(encoded); i += 76 {
		end := i + 76
		if end > len(encoded) {
			end = len(encoded)
		}
		buf.WriteString(encoded[i:end])
		buf.WriteString("\r\n")
	}
	return buf.Bytes()
}
