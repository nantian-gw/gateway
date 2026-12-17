package securitypolicy

import (
	"testing"

	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
)

func TestSecurityPolicyDeepCopy(t *testing.T) {
	p := &SecurityPolicy{
		Spec: SecurityPolicySpec{
			TargetRefs: []gatewayv1.LocalPolicyTargetReference{{Name: "gw"}},
			AuthN: &SecurityAuthNConfig{
				OIDC: &OIDCConfig{ProviderAuthorizationURL: "https://idp", ClientID: "cid", Scopes: []string{"openid"}},
			},
			AuthZ: &SecurityAuthZConfig{
				External: &ExternalAuthConfig{
					HTTP: &ExternalAuthHTTP{HeadersToAdd: []string{"x-auth"}},
				},
			},
			CORS: &SecurityCORSConfig{
				AllowOrigins: []string{"https://app.example"},
			},
			RateLimit: []RateLimitRule{{Scope: "global", RequestsPerSecond: 100}},
			IP:        &SecurityIPConfig{DenyCIDRs: []string{"10.0.0.0/8"}},
		},
	}
	cp := p.DeepCopy()
	cp.Spec.AuthN.OIDC.ProviderAuthorizationURL = "changed"
	cp.Spec.AuthN.OIDC.Scopes[0] = "changed"
	cp.Spec.AuthZ.External.HTTP.HeadersToAdd[0] = "changed"
	cp.Spec.CORS.AllowOrigins[0] = "changed"
	cp.Spec.RateLimit[0].Scope = "route"
	cp.Spec.IP.DenyCIDRs[0] = "192.0.2.0/24"
	if p.Spec.AuthN.OIDC.ProviderAuthorizationURL != "https://idp" {
		t.Fatal("DeepCopy shares pointer")
	}
	if p.Spec.AuthN.OIDC.Scopes[0] != "openid" {
		t.Fatal("DeepCopy shares OIDC scopes")
	}
	if p.Spec.AuthZ.External.HTTP.HeadersToAdd[0] != "x-auth" {
		t.Fatal("DeepCopy shares external auth headers")
	}
	if p.Spec.CORS.AllowOrigins[0] != "https://app.example" {
		t.Fatal("DeepCopy shares CORS origins")
	}
	if p.Spec.RateLimit[0].Scope != "global" {
		t.Fatal("DeepCopy shares slice")
	}
	if p.Spec.IP.DenyCIDRs[0] != "10.0.0.0/8" {
		t.Fatal("DeepCopy corrupts IP deny CIDRs")
	}
}
