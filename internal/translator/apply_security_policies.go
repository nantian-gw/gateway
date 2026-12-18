package translator

import (
	"context"

	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/nantian-gw/gateway/internal/gatewayexp/securitypolicy"
)

// loadSecurityPolicies lists SecurityPolicy objects cluster-wide, tolerating a
// missing CRD. Partial rebuild paths reuse this so refreshed resources keep a
// matching policy instead of silently dropping it.
func loadSecurityPolicies(ctx context.Context, cl client.Client) ([]securitypolicy.SecurityPolicy, error) {
	var list securitypolicy.SecurityPolicyList
	if err := cl.List(ctx, &list); err != nil {
		if meta.IsNoMatchError(err) || runtime.IsNotRegisteredError(err) {
			return nil, nil
		}
		return nil, err
	}
	return list.Items, nil
}
