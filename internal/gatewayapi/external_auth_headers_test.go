package gatewayapi

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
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

func TestExternalAuthControlHeadersMatchVAPAddon(t *testing.T) {
	path := filepath.Join("..", "..", "deploy", "kubernetes", "addons", "external-auth-headers-vap", "external-auth-headers-vap.yaml")
	file, err := os.Open(path)
	if err != nil {
		t.Fatalf("open VAP addon manifest: %v", err)
	}
	defer file.Close()

	var policy struct {
		Spec struct {
			Variables []struct {
				Name       string `yaml:"name"`
				Expression string `yaml:"expression"`
			} `yaml:"variables"`
		} `yaml:"spec"`
	}
	if err := yaml.NewDecoder(file).Decode(&policy); err != nil {
		t.Fatalf("decode VAP addon manifest: %v", err)
	}

	var expr string
	for _, variable := range policy.Spec.Variables {
		if variable.Name == "controlHeaders" {
			expr = variable.Expression
			break
		}
	}
	if expr == "" {
		t.Fatalf("VAP addon manifest has no controlHeaders variable")
	}

	brackets := regexp.MustCompile(`\[([^\]]*)\]`).FindStringSubmatch(expr)
	if brackets == nil {
		t.Fatalf("unexpected controlHeaders expression %q", expr)
	}

	vapHeaders := map[string]struct{}{}
	for _, match := range regexp.MustCompile(`'([^']+)'`).FindAllStringSubmatch(brackets[1], -1) {
		vapHeaders[match[1]] = struct{}{}
	}

	if len(vapHeaders) != len(externalAuthControlHeaders) {
		t.Fatalf("VAP addon controlHeaders has %d entries, Go map has %d", len(vapHeaders), len(externalAuthControlHeaders))
	}
	for header := range externalAuthControlHeaders {
		if _, ok := vapHeaders[header]; !ok {
			t.Errorf("Go externalAuthControlHeaders entry %q is missing from the VAP addon controlHeaders", header)
		}
	}
	for header := range vapHeaders {
		if _, ok := externalAuthControlHeaders[header]; !ok {
			t.Errorf("VAP addon controlHeaders entry %q is missing from Go externalAuthControlHeaders", header)
		}
	}
}
