package status

import (
	"context"
	"sort"

	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	securitypolicy "github.com/nantian-gw/gateway/internal/gatewayexp/securitypolicy"
)

const statusSecurityPolicySecretRefIndex = "nantian.dev/status.securitypolicy.secret-refs" //nolint:gosec // G101: field index name, not a credential

func statusSecurityPolicySecretRefIndexKeys(object client.Object) []string {
	policy, ok := object.(*securitypolicy.SecurityPolicy)
	if !ok || policy == nil || policy.Namespace == "" {
		return nil
	}

	values := make(map[string]struct{})
	for _, name := range policy.AuthSecretRefs() {
		values[namespacedName(policy.Namespace, name)] = struct{}{}
	}
	if len(values) == 0 {
		return nil
	}
	out := make([]string, 0, len(values))
	for value := range values {
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

func listSecurityPoliciesForSecret(
	ctx context.Context,
	reader client.Reader,
	key client.ObjectKey,
) ([]securitypolicy.SecurityPolicy, error) {
	if key.Name == "" {
		return nil, nil
	}

	indexValue := namespacedName(key.Namespace, key.Name)
	var list securitypolicy.SecurityPolicyList
	err := reader.List(ctx, &list, client.MatchingFields{statusSecurityPolicySecretRefIndex: indexValue})
	if err == nil {
		return list.Items, nil
	}
	if !isMissingFieldIndexError(err) && !isOptionalPolicyIndexUnavailable(err) {
		return nil, err
	}

	list = securitypolicy.SecurityPolicyList{}
	if err := reader.List(ctx, &list, client.InNamespace(key.Namespace)); err != nil {
		if isOptionalPolicyIndexUnavailable(err) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]securitypolicy.SecurityPolicy, 0, len(list.Items))
	for i := range list.Items {
		for _, name := range list.Items[i].AuthSecretRefs() {
			if name == key.Name {
				out = append(out, list.Items[i])
				break
			}
		}
	}
	return out, nil
}

func securityPolicyStatusRequestsForSecret(
	ctx context.Context,
	reader client.Reader,
	object client.Object,
) []reconcile.Request {
	secret, ok := object.(*corev1.Secret)
	if !ok || secret == nil {
		return nil
	}

	policies, err := listSecurityPoliciesForSecret(ctx, reader, client.ObjectKeyFromObject(secret))
	if err != nil {
		return nil
	}
	keys := make(map[client.ObjectKey]struct{}, len(policies))
	for i := range policies {
		keys[client.ObjectKeyFromObject(&policies[i])] = struct{}{}
	}
	return reconcileRequestsForKeys(keys)
}
