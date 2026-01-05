package mail

import (
	"bytes"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"time"
)

// ParsedEmail represents a parsed email message
type ParsedEmail struct {
	MessageID   string
	From        string
	To          []string
	Cc          []string
	Bcc         []string
	Subject     string
	Date        time.Time
	ContentType string
	Body        string
	HTML        string
	Attachments []Attachment
	Headers     map[string][]string
	RawData     []byte
}

// Attachment represents an email attachment
type Attachment struct {
	Filename    string
	ContentType string
	Data        []byte
}

// Parse parses raw email data into a ParsedEmail
func Parse(data []byte) (*ParsedEmail, error) {
	msg, err := mail.ReadMessage(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("failed to parse email: %w", err)
	}

	parsed := &ParsedEmail{
		RawData: data,
		Headers: make(map[string][]string),
	}

	// Copy headers
	for k, v := range msg.Header {
		parsed.Headers[k] = v
	}

	// Parse basic headers
	parsed.MessageID = msg.Header.Get("Message-ID")
	parsed.From = msg.Header.Get("From")
	parsed.Subject = decodeHeader(msg.Header.Get("Subject"))

	// Parse recipients
	if to := msg.Header.Get("To"); to != "" {
		parsed.To = parseAddressList(to)
	}
	if cc := msg.Header.Get("Cc"); cc != "" {
		parsed.Cc = parseAddressList(cc)
	}
	if bcc := msg.Header.Get("Bcc"); bcc != "" {
		parsed.Bcc = parseAddressList(bcc)
	}

	// Parse date
	if dateStr := msg.Header.Get("Date"); dateStr != "" {
		if t, err := mail.ParseDate(dateStr); err == nil {
			parsed.Date = t
		}
	}
	if parsed.Date.IsZero() {
		parsed.Date = time.Now()
	}

	// Generate Message-ID if missing
	if parsed.MessageID == "" {
		parsed.MessageID = generateMessageID()
	}

	// Parse content type and body
	contentType := msg.Header.Get("Content-Type")
	if contentType == "" {
		contentType = "text/plain"
	}
	parsed.ContentType = contentType

	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		// Fallback to plain text
		body, _ := io.ReadAll(msg.Body)
		parsed.Body = string(body)
		return parsed, nil
	}

	if strings.HasPrefix(mediaType, "multipart/") {
		if err := parseMultipart(msg.Body, params["boundary"], parsed); err != nil {
			// Fallback to raw body
			body, _ := io.ReadAll(msg.Body)
			parsed.Body = string(body)
		}
	} else {
		body, _ := io.ReadAll(msg.Body)
		if strings.HasPrefix(mediaType, "text/html") {
			parsed.HTML = string(body)
		} else {
			parsed.Body = string(body)
		}
	}

	return parsed, nil
}

// parseMultipart parses multipart email content
func parseMultipart(r io.Reader, boundary string, parsed *ParsedEmail) error {
	mr := multipart.NewReader(r, boundary)

	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}

		contentType := part.Header.Get("Content-Type")
		contentDisposition := part.Header.Get("Content-Disposition")

		mediaType, params, _ := mime.ParseMediaType(contentType)

		data, err := io.ReadAll(part)
		if err != nil {
			continue
		}

		// Check if it's an attachment
		if strings.Contains(contentDisposition, "attachment") || params["name"] != "" {
			filename := params["name"]
			if filename == "" {
				_, dispParams, _ := mime.ParseMediaType(contentDisposition)
				filename = dispParams["filename"]
			}
			parsed.Attachments = append(parsed.Attachments, Attachment{
				Filename:    filename,
				ContentType: contentType,
				Data:        data,
			})
			continue
		}

		// Handle nested multipart
		if strings.HasPrefix(mediaType, "multipart/") {
			nestedBoundary := params["boundary"]
			if nestedBoundary != "" {
				parseMultipart(bytes.NewReader(data), nestedBoundary, parsed)
				continue
			}
		}

		// Handle text content
		if strings.HasPrefix(mediaType, "text/html") {
			parsed.HTML = string(data)
		} else if strings.HasPrefix(mediaType, "text/plain") {
			parsed.Body = string(data)
		}
	}

	return nil
}

// parseAddressList parses a comma-separated list of email addresses
func parseAddressList(s string) []string {
	addrs, err := mail.ParseAddressList(s)
	if err != nil {
		// Fallback to simple split
		parts := strings.Split(s, ",")
		result := make([]string, 0, len(parts))
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p != "" {
				result = append(result, p)
			}
		}
		return result
	}

	result := make([]string, len(addrs))
	for i, addr := range addrs {
		result[i] = addr.Address
	}
	return result
}

// decodeHeader decodes RFC 2047 encoded header values
func decodeHeader(s string) string {
	dec := new(mime.WordDecoder)
	decoded, err := dec.DecodeHeader(s)
	if err != nil {
		return s
	}
	return decoded
}

// generateMessageID generates a unique Message-ID
func generateMessageID() string {
	return fmt.Sprintf("<%d.%d@emailrelay>", time.Now().UnixNano(), time.Now().Unix())
}

// GetAllRecipients returns all recipients (To, Cc, Bcc)
func (e *ParsedEmail) GetAllRecipients() []string {
	recipients := make([]string, 0, len(e.To)+len(e.Cc)+len(e.Bcc))
	recipients = append(recipients, e.To...)
	recipients = append(recipients, e.Cc...)
	recipients = append(recipients, e.Bcc...)
	return recipients
}
