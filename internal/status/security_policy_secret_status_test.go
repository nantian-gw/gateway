package status

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	securitypolicy "github.com/nantian-gw/gateway/internal/gatewayexp/securitypolicy"
)

func TestReconcileSecurityPolicyObjectReportsMissingSecret(t *testing.T) {
	scheme := newScheme(t)

	k8sClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithStatusSubresource(&securitypolicy.SecurityPolicy{}).
		WithObjects(
			&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "default"}},
			&securitypolicy.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{Name: "my-sp", Namespace: "default", Generation: 1},
				Spec: securitypolicy.SecurityPolicySpec{
					TargetRefs: []gatewayv1.LocalPolicyTargetReference{},
					AuthN: &securitypolicy.SecurityAuthNConfig{
						BasicAuth: &securitypolicy.BasicAuthConfig{HtpasswdRef: "missing-htpasswd"},
					},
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
	if len(obj.Status.Conditions) != 1 {
		t.Fatalf("expected 1 condition, got %d", len(obj.Status.Conditions))
	}
	assertCondition(t, obj.Status.Conditions, "Accepted", metav1.ConditionFalse, "SecretNotFound", 1)
	assertConditionMessage(t, obj.Status.Conditions, "Accepted", `referenced Secret "missing-htpasswd" for authn.basicAuth.htpasswdRef was not found`)
}
