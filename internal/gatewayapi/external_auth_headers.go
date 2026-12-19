package gatewayapi

import (
	"fmt"
	"strings"
)

const (
	MaxExternalAuthResponseHeaderCount      = 64
	MaxExternalAuthResponseHeaderNameLength = 256
)

var externalAuthControlHeaders = map[string]struct{}{
	"content-length":      {},
	"transfer-encoding":   {},
	"te":                  {},
	"connection":          {},
	"keep-alive":          {},
	"upgrade":             {},
	"proxy-connection":    {},
	"trailer":             {},
	"http2-settings":      {},
	"expect":              {},
	"host":                {},
	"authority":           {},
	":authority":          {},
	"proxy-authenticate":  {},
	"proxy-authorization": {},
}

// ValidateExternalAuthAllowedResponseHeaders enforces Gateway API v1.7.1
// HTTPAuthConfig.AllowedResponseHeaders rules: at most 64 entries, each an
// RFC 9110 header token of 1..256 characters that is not a control header.
// An empty list is valid and means no authorization response headers are
// copied into the backend request.
func ValidateExternalAuthAllowedResponseHeaders(headers []string) error {
	if len(headers) > MaxExternalAuthResponseHeaderCount {
		return fmt.Errorf("allowedResponseHeaders must contain at most %d headers", MaxExternalAuthResponseHeaderCount)
	}
	for _, header := range headers {
		if header == "" {
			return fmt.Errorf("allowedResponseHeaders must not contain an empty header name")
		}
		if len(header) > MaxExternalAuthResponseHeaderNameLength {
			return fmt.Errorf("allowedResponseHeaders entry exceeds maximum length of %d characters", MaxExternalAuthResponseHeaderNameLength)
		}
		if _, forbidden := externalAuthControlHeaders[strings.ToLower(header)]; forbidden {
			return fmt.Errorf("allowedResponseHeaders entry %q is a forbidden control header", header)
		}
		if !isRFC9110HeaderName(header) {
			return fmt.Errorf("allowedResponseHeaders entry %q is not a valid HTTP header name", header)
		}
	}
	return nil
}

func isRFC9110HeaderName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		if !isRFC9110TChar(name[i]) {
			return false
		}
	}
	return true
}

func isRFC9110TChar(c byte) bool {
	switch {
	case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		return true
	}
	switch c {
	case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
		return true
	}
	return false
}
