package xds

import (
	"testing"

	"github.com/nantian-gw/gateway/internal/ir"
)

func testSecurityPolicyConfig() *ir.SecurityPolicyConfig {
	return &ir.SecurityPolicyConfig{
		AuthN: &ir.SecurityAuthNConfig{
			JWT: &ir.JwtAuthConfig{
				Issuer:       "https://issuer.example",
				JwksURL:      "https://issuer.example/.well-known/jwks.json",
				Audience:     "gateway",
				HeaderName:   "Authorization",
				TokenPrefix:  "Bearer ",
				CacheTTLSecs: 60,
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
