package xds

import (
	"testing"

	"google.golang.org/protobuf/proto"

	controlv1 "github.com/nantian-gw/proto/gateway/control/v1"

	"github.com/nantian-gw/gateway/internal/ir"
)

func TestSecretMaterialProjectedToFullAndDeltaSnapshots(t *testing.T) {
	snapshot := &ir.Snapshot{
		Secrets: []ir.SecretMaterial{{
			Namespace:        "default",
			Name:             "policy-auth",
			KeyPEM:           "session-signing-key-value",
			Htpasswd:         "alice:$2y$10$hash",
			OIDCClientSecret: "client-secret-value",
		}},
	}

	full := toProtoSnapshot(snapshot)
	if len(full.Secrets) != 1 {
		t.Fatalf("expected 1 full snapshot secret, got %d", len(full.Secrets))
	}
	got := full.Secrets[0]
	if got.KeyPem != "session-signing-key-value" ||
		got.Htpasswd != "alice:$2y$10$hash" ||
		got.OidcClientSecret != "client-secret-value" {
		t.Fatalf("unexpected full snapshot secret material: %#v", got)
	}

	delta, err := deltaSecretResources(snapshot, []string{"policy-auth"})
	if err != nil {
		t.Fatalf("deltaSecretResources returned error: %v", err)
	}
	if len(delta) != 1 {
		t.Fatalf("expected 1 delta secret resource, got %d", len(delta))
	}
	var deltaSecret controlv1.SecretMaterial
	if err := proto.Unmarshal(delta[0].GetResource().GetValue(), &deltaSecret); err != nil {
		t.Fatalf("unmarshal delta secret resource: %v", err)
	}
	if deltaSecret.KeyPem != "session-signing-key-value" ||
		deltaSecret.Htpasswd != "alice:$2y$10$hash" ||
		deltaSecret.OidcClientSecret != "client-secret-value" {
		t.Fatalf("unexpected delta secret material: %#v", &deltaSecret)
	}
}
