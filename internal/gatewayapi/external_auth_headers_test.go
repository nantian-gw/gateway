package gatewayapi

import (
	"strings"
	"testing"
)

func TestValidateExternalAuthAllowedResponseHeadersRejectsControlHeaders(t *testing.T) {
	controlHeaders := []string{
		"content-length",
		"transfer-encoding",
		"te",
		"connection",
		"keep-alive",
		"upgrade",
		"proxy-connection",
		"trailer",
		"http2-settings",
		"expect",
		"host",
		"authority",
		":authority",
		"proxy-authenticate",
		"proxy-authorization",
	}
	for _, header := range controlHeaders {
		t.Run(header, func(t *testing.T) {
			if err := ValidateExternalAuthAllowedResponseHeaders([]string{header}); err == nil {
				t.Fatalf("ValidateExternalAuthAllowedResponseHeaders(%q) = nil, want error", header)
			}
			if err := ValidateExternalAuthAllowedResponseHeaders([]string{strings.ToUpper(header)}); err == nil {
				t.Fatalf("ValidateExternalAuthAllowedResponseHeaders(%q) = nil, want error (case-insensitive)", strings.ToUpper(header))
			}
		})
	}
}

func TestValidateExternalAuthAllowedResponseHeadersRejectsInvalidNames(t *testing.T) {
	cases := map[string][]string{
		"empty entry":            {""},
		"invalid tchar space":    {"x user"},
		"pseudo header":          {":path"},
		"control character":      {"x-user\r\n"},
		"non-ascii":              {"x-usér"},
		"too long":               {strings.Repeat("a", MaxExternalAuthResponseHeaderNameLength+1)},
		"too many entries":       repeatHeader("x-user", MaxExternalAuthResponseHeaderCount+1),
		"one invalid among many": {"x-user", "bad header"},
	}
	for name, headers := range cases {
		t.Run(name, func(t *testing.T) {
			if err := ValidateExternalAuthAllowedResponseHeaders(headers); err == nil {
				t.Fatalf("ValidateExternalAuthAllowedResponseHeaders(%#v) = nil, want error", headers)
			}
		})
	}
}

func TestValidateExternalAuthAllowedResponseHeadersAcceptsValidHeaders(t *testing.T) {
	cases := map[string][]string{
		"empty list":      {},
		"normal headers":  {"x-user", "x-scope"},
		"max length name": {strings.Repeat("a", MaxExternalAuthResponseHeaderNameLength)},
		"max entry count": repeatHeader("x-user", MaxExternalAuthResponseHeaderCount),
		"valid tchar set": {"X-Custom_Header.1~"},
	}
	for name, headers := range cases {
		t.Run(name, func(t *testing.T) {
			if err := ValidateExternalAuthAllowedResponseHeaders(headers); err != nil {
				t.Fatalf("ValidateExternalAuthAllowedResponseHeaders(%#v) = %v, want nil", headers, err)
			}
		})
	}
}

func repeatHeader(header string, count int) []string {
	out := make([]string, count)
	for i := range out {
		out[i] = header
	}
	return out
}
