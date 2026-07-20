package api

import (
	"encoding/base64"
	"fmt"
	"net/mail"
	"strings"

	"github.com/jason-schell/smtp-rest-api/internal/mailmsg"
)

// SendRequest is the JSON body of POST /v1/send.
type SendRequest struct {
	From        string              `json:"from"`
	To          []string            `json:"to"`
	Cc          []string            `json:"cc,omitempty"`
	Bcc         []string            `json:"bcc,omitempty"`
	ReplyTo     string              `json:"replyTo,omitempty"`
	Subject     string              `json:"subject"`
	Text        string              `json:"text,omitempty"`
	HTML        string              `json:"html,omitempty"`
	Attachments []AttachmentRequest `json:"attachments,omitempty"`
}

// AttachmentRequest is one entry of SendRequest.Attachments.
type AttachmentRequest struct {
	Filename      string `json:"filename"`
	ContentType   string `json:"contentType,omitempty"`
	ContentBase64 string `json:"contentBase64"`
}

// Limits bounds request shape; zero disables a given limit.
type Limits struct {
	MaxRecipients  int
	MaxAttachments int
}

// ValidationError is a client-caused 400. Handlers use errors.As to detect
// it and respond with VALIDATION_ERROR.
type ValidationError struct{ Message string }

func (e *ValidationError) Error() string { return e.Message }

// ValidatedSend is the parsed, ready-to-send form of a SendRequest: address
// fields are split into their formatted header form and bare envelope form.
type ValidatedSend struct {
	FromHeader         string
	FromEnvelope       string
	ToHeader           []string
	CcHeader           []string
	ReplyToHeader      string
	EnvelopeRecipients []string // to+cc+bcc, bare addresses, for RCPT TO
	Subject            string
	Text               string
	HTML               string
	Attachments        []mailmsg.Attachment
}

// ValidateSendRequest checks req against limits and RFC 5322 address
// syntax, returning a *ValidationError for any client-caused problem.
func ValidateSendRequest(req SendRequest, limits Limits) (*ValidatedSend, error) {
	if strings.TrimSpace(req.From) == "" {
		return nil, &ValidationError{"from is required"}
	}
	fromAddr, err := mail.ParseAddress(req.From)
	if err != nil {
		return nil, &ValidationError{fmt.Sprintf("from: invalid address: %v", err)}
	}

	if len(req.To) == 0 {
		return nil, &ValidationError{"to must contain at least one address"}
	}

	toHeader, toEnvelope, err := parseAddressList("to", req.To)
	if err != nil {
		return nil, err
	}
	ccHeader, ccEnvelope, err := parseAddressList("cc", req.Cc)
	if err != nil {
		return nil, err
	}
	_, bccEnvelope, err := parseAddressList("bcc", req.Bcc)
	if err != nil {
		return nil, err
	}

	totalRecipients := len(toEnvelope) + len(ccEnvelope) + len(bccEnvelope)
	if limits.MaxRecipients > 0 && totalRecipients > limits.MaxRecipients {
		return nil, &ValidationError{fmt.Sprintf("total recipients (%d) exceeds maximum of %d", totalRecipients, limits.MaxRecipients)}
	}

	var replyToHeader string
	if strings.TrimSpace(req.ReplyTo) != "" {
		replyAddr, err := mail.ParseAddress(req.ReplyTo)
		if err != nil {
			return nil, &ValidationError{fmt.Sprintf("replyTo: invalid address: %v", err)}
		}
		replyToHeader = replyAddr.String()
	}

	if strings.TrimSpace(req.Subject) == "" {
		return nil, &ValidationError{"subject is required"}
	}
	if len(req.Subject) > 500 {
		return nil, &ValidationError{"subject exceeds 500 characters"}
	}
	if strings.ContainsAny(req.Subject, "\r\n") {
		return nil, &ValidationError{"subject must not contain CR/LF"}
	}

	if req.Text == "" && req.HTML == "" {
		return nil, &ValidationError{"at least one of text or html is required"}
	}

	if limits.MaxAttachments > 0 && len(req.Attachments) > limits.MaxAttachments {
		return nil, &ValidationError{fmt.Sprintf("attachments (%d) exceeds maximum of %d", len(req.Attachments), limits.MaxAttachments)}
	}

	attachments := make([]mailmsg.Attachment, 0, len(req.Attachments))
	for i, a := range req.Attachments {
		if strings.TrimSpace(a.Filename) == "" {
			return nil, &ValidationError{fmt.Sprintf("attachments[%d]: filename is required", i)}
		}
		if strings.ContainsAny(a.Filename, "\r\n") {
			return nil, &ValidationError{fmt.Sprintf("attachments[%d]: filename must not contain CR/LF", i)}
		}
		if strings.ContainsAny(a.ContentType, "\r\n") {
			return nil, &ValidationError{fmt.Sprintf("attachments[%d]: contentType must not contain CR/LF", i)}
		}
		content, err := base64.StdEncoding.DecodeString(a.ContentBase64)
		if err != nil {
			return nil, &ValidationError{fmt.Sprintf("attachments[%d]: contentBase64 is not valid base64", i)}
		}
		attachments = append(attachments, mailmsg.Attachment{
			Filename:    a.Filename,
			ContentType: a.ContentType,
			Content:     content,
		})
	}

	envelopeRecipients := make([]string, 0, totalRecipients)
	envelopeRecipients = append(envelopeRecipients, toEnvelope...)
	envelopeRecipients = append(envelopeRecipients, ccEnvelope...)
	envelopeRecipients = append(envelopeRecipients, bccEnvelope...)

	return &ValidatedSend{
		FromHeader:         fromAddr.String(),
		FromEnvelope:       fromAddr.Address,
		ToHeader:           toHeader,
		CcHeader:           ccHeader,
		ReplyToHeader:      replyToHeader,
		EnvelopeRecipients: envelopeRecipients,
		Subject:            req.Subject,
		Text:               req.Text,
		HTML:               req.HTML,
		Attachments:        attachments,
	}, nil
}

func parseAddressList(field string, values []string) (headers []string, envelope []string, err error) {
	for _, v := range values {
		addr, e := mail.ParseAddress(v)
		if e != nil {
			return nil, nil, &ValidationError{fmt.Sprintf("%s: invalid address %q", field, v)}
		}
		headers = append(headers, addr.String())
		envelope = append(envelope, addr.Address)
	}
	return headers, envelope, nil
}
