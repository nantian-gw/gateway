package translator

import (
	"context"
	"io"
	"log/slog"
	"testing"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	securitypolicy "github.com/nantian-gw/gateway/internal/gatewayexp/securitypolicy"
	"github.com/nantian-gw/gateway/internal/ir"
	"github.com/nantian-gw/gateway/internal/translator/testutil"
)

func newPartialSecurityPolicyClient(t *testing.T) (client.Client, gatewayv1.GatewayController) {
	t.Helper()
	scheme := testutil.BuildSupportScheme(t)
	controllerName := gatewayv1.GatewayController("gateway.networking.k8s.io/nantian-gw")
	portNumber := gatewayv1.PortNumber(80)

	return testutil.NewTranslatorClientBuilder(scheme).
		WithObjects(
			&corev1.Namespace{
				ObjectMeta: metav1.ObjectMeta{
					Name:   "default",
					Labels: map[string]string{"kubernetes.io/metadata.name": "default"},
				},
			},
			&gatewayv1.GatewayClass{
				ObjectMeta: metav1.ObjectMeta{Name: "nantian-gw"},
				Spec:       gatewayv1.GatewayClassSpec{ControllerName: controllerName},
			},
			&gatewayv1.Gateway{
				ObjectMeta: metav1.ObjectMeta{Name: "gw", Namespace: "default"},
				Spec: gatewayv1.GatewaySpec{
					GatewayClassName: "nantian-gw",
					Listeners: []gatewayv1.Listener{{
						Name:     "http",
						Protocol: gatewayv1.HTTPProtocolType,
						Port:     80,
					}},
				},
			},
			&gatewayv1.HTTPRoute{
				ObjectMeta: metav1.ObjectMeta{Name: "route", Namespace: "default"},
				Spec: gatewayv1.HTTPRouteSpec{
					CommonRouteSpec: gatewayv1.CommonRouteSpec{
						ParentRefs: []gatewayv1.ParentReference{{Name: "gw"}},
					},
					Rules: []gatewayv1.HTTPRouteRule{{
						BackendRefs: []gatewayv1.HTTPBackendRef{{
							BackendRef: gatewayv1.BackendRef{
								BackendObjectReference: gatewayv1.BackendObjectReference{
									Name: "echo",
									Port: &portNumber,
								},
							},
						}},
					}},
				},
			},
			&corev1.Service{
				ObjectMeta: metav1.ObjectMeta{Name: "echo", Namespace: "default"},
				Spec: corev1.ServiceSpec{
					Ports: []corev1.ServicePort{{
						Name:       "http",
						Port:       8080,
						TargetPort: intstr.FromInt(8080),
						Protocol:   corev1.ProtocolTCP,
					}},
				},
			},
			&discoveryv1.EndpointSlice{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "echo-1",
					Namespace: "default",
					Labels:    map[string]string{discoveryv1.LabelServiceName: "echo"},
				},
				Ports:     []discoveryv1.EndpointPort{{Port: ptr[int32](8080)}},
				Endpoints: []discoveryv1.Endpoint{{Addresses: []string{"10.0.0.10"}}},
			},
			&securitypolicy.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{Name: "gateway-security", Namespace: "default"},
				Spec: securitypolicy.SecurityPolicySpec{
					TargetRefs: []gatewayv1.LocalPolicyTargetReference{{
						Group: "gateway.networking.k8s.io",
						Kind:  "Gateway",
						Name:  "gw",
					}},
					IP: &securitypolicy.SecurityIPConfig{DenyCIDRs: []string{"10.0.0.0/8"}},
				},
			},
			&securitypolicy.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{Name: "route-security", Namespace: "default"},
				Spec: securitypolicy.SecurityPolicySpec{
					TargetRefs: []gatewayv1.LocalPolicyTargetReference{{
						Group: "gateway.networking.k8s.io",
						Kind:  "HTTPRoute",
						Name:  "route",
					}},
					CORS: &securitypolicy.SecurityCORSConfig{AllowOrigins: []string{"https://app.example"}},
				},
			},
			&securitypolicy.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{Name: "service-security", Namespace: "default"},
				Spec: securitypolicy.SecurityPolicySpec{
					TargetRefs: []gatewayv1.LocalPolicyTargetReference{{
						Group: "",
						Kind:  "Service",
						Name:  "echo",
					}},
					RateLimit: []securitypolicy.RateLimitRule{{RequestsPerSecond: 10, Burst: 20}},
				},
			},
		).
		Build(), controllerName
}

func echoBackend(t *testing.T, snapshot *ir.Snapshot) *ir.BackendCluster {
	t.Helper()
	for i := range snapshot.Backends {
		if snapshot.Backends[i].Namespace == "default" && snapshot.Backends[i].Metadata["service"] == "echo" {
			return &snapshot.Backends[i]
		}
	}
	t.Fatalf("echo backend not found: %#v", snapshot.Backends)
	return nil
}

func TestPartialRebuildsPreserveSecurityPolicies(t *testing.T) {
	cl, controllerName := newPartialSecurityPolicyClient(t)
	ctx := context.Background()
	xlator := New(string(controllerName), slog.New(slog.NewTextHandler(io.Discard, nil)))

	current, err := xlator.Build(ctx, cl)
	if err != nil {
		t.Fatalf("Build returned error: %v", err)
	}
	if len(current.Listeners) != 1 || current.Listeners[0].SecurityPolicy == nil {
		t.Fatalf("expected listener SecurityPolicy after Build, got %#v", current.Listeners)
	}
	if len(current.HTTPRoutes) != 1 || current.HTTPRoutes[0].SecurityPolicy == nil {
		t.Fatalf("expected HTTPRoute SecurityPolicy after Build, got %#v", current.HTTPRoutes)
	}
	if echoBackend(t, current).SecurityPolicy == nil {
		t.Fatalf("expected backend SecurityPolicy after Build, got %#v", current.Backends)
	}

	afterRoutes, err := xlator.BuildRoutesForSnapshot(
		ctx,
		cl,
		current,
		[]client.ObjectKey{{Namespace: "default", Name: "route"}},
		nil, nil, nil, nil,
	)
	if err != nil {
		t.Fatalf("BuildRoutesForSnapshot returned error: %v", err)
	}
	if len(afterRoutes.HTTPRoutes) != 1 || afterRoutes.HTTPRoutes[0].SecurityPolicy == nil {
		t.Fatalf("expected HTTPRoute SecurityPolicy to survive partial route rebuild, got %#v", afterRoutes.HTTPRoutes)
	}
	if got := afterRoutes.HTTPRoutes[0].SecurityPolicy.CORS; got == nil || len(got.AllowOrigins) != 1 || got.AllowOrigins[0] != "https://app.example" {
		t.Fatalf("unexpected HTTPRoute SecurityPolicy after partial route rebuild: %#v", afterRoutes.HTTPRoutes[0].SecurityPolicy)
	}
	if got := echoBackend(t, afterRoutes).SecurityPolicy; got == nil || len(got.RateLimit) != 1 || got.RateLimit[0].RequestsPerSecond != 10 {
		t.Fatalf("expected backend SecurityPolicy to survive partial route rebuild, got %#v", got)
	}

	afterBackends, err := xlator.BuildBackendsForSnapshot(
		ctx,
		cl,
		afterRoutes,
		[]client.ObjectKey{{Namespace: "default", Name: "echo"}},
		nil,
	)
	if err != nil {
		t.Fatalf("BuildBackendsForSnapshot returned error: %v", err)
	}
	rebuilt := ir.Snapshot{Backends: afterBackends}
	if got := echoBackend(t, &rebuilt).SecurityPolicy; got == nil || len(got.RateLimit) != 1 || got.RateLimit[0].RequestsPerSecond != 10 {
		t.Fatalf("expected backend SecurityPolicy to survive partial backend rebuild, got %#v", got)
	}

	afterListeners, err := xlator.BuildGatewayListenersForSnapshot(
		ctx,
		cl,
		afterRoutes,
		[]client.ObjectKey{{Namespace: "default", Name: "gw"}},
	)
	if err != nil {
		t.Fatalf("BuildGatewayListenersForSnapshot returned error: %v", err)
	}
	if len(afterListeners.Listeners) != 1 || afterListeners.Listeners[0].SecurityPolicy == nil {
		t.Fatalf("expected listener SecurityPolicy to survive partial listener rebuild, got %#v", afterListeners.Listeners)
	}
	if got := afterListeners.Listeners[0].SecurityPolicy.IP; got == nil || len(got.DenyCIDRs) != 1 || got.DenyCIDRs[0] != "10.0.0.0/8" {
		t.Fatalf("unexpected listener SecurityPolicy after partial listener rebuild: %#v", afterListeners.Listeners[0].SecurityPolicy)
	}
}

func TestPartialRebuildsClearSecurityPolicyAfterDeletion(t *testing.T) {
	cl, controllerName := newPartialSecurityPolicyClient(t)
	ctx := context.Background()
	xlator := New(string(controllerName), slog.New(slog.NewTextHandler(io.Discard, nil)))

	current, err := xlator.Build(ctx, cl)
	if err != nil {
		t.Fatalf("Build returned error: %v", err)
	}

	for _, name := range []string{"gateway-security", "route-security", "service-security"} {
		policy := &securitypolicy.SecurityPolicy{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"},
		}
		if err := cl.Delete(ctx, policy); err != nil {
			t.Fatalf("failed to delete SecurityPolicy %s: %v", name, err)
		}
	}

	afterRoutes, err := xlator.BuildRoutesForSnapshot(
		ctx,
		cl,
		current,
		[]client.ObjectKey{{Namespace: "default", Name: "route"}},
		nil, nil, nil, nil,
	)
	if err != nil {
		t.Fatalf("BuildRoutesForSnapshot returned error: %v", err)
	}
	if len(afterRoutes.HTTPRoutes) != 1 || afterRoutes.HTTPRoutes[0].SecurityPolicy != nil {
		t.Fatalf("expected HTTPRoute SecurityPolicy to be cleared after deletion, got %#v", afterRoutes.HTTPRoutes)
	}

	afterBackends, err := xlator.BuildBackendsForSnapshot(
		ctx,
		cl,
		afterRoutes,
		[]client.ObjectKey{{Namespace: "default", Name: "echo"}},
		nil,
	)
	if err != nil {
		t.Fatalf("BuildBackendsForSnapshot returned error: %v", err)
	}
	rebuilt := ir.Snapshot{Backends: afterBackends}
	if got := echoBackend(t, &rebuilt).SecurityPolicy; got != nil {
		t.Fatalf("expected backend SecurityPolicy to be cleared by partial backend rebuild, got %#v", got)
	}

	afterListeners, err := xlator.BuildGatewayListenersForSnapshot(
		ctx,
		cl,
		afterRoutes,
		[]client.ObjectKey{{Namespace: "default", Name: "gw"}},
	)
	if err != nil {
		t.Fatalf("BuildGatewayListenersForSnapshot returned error: %v", err)
	}
	if len(afterListeners.Listeners) != 1 || afterListeners.Listeners[0].SecurityPolicy != nil {
		t.Fatalf("expected listener SecurityPolicy to be cleared after deletion, got %#v", afterListeners.Listeners)
	}
}
