package policies_test

import (
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/nantian-gw/gateway/internal/constants"
	"github.com/nantian-gw/gateway/internal/gatewayexp/securitypolicy"
	"github.com/nantian-gw/gateway/internal/ir"
	"github.com/nantian-gw/gateway/internal/translator/policies"
)

func securityPolicyTarget(kind string, name string) gatewayv1.LocalPolicyTargetReference {
	group := gatewayv1.Group("gateway.networking.k8s.io")
	if kind == "Service" {
		group = ""
	}
	return gatewayv1.LocalPolicyTargetReference{
		Group: group,
		Kind:  gatewayv1.Kind(kind),
		Name:  gatewayv1.ObjectName(name),
	}
}

func denyAllPolicy(name, namespace string, targets ...gatewayv1.LocalPolicyTargetReference) securitypolicy.SecurityPolicy {
	return securitypolicy.SecurityPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Spec: securitypolicy.SecurityPolicySpec{
			TargetRefs: targets,
			IP:         &securitypolicy.SecurityIPConfig{DenyCIDRs: []string{"10.0.0.0/8"}},
		},
	}
}

func TestTranslateSecurityPoliciesNamespaceIsolationAndTargetKinds(t *testing.T) {
	nsA := denyAllPolicy("shared", "ns-a",
		securityPolicyTarget("Gateway", "gw"),
		securityPolicyTarget("HTTPRoute", "route"),
	)
	nsA.Spec.IP = &securitypolicy.SecurityIPConfig{DenyCIDRs: []string{"10.1.0.0/16"}}
	nsB := denyAllPolicy("shared", "ns-b",
		securityPolicyTarget("Gateway", "gw"),
		securityPolicyTarget("GRPCRoute", "route"),
		securityPolicyTarget("Service", "backend"),
	)
	nsB.Spec.IP = &securitypolicy.SecurityIPConfig{DenyCIDRs: []string{"10.2.0.0/16"}}

	listeners, routes, backends := policies.TranslateSecurityPolicies(
		[]securitypolicy.SecurityPolicy{nsA, nsB},
	)

	if len(listeners) != 2 {
		t.Fatalf("listener policies = %d, want 2", len(listeners))
	}
	if got := listeners["ns-a/gw"].IP.DenyCIDRs; len(got) != 1 || got[0] != "10.1.0.0/16" {
		t.Fatalf("listener ns-a/gw deny CIDRs = %v, want [10.1.0.0/16]", got)
	}
	if got := listeners["ns-b/gw"].IP.DenyCIDRs; len(got) != 1 || got[0] != "10.2.0.0/16" {
		t.Fatalf("listener ns-b/gw deny CIDRs = %v, want [10.2.0.0/16]", got)
	}
	if _, ok := routes["ns-a/route"]; !ok {
		t.Fatalf("expected HTTPRoute target in ns-a/route, got %#v", routes)
	}
	if _, ok := routes["ns-b/route"]; !ok {
		t.Fatalf("expected GRPCRoute target in ns-b/route, got %#v", routes)
	}
	if got := backends["ns-b/backend"].IP.DenyCIDRs; len(got) != 1 || got[0] != "10.2.0.0/16" {
		t.Fatalf("backend ns-b/backend deny CIDRs = %v, want [10.2.0.0/16]", got)
	}
}

func TestApplySecurityPoliciesAttachesAllResourceKindsWithNamespaceIsolation(t *testing.T) {
	nsA := denyAllPolicy("policy", "ns-a",
		securityPolicyTarget("Gateway", "gw"),
		securityPolicyTarget("HTTPRoute", "http-route"),
		securityPolicyTarget("GRPCRoute", "grpc-route"),
		securityPolicyTarget("Service", "backend"),
	)
	nsA.Spec.IP = &securitypolicy.SecurityIPConfig{DenyCIDRs: []string{"10.1.0.0/16"}}
	nsB := denyAllPolicy("policy", "ns-b",
		securityPolicyTarget("Gateway", "gw"),
		securityPolicyTarget("HTTPRoute", "http-route"),
		securityPolicyTarget("GRPCRoute", "grpc-route"),
		securityPolicyTarget("Service", "backend"),
	)
	nsB.Spec.IP = &securitypolicy.SecurityIPConfig{DenyCIDRs: []string{"10.2.0.0/16"}}

	snapshot := &ir.Snapshot{
		Listeners: []ir.Listener{
			{Name: "listener-a", Metadata: map[string]string{constants.KubeNamespace: "ns-a", "gateway": "gw"}},
			{Name: "listener-b", Metadata: map[string]string{constants.KubeNamespace: "ns-b", "gateway": "gw"}},
		},
		HTTPRoutes: []ir.HTTPRoute{
			{Name: "http-route", Namespace: "ns-a"},
			{Name: "http-route", Namespace: "ns-b"},
		},
		GRPCRoutes: []ir.GRPCRoute{
			{Name: "grpc-route", Namespace: "ns-a"},
			{Name: "grpc-route", Namespace: "ns-b"},
		},
		Backends: []ir.BackendCluster{
			{Name: "backend", Namespace: "ns-a"},
			{Name: "backend", Namespace: "ns-b"},
		},
	}

	policies.ApplySecurityPolicies(snapshot, []securitypolicy.SecurityPolicy{nsA, nsB})

	assertDenyCIDR(t, snapshot.Listeners[0].SecurityPolicy, "10.1.0.0/16", "ns-a listener")
	assertDenyCIDR(t, snapshot.Listeners[1].SecurityPolicy, "10.2.0.0/16", "ns-b listener")
	assertDenyCIDR(t, snapshot.HTTPRoutes[0].SecurityPolicy, "10.1.0.0/16", "ns-a HTTPRoute")
	assertDenyCIDR(t, snapshot.HTTPRoutes[1].SecurityPolicy, "10.2.0.0/16", "ns-b HTTPRoute")
	assertDenyCIDR(t, snapshot.GRPCRoutes[0].SecurityPolicy, "10.1.0.0/16", "ns-a GRPCRoute")
	assertDenyCIDR(t, snapshot.GRPCRoutes[1].SecurityPolicy, "10.2.0.0/16", "ns-b GRPCRoute")
	assertDenyCIDR(t, snapshot.Backends[0].SecurityPolicy, "10.1.0.0/16", "ns-a backend")
	assertDenyCIDR(t, snapshot.Backends[1].SecurityPolicy, "10.2.0.0/16", "ns-b backend")
}

func TestApplySecurityPoliciesOldestPolicyWinsAndMultipleTargetRefsApply(t *testing.T) {
	older := denyAllPolicy("older", "default",
		securityPolicyTarget("Gateway", "gw"),
		securityPolicyTarget("HTTPRoute", "route"),
	)
	older.CreationTimestamp = metav1.NewTime(time.Unix(100, 0))
	older.Spec.IP = &securitypolicy.SecurityIPConfig{DenyCIDRs: []string{"10.1.0.0/16"}}

	newer := denyAllPolicy("newer", "default",
		securityPolicyTarget("Gateway", "gw"),
		securityPolicyTarget("HTTPRoute", "route"),
	)
	newer.CreationTimestamp = metav1.NewTime(time.Unix(200, 0))
	newer.Spec.IP = &securitypolicy.SecurityIPConfig{DenyCIDRs: []string{"10.2.0.0/16"}}

	snapshot := &ir.Snapshot{
		Listeners:  []ir.Listener{{Name: "listener", Metadata: map[string]string{constants.KubeNamespace: "default", "gateway": "gw"}}},
		HTTPRoutes: []ir.HTTPRoute{{Name: "route", Namespace: "default"}},
	}

	policies.ApplySecurityPolicies(snapshot, []securitypolicy.SecurityPolicy{newer, older})

	assertDenyCIDR(t, snapshot.Listeners[0].SecurityPolicy, "10.1.0.0/16", "oldest listener policy")
	assertDenyCIDR(t, snapshot.HTTPRoutes[0].SecurityPolicy, "10.1.0.0/16", "oldest route policy")
}

func TestApplySecurityPoliciesClearsRemovedPolicies(t *testing.T) {
	snapshot := &ir.Snapshot{
		Listeners: []ir.Listener{{
			Name:           "listener",
			Metadata:       map[string]string{constants.KubeNamespace: "default", "gateway": "gw"},
			SecurityPolicy: &ir.SecurityPolicyConfig{},
		}},
	}

	policies.ApplySecurityPolicies(snapshot, nil)

	if snapshot.Listeners[0].SecurityPolicy != nil {
		t.Fatalf("expected stale SecurityPolicy to be cleared, got %#v", snapshot.Listeners[0].SecurityPolicy)
	}
}

func assertDenyCIDR(t *testing.T, cfg *ir.SecurityPolicyConfig, want, label string) {
	t.Helper()
	if cfg == nil || cfg.IP == nil {
		t.Fatalf("%s SecurityPolicy IP config is nil: %#v", label, cfg)
	}
	if len(cfg.IP.DenyCIDRs) != 1 || cfg.IP.DenyCIDRs[0] != want {
		t.Fatalf("%s deny CIDRs = %v, want [%s]", label, cfg.IP.DenyCIDRs, want)
	}
}

func TestTranslateSecurityPolicyJWTMultipleIssuers(t *testing.T) {
	policy := securitypolicy.SecurityPolicy{
		ObjectMeta: metav1.ObjectMeta{Name: "jwt", Namespace: "default"},
		Spec: securitypolicy.SecurityPolicySpec{
			TargetRefs: []gatewayv1.LocalPolicyTargetReference{securityPolicyTarget("HTTPRoute", "route")},
			AuthN: &securitypolicy.SecurityAuthNConfig{
				JWT: &securitypolicy.JwtAuthConfig{
					Issuers: []securitypolicy.JwtIssuer{
						{
							Issuer:       "https://issuer-a.example",
							JwksURL:      "https://issuer-a.example/jwks.json",
							Audience:     "gateway",
							HeaderName:   "Authorization",
							TokenPrefix:  "Bearer ",
							CacheTTLSecs: 30,
							ClaimsToHeaders: map[string]string{
								"z-claim": "X-Z",
								"sub":     "X-Subject",
							},
						},
						{
							Issuer:          "https://issuer-b.example",
							JwksURL:         "https://issuer-b.example/jwks.json",
							Audience:        "service-b",
							CacheTTLSecs:    120,
							ClaimsToHeaders: map[string]string{"email": "X-Email"},
						},
					},
				},
			},
		},
	}

	cfg := policies.TranslateSecurityPolicy(policy)
	if cfg.AuthN == nil || cfg.AuthN.JWT == nil {
		t.Fatalf("JWT config not translated: %#v", cfg.AuthN)
	}
	if len(cfg.AuthN.JWT.Issuers) != 2 {
		t.Fatalf("IR issuers = %d, want 2: %#v", len(cfg.AuthN.JWT.Issuers), cfg.AuthN.JWT.Issuers)
	}
	first := cfg.AuthN.JWT.Issuers[0]
	if first.Issuer != "https://issuer-a.example" || first.JwksURL != "https://issuer-a.example/jwks.json" ||
		first.Audience != "gateway" || first.HeaderName != "Authorization" ||
		first.TokenPrefix != "Bearer " || first.CacheTTLSecs != 30 {
		t.Fatalf("unexpected first issuer: %#v", first)
	}
	if len(first.ClaimsToHeader) != 2 ||
		first.ClaimsToHeader[0] != (ir.ClaimToHeader{Claim: "sub", Header: "X-Subject"}) ||
		first.ClaimsToHeader[1] != (ir.ClaimToHeader{Claim: "z-claim", Header: "X-Z"}) {
		t.Fatalf("unexpected first issuer claims (want sorted): %#v", first.ClaimsToHeader)
	}
	second := cfg.AuthN.JWT.Issuers[1]
	if second.Issuer != "https://issuer-b.example" || second.JwksURL != "https://issuer-b.example/jwks.json" ||
		second.Audience != "service-b" || second.CacheTTLSecs != 120 {
		t.Fatalf("unexpected second issuer: %#v", second)
	}
	if len(second.ClaimsToHeader) != 1 || second.ClaimsToHeader[0] != (ir.ClaimToHeader{Claim: "email", Header: "X-Email"}) {
		t.Fatalf("unexpected second issuer claims: %#v", second.ClaimsToHeader)
	}
}

func TestTranslateSecurityPolicyJWTEmptyIssuers(t *testing.T) {
	for _, jwt := range []*securitypolicy.JwtAuthConfig{
		{},
		{Issuers: []securitypolicy.JwtIssuer{}},
	} {
		policy := securitypolicy.SecurityPolicy{
			ObjectMeta: metav1.ObjectMeta{Name: "jwt-empty", Namespace: "default"},
			Spec: securitypolicy.SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{securityPolicyTarget("HTTPRoute", "route")},
				AuthN:      &securitypolicy.SecurityAuthNConfig{JWT: jwt},
			},
		}
		cfg := policies.TranslateSecurityPolicy(policy)
		if cfg.AuthN == nil {
			t.Fatal("expected AuthN config to be present")
		}
		if cfg.AuthN.JWT != nil {
			t.Fatalf("empty issuer list produced JWT config: %#v", cfg.AuthN.JWT)
		}
	}
}
