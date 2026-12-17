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
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	securitypolicy "github.com/nantian-gw/gateway/internal/gatewayexp/securitypolicy"
	"github.com/nantian-gw/gateway/internal/ir"
	"github.com/nantian-gw/gateway/internal/translator/testutil"
)

func TestBuildAppliesSecurityPolicyToGatewayRouteAndService(t *testing.T) {
	scheme := testutil.BuildSupportScheme(t)
	controllerName := gatewayv1.GatewayController("gateway.networking.k8s.io/nantian-gw")
	pathType := gatewayv1.PathMatchPathPrefix
	portNumber := gatewayv1.PortNumber(8080)

	k8sClient := testutil.NewTranslatorClientBuilder(scheme).
		WithObjects(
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
				Status: gatewayv1.GatewayStatus{
					Listeners: []gatewayv1.ListenerStatus{{
						Name:           "http",
						AttachedRoutes: 1,
						Conditions: []metav1.Condition{
							{Type: string(gatewayv1.ListenerConditionAccepted), Status: metav1.ConditionTrue, ObservedGeneration: 1},
							{Type: string(gatewayv1.ListenerConditionProgrammed), Status: metav1.ConditionTrue, ObservedGeneration: 1},
							{Type: string(gatewayv1.ListenerConditionResolvedRefs), Status: metav1.ConditionTrue, ObservedGeneration: 1},
						},
					}},
				},
			},
			&gatewayv1.HTTPRoute{
				ObjectMeta: metav1.ObjectMeta{Name: "route", Namespace: "default"},
				Spec: gatewayv1.HTTPRouteSpec{
					CommonRouteSpec: gatewayv1.CommonRouteSpec{
						ParentRefs: []gatewayv1.ParentReference{{
							Name:        "gw",
							SectionName: ptr[gatewayv1.SectionName]("http"),
						}},
					},
					Rules: []gatewayv1.HTTPRouteRule{{
						Matches: []gatewayv1.HTTPRouteMatch{{
							Path: &gatewayv1.HTTPPathMatch{Type: &pathType, Value: ptr("/")},
						}},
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
				Status: gatewayv1.HTTPRouteStatus{
					RouteStatus: gatewayv1.RouteStatus{Parents: []gatewayv1.RouteParentStatus{{
						ControllerName: controllerName,
						ParentRef: gatewayv1.ParentReference{
							Name:        "gw",
							SectionName: ptr[gatewayv1.SectionName]("http"),
						},
						Conditions: []metav1.Condition{
							{Type: string(gatewayv1.RouteConditionAccepted), Status: metav1.ConditionTrue, ObservedGeneration: 1},
							{Type: string(gatewayv1.RouteConditionResolvedRefs), Status: metav1.ConditionTrue, ObservedGeneration: 1},
						},
					}}},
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
		Build()

	xlator := New(string(controllerName), slog.New(slog.NewTextHandler(io.Discard, nil)))
	snapshot, err := xlator.Build(context.Background(), k8sClient)
	if err != nil {
		t.Fatalf("Build returned error: %v", err)
	}

	if len(snapshot.Listeners) != 1 || snapshot.Listeners[0].SecurityPolicy == nil {
		t.Fatalf("expected listener SecurityPolicy, got %#v", snapshot.Listeners)
	}
	if got := snapshot.Listeners[0].SecurityPolicy.IP; got == nil || len(got.DenyCIDRs) != 1 || got.DenyCIDRs[0] != "10.0.0.0/8" {
		t.Fatalf("unexpected listener SecurityPolicy IP: %#v", got)
	}

	if len(snapshot.HTTPRoutes) != 1 || snapshot.HTTPRoutes[0].SecurityPolicy == nil {
		t.Fatalf("expected HTTPRoute SecurityPolicy, got %#v", snapshot.HTTPRoutes)
	}
	if got := snapshot.HTTPRoutes[0].SecurityPolicy.CORS; got == nil || len(got.AllowOrigins) != 1 || got.AllowOrigins[0] != "https://app.example" {
		t.Fatalf("unexpected HTTPRoute SecurityPolicy CORS: %#v", got)
	}

	if len(snapshot.Backends) != 1 {
		t.Fatalf("expected 1 backend, got %#v", snapshot.Backends)
	}
	var backend *ir.BackendCluster
	for i := range snapshot.Backends {
		if snapshot.Backends[i].Namespace == "default" && snapshot.Backends[i].Metadata["service"] == "echo" {
			backend = &snapshot.Backends[i]
			break
		}
	}
	if backend == nil {
		t.Fatalf("echo backend not found: %#v", snapshot.Backends)
	}
	if backend.SecurityPolicy == nil || len(backend.SecurityPolicy.RateLimit) != 1 || backend.SecurityPolicy.RateLimit[0].RequestsPerSecond != 10 {
		t.Fatalf("unexpected backend SecurityPolicy: %#v", backend.SecurityPolicy)
	}
}
