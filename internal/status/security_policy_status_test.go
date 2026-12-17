package status

import (
	"context"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/event"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	securitypolicy "github.com/nantian-gw/gateway/internal/gatewayexp/securitypolicy"
)

func gatewayTarget(name string) gatewayv1.LocalPolicyTargetReference {
	return gatewayv1.LocalPolicyTargetReference{
		Group: securitypolicy.TargetGroupGateway,
		Kind:  securitypolicy.TargetKindGateway,
		Name:  gatewayv1.ObjectName(name),
	}
}

func httpRouteTarget(name string) gatewayv1.LocalPolicyTargetReference {
	return gatewayv1.LocalPolicyTargetReference{
		Group: securitypolicy.TargetGroupGateway,
		Kind:  securitypolicy.TargetKindHTTPRoute,
		Name:  gatewayv1.ObjectName(name),
	}
}

func grpcRouteTarget(name string) gatewayv1.LocalPolicyTargetReference {
	return gatewayv1.LocalPolicyTargetReference{
		Group: securitypolicy.TargetGroupGateway,
		Kind:  securitypolicy.TargetKindGRPCRoute,
		Name:  gatewayv1.ObjectName(name),
	}
}

func serviceTarget(name string) gatewayv1.LocalPolicyTargetReference {
	return gatewayv1.LocalPolicyTargetReference{
		Group: "",
		Kind:  securitypolicy.TargetKindService,
		Name:  gatewayv1.ObjectName(name),
	}
}

func TestReconcileSecurityPolicyObjectRejectsInvalidSpecsAndMissingTargets(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name                 string
		spec                 securitypolicy.SecurityPolicySpec
		wantReason           string
		wantMessageSubstring string
	}{
		{
			name: "empty policy section",
			spec: securitypolicy.SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{gatewayTarget("gw")},
			},
			wantReason:           securitypolicy.ReasonInvalidSpec,
			wantMessageSubstring: "at least one of authn",
		},
		{
			name: "empty targetRefs",
			spec: securitypolicy.SecurityPolicySpec{
				IP: &securitypolicy.SecurityIPConfig{DenyCIDRs: []string{"10.0.0.0/8"}},
			},
			wantReason:           securitypolicy.ReasonInvalidSpec,
			wantMessageSubstring: "targetRefs",
		},
		{
			name: "empty targetRef name",
			spec: securitypolicy.SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{{Group: "", Kind: "Service", Name: ""}},
				IP:         &securitypolicy.SecurityIPConfig{DenyCIDRs: []string{"10.0.0.0/8"}},
			},
			wantReason:           securitypolicy.ReasonInvalidSpec,
			wantMessageSubstring: "name must not be empty",
		},
		{
			name: "unsupported target kind",
			spec: securitypolicy.SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{{
					Group: "apps", Kind: "Deployment", Name: "echo",
				}},
				IP: &securitypolicy.SecurityIPConfig{DenyCIDRs: []string{"10.0.0.0/8"}},
			},
			wantReason:           securitypolicy.ReasonUnsupportedTarget,
			wantMessageSubstring: "is not supported",
		},
		{
			name: "unsupported target group",
			spec: securitypolicy.SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{{
					Group: "example.com", Kind: "Service", Name: "echo",
				}},
				IP: &securitypolicy.SecurityIPConfig{DenyCIDRs: []string{"10.0.0.0/8"}},
			},
			wantReason:           securitypolicy.ReasonUnsupportedTarget,
			wantMessageSubstring: "is not supported",
		},
		{
			name: "dangling service target",
			spec: securitypolicy.SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{serviceTarget("missing-svc")},
				IP:         &securitypolicy.SecurityIPConfig{DenyCIDRs: []string{"10.0.0.0/8"}},
			},
			wantReason:           securitypolicy.ReasonTargetNotFound,
			wantMessageSubstring: "was not found",
		},
		{
			name: "dangling gateway target",
			spec: securitypolicy.SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{gatewayTarget("missing-gw")},
				IP:         &securitypolicy.SecurityIPConfig{DenyCIDRs: []string{"10.0.0.0/8"}},
			},
			wantReason:           securitypolicy.ReasonTargetNotFound,
			wantMessageSubstring: "was not found",
		},
		{
			name: "dangling httproute target",
			spec: securitypolicy.SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{httpRouteTarget("missing-route")},
				IP:         &securitypolicy.SecurityIPConfig{DenyCIDRs: []string{"10.0.0.0/8"}},
			},
			wantReason:           securitypolicy.ReasonTargetNotFound,
			wantMessageSubstring: "was not found",
		},
		{
			name: "malformed allow CIDR",
			spec: securitypolicy.SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{serviceTarget("echo")},
				IP:         &securitypolicy.SecurityIPConfig{AllowCIDRs: []string{"10.0.0.1"}},
			},
			wantReason:           securitypolicy.ReasonInvalidCIDR,
			wantMessageSubstring: "not a valid CIDR",
		},
		{
			name: "malformed deny CIDR",
			spec: securitypolicy.SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{serviceTarget("echo")},
				IP:         &securitypolicy.SecurityIPConfig{DenyCIDRs: []string{"not-a-cidr"}},
			},
			wantReason:           securitypolicy.ReasonInvalidCIDR,
			wantMessageSubstring: "not a valid CIDR",
		},
		{
			name: "empty ip section",
			spec: securitypolicy.SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{serviceTarget("echo")},
				IP:         &securitypolicy.SecurityIPConfig{},
			},
			wantReason:           securitypolicy.ReasonInvalidSpec,
			wantMessageSubstring: "allowCIDRs or denyCIDRs",
		},
		{
			name: "empty authn section",
			spec: securitypolicy.SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{serviceTarget("echo")},
				AuthN:      &securitypolicy.SecurityAuthNConfig{},
			},
			wantReason:           securitypolicy.ReasonInvalidSpec,
			wantMessageSubstring: "spec.authn must configure",
		},
		{
			name: "jwt without issuers",
			spec: securitypolicy.SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{serviceTarget("echo")},
				AuthN: &securitypolicy.SecurityAuthNConfig{
					JWT: &securitypolicy.JwtAuthConfig{},
				},
			},
			wantReason:           securitypolicy.ReasonInvalidJWT,
			wantMessageSubstring: "issuers must contain at least one issuer",
		},
		{
			name: "jwt issuer with empty issuer",
			spec: securitypolicy.SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{serviceTarget("echo")},
				AuthN: &securitypolicy.SecurityAuthNConfig{
					JWT: &securitypolicy.JwtAuthConfig{
						Issuers: []securitypolicy.JwtIssuer{{JwksURL: "https://issuer.example/jwks"}},
					},
				},
			},
			wantReason:           securitypolicy.ReasonInvalidJWT,
			wantMessageSubstring: "issuer must not be empty",
		},
		{
			name: "jwt issuer with empty jwksUrl",
			spec: securitypolicy.SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{serviceTarget("echo")},
				AuthN: &securitypolicy.SecurityAuthNConfig{
					JWT: &securitypolicy.JwtAuthConfig{
						Issuers: []securitypolicy.JwtIssuer{{Issuer: "https://issuer.example"}},
					},
				},
			},
			wantReason:           securitypolicy.ReasonInvalidJWT,
			wantMessageSubstring: "jwksUrl must not be empty",
		},
		{
			name: "jwt with multiple issuers",
			spec: securitypolicy.SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{serviceTarget("echo")},
				AuthN: &securitypolicy.SecurityAuthNConfig{
					JWT: &securitypolicy.JwtAuthConfig{
						Issuers: []securitypolicy.JwtIssuer{
							{Issuer: "https://a.example", JwksURL: "https://a.example/jwks"},
							{Issuer: "https://b.example", JwksURL: "https://b.example/jwks"},
						},
					},
				},
			},
			wantReason:           securitypolicy.ReasonInvalidJWT,
			wantMessageSubstring: "single issuer",
		},
		{
			name: "rate limit zero requests per second",
			spec: securitypolicy.SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{serviceTarget("echo")},
				RateLimit:  []securitypolicy.RateLimitRule{{RequestsPerSecond: 0}},
			},
			wantReason:           securitypolicy.ReasonInvalidRateLimit,
			wantMessageSubstring: "requestsPerSecond must be greater than 0",
		},
		{
			name: "rate limit invalid scope",
			spec: securitypolicy.SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{serviceTarget("echo")},
				RateLimit:  []securitypolicy.RateLimitRule{{RequestsPerSecond: 5, Scope: "cluster"}},
			},
			wantReason:           securitypolicy.ReasonInvalidRateLimit,
			wantMessageSubstring: "scope",
		},
		{
			name: "rate limit invalid action",
			spec: securitypolicy.SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{serviceTarget("echo")},
				RateLimit:  []securitypolicy.RateLimitRule{{RequestsPerSecond: 5, OnLimit: "drop"}},
			},
			wantReason:           securitypolicy.ReasonInvalidRateLimit,
			wantMessageSubstring: "onLimit",
		},
		{
			name: "empty cors section",
			spec: securitypolicy.SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{serviceTarget("echo")},
				CORS:       &securitypolicy.SecurityCORSConfig{},
			},
			wantReason:           securitypolicy.ReasonInvalidSpec,
			wantMessageSubstring: "spec.cors",
		},
		{
			name: "empty authz section",
			spec: securitypolicy.SecurityPolicySpec{
				TargetRefs: []gatewayv1.LocalPolicyTargetReference{serviceTarget("echo")},
				AuthZ:      &securitypolicy.SecurityAuthZConfig{},
			},
			wantReason:           securitypolicy.ReasonInvalidSpec,
			wantMessageSubstring: "spec.authz must configure external",
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			scheme := newScheme(t)
			k8sClient := fake.NewClientBuilder().
				WithScheme(scheme).
				WithStatusSubresource(&securitypolicy.SecurityPolicy{}).
				WithObjects(
					&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "default"}},
					&gatewayv1.Gateway{ObjectMeta: metav1.ObjectMeta{Name: "gw", Namespace: "default"}},
					&gatewayv1.HTTPRoute{ObjectMeta: metav1.ObjectMeta{Name: "route", Namespace: "default"}},
					&gatewayv1.GRPCRoute{ObjectMeta: metav1.ObjectMeta{Name: "grpc-route", Namespace: "default"}},
					&corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "echo", Namespace: "default"}},
					&securitypolicy.SecurityPolicy{
						ObjectMeta: metav1.ObjectMeta{Name: "my-sp", Namespace: "default", Generation: 3},
						Spec:       tc.spec,
					},
				).
				Build()

			reconciler := New(k8sClient, "gateway.networking.k8s.io/nantian-gw", "127.0.0.1", discardLogger())
			key := client.ObjectKey{Namespace: "default", Name: "my-sp"}
			if err := reconciler.reconcileSecurityPolicyObject(context.Background(), key); err != nil {
				t.Fatalf("reconcileSecurityPolicyObject returned error: %v", err)
			}

			var obj securitypolicy.SecurityPolicy
			if err := k8sClient.Get(context.Background(), key, &obj); err != nil {
				t.Fatalf("Get SecurityPolicy returned error: %v", err)
			}
			if len(obj.Status.Conditions) != 1 {
				t.Fatalf("expected 1 condition, got %#v", obj.Status.Conditions)
			}
			assertCondition(t, obj.Status.Conditions, "Accepted", metav1.ConditionFalse, tc.wantReason, 3)
			message := conditionMessage(t, obj.Status.Conditions, "Accepted")
			if !strings.Contains(message, tc.wantMessageSubstring) {
				t.Fatalf("condition message = %q, want substring %q", message, tc.wantMessageSubstring)
			}
		})
	}
}

func TestReconcileSecurityPolicyObjectAcceptsAllSupportedTargets(t *testing.T) {
	t.Parallel()
	scheme := newScheme(t)
	k8sClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&securitypolicy.SecurityPolicy{}).
		WithObjects(
			&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "default"}},
			&gatewayv1.Gateway{ObjectMeta: metav1.ObjectMeta{Name: "gw", Namespace: "default"}},
			&gatewayv1.HTTPRoute{ObjectMeta: metav1.ObjectMeta{Name: "route", Namespace: "default"}},
			&gatewayv1.GRPCRoute{ObjectMeta: metav1.ObjectMeta{Name: "grpc-route", Namespace: "default"}},
			&corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "echo", Namespace: "default"}},
			&securitypolicy.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{Name: "my-sp", Namespace: "default", Generation: 2},
				Spec: securitypolicy.SecurityPolicySpec{
					TargetRefs: []gatewayv1.LocalPolicyTargetReference{
						gatewayTarget("gw"),
						httpRouteTarget("route"),
						grpcRouteTarget("grpc-route"),
						serviceTarget("echo"),
					},
					IP: &securitypolicy.SecurityIPConfig{DenyCIDRs: []string{"10.0.0.0/8"}},
				},
			},
		).
		Build()

	reconciler := New(k8sClient, "gateway.networking.k8s.io/nantian-gw", "127.0.0.1", discardLogger())
	key := client.ObjectKey{Namespace: "default", Name: "my-sp"}
	if err := reconciler.reconcileSecurityPolicyObject(context.Background(), key); err != nil {
		t.Fatalf("reconcileSecurityPolicyObject returned error: %v", err)
	}

	var obj securitypolicy.SecurityPolicy
	if err := k8sClient.Get(context.Background(), key, &obj); err != nil {
		t.Fatalf("Get SecurityPolicy returned error: %v", err)
	}
	assertCondition(t, obj.Status.Conditions, "Accepted", metav1.ConditionTrue, "Accepted", 2)
	assertConditionMessage(t, obj.Status.Conditions, "Accepted", "SecurityPolicy is accepted by nantian-gw")
}

func TestReconcileSecurityPolicyObjectTracksTargetCreationAndDeletion(t *testing.T) {
	t.Parallel()
	scheme := newScheme(t)
	k8sClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&securitypolicy.SecurityPolicy{}).
		WithObjects(
			&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "default"}},
			&securitypolicy.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{Name: "my-sp", Namespace: "default", Generation: 1},
				Spec: securitypolicy.SecurityPolicySpec{
					TargetRefs: []gatewayv1.LocalPolicyTargetReference{serviceTarget("echo")},
					IP:         &securitypolicy.SecurityIPConfig{DenyCIDRs: []string{"10.0.0.0/8"}},
				},
			},
		).
		Build()

	reconciler := New(k8sClient, "gateway.networking.k8s.io/nantian-gw", "127.0.0.1", discardLogger())
	key := client.ObjectKey{Namespace: "default", Name: "my-sp"}
	ctx := context.Background()

	if err := reconciler.reconcileSecurityPolicyObject(ctx, key); err != nil {
		t.Fatalf("reconcileSecurityPolicyObject returned error: %v", err)
	}
	var obj securitypolicy.SecurityPolicy
	if err := k8sClient.Get(ctx, key, &obj); err != nil {
		t.Fatalf("Get SecurityPolicy returned error: %v", err)
	}
	assertCondition(t, obj.Status.Conditions, "Accepted", metav1.ConditionFalse, securitypolicy.ReasonTargetNotFound, 1)

	svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "echo", Namespace: "default"}}
	if err := k8sClient.Create(ctx, svc); err != nil {
		t.Fatalf("create Service returned error: %v", err)
	}
	if err := reconciler.reconcileSecurityPolicyObject(ctx, key); err != nil {
		t.Fatalf("reconcileSecurityPolicyObject returned error: %v", err)
	}
	if err := k8sClient.Get(ctx, key, &obj); err != nil {
		t.Fatalf("Get SecurityPolicy returned error: %v", err)
	}
	assertCondition(t, obj.Status.Conditions, "Accepted", metav1.ConditionTrue, "Accepted", 1)

	if err := k8sClient.Delete(ctx, svc); err != nil {
		t.Fatalf("delete Service returned error: %v", err)
	}
	if err := reconciler.reconcileSecurityPolicyObject(ctx, key); err != nil {
		t.Fatalf("reconcileSecurityPolicyObject returned error: %v", err)
	}
	if err := k8sClient.Get(ctx, key, &obj); err != nil {
		t.Fatalf("Get SecurityPolicy returned error: %v", err)
	}
	assertCondition(t, obj.Status.Conditions, "Accepted", metav1.ConditionFalse, securitypolicy.ReasonTargetNotFound, 1)
}

func TestSecurityPolicyTargetWatchRequests(t *testing.T) {
	t.Parallel()
	scheme := newScheme(t)
	k8sClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(
			&securitypolicy.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{Name: "sp", Namespace: "default"},
				Spec: securitypolicy.SecurityPolicySpec{
					TargetRefs: []gatewayv1.LocalPolicyTargetReference{
						gatewayTarget("gw"),
						serviceTarget("echo"),
						serviceTarget("echo"),
					},
					IP: &securitypolicy.SecurityIPConfig{DenyCIDRs: []string{"10.0.0.0/8"}},
				},
			},
			&securitypolicy.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{Name: "route-sp", Namespace: "default"},
				Spec: securitypolicy.SecurityPolicySpec{
					TargetRefs: []gatewayv1.LocalPolicyTargetReference{httpRouteTarget("gw")},
					IP:         &securitypolicy.SecurityIPConfig{DenyCIDRs: []string{"10.0.0.0/8"}},
				},
			},
			&securitypolicy.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{Name: "other-ns", Namespace: "other"},
				Spec: securitypolicy.SecurityPolicySpec{
					TargetRefs: []gatewayv1.LocalPolicyTargetReference{gatewayTarget("gw")},
					IP:         &securitypolicy.SecurityIPConfig{DenyCIDRs: []string{"10.0.0.0/8"}},
				},
			},
		).
		Build()

	mapper := securityPolicyTargetWatchRequests(k8sClient)
	ctx := context.Background()

	requests := mapper(ctx, &gatewayv1.Gateway{ObjectMeta: metav1.ObjectMeta{Name: "gw", Namespace: "default"}})
	if len(requests) != 1 || requests[0].Namespace != "default" || requests[0].Name != "sp" {
		t.Fatalf("Gateway requests = %#v, want only default/sp", requests)
	}

	requests = mapper(ctx, &gatewayv1.HTTPRoute{ObjectMeta: metav1.ObjectMeta{Name: "gw", Namespace: "default"}})
	if len(requests) != 1 || requests[0].Namespace != "default" || requests[0].Name != "route-sp" {
		t.Fatalf("HTTPRoute requests = %#v, want only default/route-sp", requests)
	}

	requests = mapper(ctx, &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "echo", Namespace: "default"}})
	if len(requests) != 1 || requests[0].Namespace != "default" || requests[0].Name != "sp" {
		t.Fatalf("Service requests = %#v, want only default/sp", requests)
	}

	requests = mapper(ctx, &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: "missing", Namespace: "default"}})
	if len(requests) != 0 {
		t.Fatalf("unmatched Service requests = %#v, want none", requests)
	}

	requests = mapper(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "default"}})
	if len(requests) != 0 {
		t.Fatalf("unsupported target requests = %#v, want none", requests)
	}
}

func TestSecurityPolicyTargetExistencePredicate(t *testing.T) {
	t.Parallel()
	p := securityPolicyTargetExistencePredicate()
	if !p.Create(event.CreateEvent{}) {
		t.Fatal("expected create events to trigger SecurityPolicy status reconciliation")
	}
	if p.Update(event.UpdateEvent{}) {
		t.Fatal("expected update events to be ignored")
	}
	if !p.Delete(event.DeleteEvent{}) {
		t.Fatal("expected delete events to trigger SecurityPolicy status reconciliation")
	}
	if p.Generic(event.GenericEvent{}) {
		t.Fatal("expected generic events to be ignored")
	}
}
