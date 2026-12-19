package routes

import (
	"testing"

	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
)

func TestTranslateHTTPRouteDropsRuleWithInvalidExternalAuthResponseHeaders(t *testing.T) {
	route := gatewayv1.HTTPRoute{
		Spec: gatewayv1.HTTPRouteSpec{
			Rules: []gatewayv1.HTTPRouteRule{
				{
					Filters: []gatewayv1.HTTPRouteFilter{{
						Type: gatewayv1.HTTPRouteFilterExternalAuth,
						ExternalAuth: &gatewayv1.HTTPExternalAuthFilter{
							ExternalAuthProtocol: gatewayv1.HTTPRouteExternalAuthHTTPProtocol,
							BackendRef: gatewayv1.BackendObjectReference{
								Name: "auth",
								Port: portNumber(9000),
							},
							HTTPAuthConfig: &gatewayv1.HTTPAuthConfig{
								AllowedResponseHeaders: []string{"Transfer-Encoding"},
							},
						},
					}},
				},
				{
					Filters: []gatewayv1.HTTPRouteFilter{{
						Type: gatewayv1.HTTPRouteFilterExternalAuth,
						ExternalAuth: &gatewayv1.HTTPExternalAuthFilter{
							ExternalAuthProtocol: gatewayv1.HTTPRouteExternalAuthHTTPProtocol,
							BackendRef: gatewayv1.BackendObjectReference{
								Name: "auth",
								Port: portNumber(9000),
							},
							HTTPAuthConfig: &gatewayv1.HTTPAuthConfig{
								AllowedResponseHeaders: []string{"x-user", "x-scope"},
							},
						},
					}},
				},
			},
		},
	}

	translated := TranslateHTTPRoute(route)
	if len(translated.Rules) != 1 {
		t.Fatalf("translated rules = %d, want 1 (invalid header rule must not reach IR)", len(translated.Rules))
	}
	config, ok := translated.Rules[0].Filters[0].Config["http"].(map[string]any)
	if !ok {
		t.Fatalf("rule filter http config = %#v, want map", translated.Rules[0].Filters[0].Config["http"])
	}
	headers, ok := config["allowedResponseHeaders"].([]any)
	if !ok || len(headers) != 2 {
		t.Fatalf("allowedResponseHeaders = %#v, want [x-user x-scope]", config["allowedResponseHeaders"])
	}
}

func TestExternalHTTPAuthConfigDropsInvalidResponseHeadersDefenseInDepth(t *testing.T) {
	filters := FiltersFromHTTP([]gatewayv1.HTTPRouteFilter{{
		Type: gatewayv1.HTTPRouteFilterExternalAuth,
		ExternalAuth: &gatewayv1.HTTPExternalAuthFilter{
			ExternalAuthProtocol: gatewayv1.HTTPRouteExternalAuthHTTPProtocol,
			BackendRef: gatewayv1.BackendObjectReference{
				Name: "auth",
				Port: portNumber(9000),
			},
			HTTPAuthConfig: &gatewayv1.HTTPAuthConfig{
				AllowedResponseHeaders: []string{"Connection"},
			},
		},
	}}, "default")

	if len(filters) != 1 {
		t.Fatalf("filters = %d, want 1", len(filters))
	}
	httpConfig, _ := filters[0].Config["http"].(map[string]any)
	if _, exists := httpConfig["allowedResponseHeaders"]; exists {
		t.Fatalf("allowedResponseHeaders should be omitted for invalid headers, got %#v", httpConfig["allowedResponseHeaders"])
	}
}

func portNumber(port int32) *gatewayv1.PortNumber {
	value := gatewayv1.PortNumber(port)
	return &value
}
