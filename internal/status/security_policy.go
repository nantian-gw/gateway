package status

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/nantian-gw/gateway/internal/constants"
	securitypolicy "github.com/nantian-gw/gateway/internal/gatewayexp/securitypolicy"
)

func (r *Reconciler) evaluateSecurityPolicyAcceptance(
	ctx context.Context,
	obj *securitypolicy.SecurityPolicy,
) (metav1.ConditionStatus, string, string, error) {
	if verr := securitypolicy.ValidateSecurityPolicySpec(obj.Spec); verr != nil {
		return metav1.ConditionFalse, verr.Reason, verr.Message, nil
	}
	verr, err := r.validateSecurityPolicyTargets(ctx, obj)
	if err != nil {
		return "", "", "", err
	}
	if verr != nil {
		return metav1.ConditionFalse, verr.Reason, verr.Message, nil
	}
	return metav1.ConditionTrue, constants.StrAccepted, "SecurityPolicy is accepted by nantian-gw", nil
}

func (r *Reconciler) validateSecurityPolicyTargets(
	ctx context.Context,
	obj *securitypolicy.SecurityPolicy,
) (*securitypolicy.ValidationError, error) {
	for _, ref := range obj.Spec.TargetRefs {
		group := string(ref.Group)
		kind := string(ref.Kind)
		name := string(ref.Name)
		var target client.Object
		switch {
		case group == securitypolicy.TargetGroupGateway && kind == securitypolicy.TargetKindGateway:
			target = &gatewayv1.Gateway{}
		case group == securitypolicy.TargetGroupGateway && kind == securitypolicy.TargetKindHTTPRoute:
			target = &gatewayv1.HTTPRoute{}
		case group == securitypolicy.TargetGroupGateway && kind == securitypolicy.TargetKindGRPCRoute:
			target = &gatewayv1.GRPCRoute{}
		case group == "" && kind == securitypolicy.TargetKindService:
			target = &corev1.Service{}
		default:
			return &securitypolicy.ValidationError{
				Reason: securitypolicy.ReasonUnsupportedTarget,
				Message: fmt.Sprintf(
					"targetRef (group %q, kind %q) is not supported; supported targets are gateway.networking.k8s.io/{Gateway,HTTPRoute,GRPCRoute} and /Service",
					group, kind,
				),
			}, nil
		}

		key := client.ObjectKey{Namespace: obj.Namespace, Name: name}
		if err := r.reader.Get(ctx, key, target); err != nil {
			if apierrors.IsNotFound(err) {
				return &securitypolicy.ValidationError{
					Reason: securitypolicy.ReasonTargetNotFound,
					Message: fmt.Sprintf(
						"targetRef group %q kind %q name %q was not found in namespace %q",
						group, kind, name, obj.Namespace,
					),
				}, nil
			}
			return nil, err
		}
	}
	return nil, nil
}

func securityPolicyTargetWatchRequests(reader client.Reader) handler.MapFunc {
	return func(ctx context.Context, object client.Object) []reconcile.Request {
		group, kind, ok := securityPolicyTargetWatchObject(object)
		if !ok {
			return nil
		}
		namespace := object.GetNamespace()
		name := object.GetName()
		if namespace == "" || name == "" {
			return nil
		}

		var list securitypolicy.SecurityPolicyList
		if err := reader.List(ctx, &list, client.InNamespace(namespace)); err != nil {
			return nil
		}
		requests := make([]reconcile.Request, 0, len(list.Items))
		for i := range list.Items {
			policy := &list.Items[i]
			for _, ref := range policy.Spec.TargetRefs {
				if string(ref.Group) == group && string(ref.Kind) == kind && string(ref.Name) == name {
					requests = append(requests, reconcile.Request{
						NamespacedName: client.ObjectKeyFromObject(policy),
					})
					break
				}
			}
		}
		return requests
	}
}

func securityPolicyTargetWatchObject(object client.Object) (string, string, bool) {
	switch object.(type) {
	case *gatewayv1.Gateway:
		return securitypolicy.TargetGroupGateway, securitypolicy.TargetKindGateway, true
	case *gatewayv1.HTTPRoute:
		return securitypolicy.TargetGroupGateway, securitypolicy.TargetKindHTTPRoute, true
	case *gatewayv1.GRPCRoute:
		return securitypolicy.TargetGroupGateway, securitypolicy.TargetKindGRPCRoute, true
	case *corev1.Service:
		return "", securitypolicy.TargetKindService, true
	default:
		return "", "", false
	}
}

func securityPolicyTargetExistencePredicate() predicate.Predicate {
	return predicate.Funcs{
		CreateFunc: func(event.CreateEvent) bool { return true },
		UpdateFunc: func(event.UpdateEvent) bool { return false },
		DeleteFunc: func(event.DeleteEvent) bool { return true },
		GenericFunc: func(event.GenericEvent) bool {
			return false
		},
	}
}
