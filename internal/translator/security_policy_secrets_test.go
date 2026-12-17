package translator

import (
	"context"
	"io"
	"log/slog"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	securitypolicy "github.com/nantian-gw/gateway/internal/gatewayexp/securitypolicy"
	"github.com/nantian-gw/gateway/internal/ir"
	"github.com/nantian-gw/gateway/internal/translator/backends"
	"github.com/nantian-gw/gateway/internal/translator/testutil"
)

func TestBuildLoadsSecurityPolicyAuthSecrets(t *testing.T) {
	scheme := testutil.BuildSupportScheme(t)
	controllerName := gatewayv1.GatewayController("gateway.networking.k8s.io/nantian-gw")

	cl := testutil.NewTranslatorClientBuilder(scheme).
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
			},
			&securitypolicy.SecurityPolicy{
				ObjectMeta: metav1.ObjectMeta{Name: "auth", Namespace: "default"},
				Spec: securitypolicy.SecurityPolicySpec{
					TargetRefs: []gatewayv1.LocalPolicyTargetReference{{
						Group: "gateway.networking.k8s.io",
						Kind:  "Gateway",
						Name:  "gw",
					}},
					AuthN: &securitypolicy.SecurityAuthNConfig{
						BasicAuth: &securitypolicy.BasicAuthConfig{HtpasswdRef: "basic-auth"},
						OIDC: &securitypolicy.OIDCConfig{
							ClientSecretRef:      "oidc-client",
							SessionSigningKeyRef: "oidc-session",
						},
					},
				},
			},
			&corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "basic-auth", Namespace: "default"},
				Type:       corev1.SecretTypeOpaque,
				Data: map[string][]byte{
					backends.SecretKeyHtpasswd: []byte("alice:$2y$10$hash"),
				},
			},
			&corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "oidc-client", Namespace: "default"},
				Type:       corev1.SecretTypeOpaque,
				Data: map[string][]byte{
					backends.SecretKeyClientSecret: []byte("client-secret-value"),
				},
			},
			&corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "oidc-session", Namespace: "default"},
				Type:       corev1.SecretTypeOpaque,
				Data: map[string][]byte{
					backends.SecretKeySessionSigningKey: []byte("session-signing-key-value"),
				},
			},
		).
		Build()

	xlator := New(string(controllerName), slog.New(slog.NewTextHandler(io.Discard, nil)))
	snapshot, err := xlator.Build(context.Background(), cl)
	if err != nil {
		t.Fatalf("Build returned error: %v", err)
	}

	assertSecret := func(secrets []ir.SecretMaterial, name, wantHtpasswd, wantClientSecret, wantKeyPEM string) {
		t.Helper()
		for _, secret := range secrets {
			if secret.Namespace == "default" && secret.Name == name {
				if secret.Htpasswd != wantHtpasswd ||
					secret.OIDCClientSecret != wantClientSecret ||
					secret.KeyPEM != wantKeyPEM {
					t.Fatalf("secret %q material = %#v", name, secret)
				}
				return
			}
		}
		t.Fatalf("secret %q not found in snapshot secrets: %#v", name, secrets)
	}

	assertSecret(snapshot.Secrets, "basic-auth", "alice:$2y$10$hash", "", "")
	assertSecret(snapshot.Secrets, "oidc-client", "", "client-secret-value", "")
	assertSecret(snapshot.Secrets, "oidc-session", "", "", "session-signing-key-value")

	partial, err := xlator.BuildGatewayListenersForSnapshot(
		context.Background(),
		cl,
		snapshot,
		[]client.ObjectKey{{Namespace: "default", Name: "gw"}},
	)
	if err != nil {
		t.Fatalf("BuildGatewayListenersForSnapshot returned error: %v", err)
	}
	assertSecret(partial.Secrets, "basic-auth", "alice:$2y$10$hash", "", "")
	assertSecret(partial.Secrets, "oidc-client", "", "client-secret-value", "")
	assertSecret(partial.Secrets, "oidc-session", "", "", "session-signing-key-value")

	if err := cl.Delete(context.Background(), &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "oidc-client", Namespace: "default"},
	}); err != nil {
		t.Fatalf("Delete oidc-client returned error: %v", err)
	}
	rebuilt, err := xlator.Build(context.Background(), cl)
	if err != nil {
		t.Fatalf("Build after secret deletion returned error: %v", err)
	}
	for _, secret := range rebuilt.Secrets {
		if secret.Namespace == "default" && secret.Name == "oidc-client" {
			t.Fatalf("deleted secret oidc-client remained in snapshot secrets: %#v", secret)
		}
	}
}
