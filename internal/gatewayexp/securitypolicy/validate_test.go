package securitypolicy

import (
	"testing"

	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
)

func validTargetRef() gatewayv1.LocalPolicyTargetReference {
	return gatewayv1.LocalPolicyTargetReference{
		Group: TargetGroupGateway,
		Kind:  TargetKindGateway,
		Name:  "gw",
	}
}

func TestValidateSecurityPolicySpecAcceptsValidSpecs(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		spec SecurityPolicySpec
	}{
		{
			name: "ip deny cidr",
			spec: SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{validTargetRef()},
				IP:         &SecurityIPConfig{DenyCIDRs: []string{"10.0.0.0/8"}},
			},
		},
		{
			name: "service target with cidrs",
			spec: SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{{Group: "", Kind: TargetKindService, Name: "echo"}},
				IP: &SecurityIPConfig{
					AllowCIDRs: []string{"192.168.0.0/16"},
					DenyCIDRs:  []string{"10.0.0.0/8", "2001:db8::/32"},
				},
			},
		},
		{
			name: "rate limit without optional scope and action",
			spec: SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{validTargetRef()},
				RateLimit:  []RateLimitRule{{RequestsPerSecond: 10, Burst: 20}},
			},
		},
		{
			name: "rate limit with valid scope and action",
			spec: SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{validTargetRef()},
				RateLimit:  []RateLimitRule{{RequestsPerSecond: 10, Scope: "Route", OnLimit: "Reject"}},
			},
		},
		{
			name: "jwt single issuer",
			spec: SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{validTargetRef()},
				AuthN: &SecurityAuthNConfig{
					JWT: &JwtAuthConfig{
						Issuers: []JwtIssuer{{Issuer: "https://issuer.example", JwksURL: "https://issuer.example/jwks"}},
					},
				},
			},
		},
		{
			name: "cors origin",
			spec: SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{validTargetRef()},
				CORS:       &SecurityCORSConfig{AllowOrigins: []string{"https://app.example"}},
			},
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := ValidateSecurityPolicySpec(tc.spec); err != nil {
				t.Fatalf("ValidateSecurityPolicySpec returned error: %v", err)
			}
		})
	}
}

func TestValidateSecurityPolicySpecRejectsInvalidSpecs(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		spec       SecurityPolicySpec
		wantReason string
	}{
		{
			name: "empty target refs",
			spec: SecurityPolicySpec{
				IP: &SecurityIPConfig{DenyCIDRs: []string{"10.0.0.0/8"}},
			},
			wantReason: ReasonInvalidSpec,
		},
		{
			name: "empty spec",
			spec: SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{validTargetRef()},
			},
			wantReason: ReasonInvalidSpec,
		},
		{
			name: "unsupported target kind",
			spec: SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{{Group: "apps", Kind: "Deployment", Name: "echo"}},
				IP:         &SecurityIPConfig{DenyCIDRs: []string{"10.0.0.0/8"}},
			},
			wantReason: ReasonUnsupportedTarget,
		},
		{
			name: "unsupported target group",
			spec: SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{{Group: "example.com", Kind: TargetKindGateway, Name: "gw"}},
				IP:         &SecurityIPConfig{DenyCIDRs: []string{"10.0.0.0/8"}},
			},
			wantReason: ReasonUnsupportedTarget,
		},
		{
			name: "invalid allow cidr",
			spec: SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{validTargetRef()},
				IP:         &SecurityIPConfig{AllowCIDRs: []string{"10.0.0.1"}},
			},
			wantReason: ReasonInvalidCIDR,
		},
		{
			name: "invalid deny cidr",
			spec: SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{validTargetRef()},
				IP:         &SecurityIPConfig{DenyCIDRs: []string{"10.0.0.0/33"}},
			},
			wantReason: ReasonInvalidCIDR,
		},
		{
			name: "empty ip section",
			spec: SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{validTargetRef()},
				IP:         &SecurityIPConfig{},
			},
			wantReason: ReasonInvalidSpec,
		},
		{
			name: "empty authn section",
			spec: SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{validTargetRef()},
				AuthN:      &SecurityAuthNConfig{},
			},
			wantReason: ReasonInvalidSpec,
		},
		{
			name: "jwt without issuers",
			spec: SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{validTargetRef()},
				AuthN:      &SecurityAuthNConfig{JWT: &JwtAuthConfig{}},
			},
			wantReason: ReasonInvalidJWT,
		},
		{
			name: "jwt with multiple issuers",
			spec: SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{validTargetRef()},
				AuthN: &SecurityAuthNConfig{JWT: &JwtAuthConfig{Issuers: []JwtIssuer{
					{Issuer: "https://a.example", JwksURL: "https://a.example/jwks"},
					{Issuer: "https://b.example", JwksURL: "https://b.example/jwks"},
				}}},
			},
			wantReason: ReasonInvalidJWT,
		},
		{
			name: "jwt issuer missing issuer",
			spec: SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{validTargetRef()},
				AuthN: &SecurityAuthNConfig{JWT: &JwtAuthConfig{Issuers: []JwtIssuer{
					{JwksURL: "https://a.example/jwks"},
				}}},
			},
			wantReason: ReasonInvalidJWT,
		},
		{
			name: "jwt issuer missing jwks url",
			spec: SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{validTargetRef()},
				AuthN: &SecurityAuthNConfig{JWT: &JwtAuthConfig{Issuers: []JwtIssuer{
					{Issuer: "https://a.example"},
				}}},
			},
			wantReason: ReasonInvalidJWT,
		},
		{
			name: "empty oidc section",
			spec: SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{validTargetRef()},
				AuthN:      &SecurityAuthNConfig{OIDC: &OIDCConfig{}},
			},
			wantReason: ReasonInvalidSpec,
		},
		{
			name: "empty basic auth section",
			spec: SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{validTargetRef()},
				AuthN:      &SecurityAuthNConfig{BasicAuth: &BasicAuthConfig{}},
			},
			wantReason: ReasonInvalidSpec,
		},
		{
			name: "empty authz section",
			spec: SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{validTargetRef()},
				AuthZ:      &SecurityAuthZConfig{},
			},
			wantReason: ReasonInvalidSpec,
		},
		{
			name: "empty cors section",
			spec: SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{validTargetRef()},
				CORS:       &SecurityCORSConfig{},
			},
			wantReason: ReasonInvalidSpec,
		},
		{
			name: "rate limit zero requests per second",
			spec: SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{validTargetRef()},
				RateLimit:  []RateLimitRule{{RequestsPerSecond: 0}},
			},
			wantReason: ReasonInvalidRateLimit,
		},
		{
			name: "rate limit invalid scope",
			spec: SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{validTargetRef()},
				RateLimit:  []RateLimitRule{{RequestsPerSecond: 5, Scope: "cluster"}},
			},
			wantReason: ReasonInvalidRateLimit,
		},
		{
			name: "rate limit invalid action",
			spec: SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{validTargetRef()},
				RateLimit:  []RateLimitRule{{RequestsPerSecond: 5, OnLimit: "drop"}},
			},
			wantReason: ReasonInvalidRateLimit,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := ValidateSecurityPolicySpec(tc.spec)
			if err == nil {
				t.Fatal("ValidateSecurityPolicySpec returned nil, want error")
			}
			if err.Reason != tc.wantReason {
				t.Fatalf("reason = %q, want %q (message: %s)", err.Reason, tc.wantReason, err.Message)
			}
			if err.Message == "" {
				t.Fatal("expected non-empty validation message")
			}
		})
	}
}

func TestIsSupportedTargetRef(t *testing.T) {
	t.Parallel()

	supported := []gatewayv1.LocalPolicyTargetReference{
		{Group: TargetGroupGateway, Kind: TargetKindGateway, Name: "gw"},
		{Group: TargetGroupGateway, Kind: TargetKindHTTPRoute, Name: "route"},
		{Group: TargetGroupGateway, Kind: TargetKindGRPCRoute, Name: "route"},
		{Group: "", Kind: TargetKindService, Name: "echo"},
	}
	for _, ref := range supported {
		if !IsSupportedTargetRef(ref) {
			t.Fatalf("IsSupportedTargetRef(%v) = false, want true", ref)
		}
	}

	unsupported := []gatewayv1.LocalPolicyTargetReference{
		{Group: "apps", Kind: "Deployment", Name: "echo"},
		{Group: "example.com", Kind: TargetKindService, Name: "echo"},
		{Group: TargetGroupGateway, Kind: TargetKindService, Name: "echo"},
		{Group: "", Kind: TargetKindGateway, Name: "gw"},
	}
	for _, ref := range unsupported {
		if IsSupportedTargetRef(ref) {
			t.Fatalf("IsSupportedTargetRef(%v) = true, want false", ref)
		}
	}
}
