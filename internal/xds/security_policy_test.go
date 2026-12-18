package xds

import (
	"testing"

	"github.com/nantian-gw/gateway/internal/ir"
)

func testSecurityPolicyConfig() *ir.SecurityPolicyConfig {
	return &ir.SecurityPolicyConfig{
		AuthN: &ir.SecurityAuthNConfig{
			JWT: &ir.JwtAuthConfig{
				Issuers: []ir.JwtIssuerConfig{{
					Issuer:       "https://issuer.example",
					JwksURL:      "https://issuer.example/.well-known/jwks.json",
					Audience:     "gateway",
					HeaderName:   "Authorization",
					TokenPrefix:  "Bearer ",
					CacheTTLSecs: 60,
				}},
			},
		},
		IP: &ir.SecurityIPConfig{
			AllowCIDRs: []string{"10.0.0.0/8"},
			DenyCIDRs:  []string{"10.1.0.0/16"},
		},
		CORS: &ir.SecurityCORSConfig{
			AllowOrigins: []string{"https://app.example"},
			AllowMethods: []string{"GET", "POST"},
		},
	}
}

func TestToProtoSecurityPolicyNil(t *testing.T) {
	if got := toProtoSecurityPolicy(nil); got != nil {
		t.Fatalf("toProtoSecurityPolicy(nil) = %#v, want nil", got)
	}
}

func TestToProtoSecurityPolicyFullConfig(t *testing.T) {
	got := toProtoSecurityPolicy(testSecurityPolicyConfig())
	if got == nil {
		t.Fatal("toProtoSecurityPolicy returned nil")
	}
	if got.Authn == nil || got.Authn.Jwt == nil || len(got.Authn.Jwt.Issuers) != 1 {
		t.Fatalf("JWT config not translated: %#v", got.Authn)
	}
	issuer := got.Authn.Jwt.Issuers[0]
	if issuer.Issuer != "https://issuer.example" || issuer.Audience != "gateway" ||
		issuer.HeaderName != "Authorization" || issuer.CacheTtlSecs != 60 {
		t.Fatalf("unexpected JWT issuer translation: %#v", issuer)
	}
	if got.Ip == nil || len(got.Ip.DenyCidrs) != 1 || got.Ip.DenyCidrs[0] != "10.1.0.0/16" {
		t.Fatalf("IP config not translated: %#v", got.Ip)
	}
	if got.Cors == nil || len(got.Cors.AllowOrigins) != 1 || got.Cors.AllowOrigins[0] != "https://app.example" {
		t.Fatalf("CORS config not translated: %#v", got.Cors)
	}
}

func TestToProtoSnapshotProjectsSecurityPolicyOnAllResourceKinds(t *testing.T) {
	snapshot := &ir.Snapshot{
		Listeners: []ir.Listener{{
			Name:           "listener",
			SecurityPolicy: testSecurityPolicyConfig(),
		}},
		HTTPRoutes: []ir.HTTPRoute{{
			Name:           "http-route",
			Namespace:      "default",
			SecurityPolicy: testSecurityPolicyConfig(),
		}},
		GRPCRoutes: []ir.GRPCRoute{{
			Name:           "grpc-route",
			Namespace:      "default",
			SecurityPolicy: testSecurityPolicyConfig(),
		}},
		Backends: []ir.BackendCluster{{
			Name:           "backend",
			Namespace:      "default",
			SecurityPolicy: testSecurityPolicyConfig(),
		}},
	}

	out := toProtoSnapshot(snapshot)

	if len(out.Listeners) != 1 || out.Listeners[0].SecurityPolicy == nil {
		t.Fatalf("listener SecurityPolicy not projected: %#v", out.Listeners)
	}
	if len(out.HttpRoutes) != 1 || out.HttpRoutes[0].SecurityPolicy == nil {
		t.Fatalf("HTTPRoute SecurityPolicy not projected: %#v", out.HttpRoutes)
	}
	if len(out.GrpcRoutes) != 1 || out.GrpcRoutes[0].SecurityPolicy == nil {
		t.Fatalf("GRPCRoute SecurityPolicy not projected: %#v", out.GrpcRoutes)
	}
	if len(out.Backends) != 1 || out.Backends[0].SecurityPolicy == nil {
		t.Fatalf("BackendCluster SecurityPolicy not projected: %#v", out.Backends)
	}
	if out.HttpRoutes[0].SecurityPolicy.Ip.DenyCidrs[0] != "10.1.0.0/16" {
		t.Fatalf("unexpected HTTPRoute deny CIDRs: %#v", out.HttpRoutes[0].SecurityPolicy.Ip)
	}
}

func TestToProtoAuthNTranslatesAllJWTIssuers(t *testing.T) {
	cfg := &ir.SecurityAuthNConfig{
		JWT: &ir.JwtAuthConfig{
			Issuers: []ir.JwtIssuerConfig{
				{
					Issuer:       "https://issuer-a.example",
					JwksURL:      "https://issuer-a.example/jwks.json",
					Audience:     "gateway",
					HeaderName:   "Authorization",
					TokenPrefix:  "Bearer ",
					CacheTTLSecs: 30,
					ClaimsToHeader: []ir.ClaimToHeader{
						{Claim: "sub", Header: "X-Subject"},
						{Claim: "tier", Header: "X-Tier"},
					},
				},
				{
					Issuer:       "https://issuer-b.example",
					JwksURL:      "https://issuer-b.example/jwks.json",
					Audience:     "service-b",
					CacheTTLSecs: 120,
					ClaimsToHeader: []ir.ClaimToHeader{
						{Claim: "email", Header: "X-Email"},
					},
				},
			},
		},
	}

	got := toProtoAuthN(cfg)
	if got == nil || got.Jwt == nil {
		t.Fatalf("toProtoAuthN returned no JWT config: %#v", got)
	}
	if len(got.Jwt.Issuers) != 2 {
		t.Fatalf("proto issuers = %d, want 2: %#v", len(got.Jwt.Issuers), got.Jwt.Issuers)
	}
	first := got.Jwt.Issuers[0]
	if first.Issuer != "https://issuer-a.example" || first.JwksUrl != "https://issuer-a.example/jwks.json" ||
		first.Audience != "gateway" || first.CacheTtlSecs != 30 {
		t.Fatalf("unexpected first issuer: %#v", first)
	}
	if first.ClaimsToHeaders["sub"] != "X-Subject" || first.ClaimsToHeaders["tier"] != "X-Tier" {
		t.Fatalf("unexpected first issuer claims: %#v", first.ClaimsToHeaders)
	}
	second := got.Jwt.Issuers[1]
	if second.Issuer != "https://issuer-b.example" || second.Audience != "service-b" ||
		second.CacheTtlSecs != 120 || second.ClaimsToHeaders["email"] != "X-Email" {
		t.Fatalf("unexpected second issuer: %#v", second)
	}
}

func TestToProtoAuthNEmptyJWTIssuersProducesNoJWTConfig(t *testing.T) {
	for _, jwt := range []*ir.JwtAuthConfig{
		{},
		{Issuers: []ir.JwtIssuerConfig{}},
	} {
		got := toProtoAuthN(&ir.SecurityAuthNConfig{JWT: jwt})
		if got == nil {
			t.Fatal("toProtoAuthN returned nil authn config")
		}
		if got.Jwt != nil {
			t.Fatalf("empty issuer list produced JWT config: %#v", got.Jwt)
		}
	}
}
