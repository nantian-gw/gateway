package status

import (
	"context"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apiequality "k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
	gatewayv1alpha2 "sigs.k8s.io/gateway-api/apis/v1alpha2"
	mcsv1alpha1 "sigs.k8s.io/mcs-api/pkg/apis/v1alpha1"

	"github.com/nantian-gw/gateway/internal/constants"
	"github.com/nantian-gw/gateway/internal/extfilter"
	"github.com/nantian-gw/gateway/internal/gatewayapi"
	aiservice "github.com/nantian-gw/gateway/internal/gatewayexp/aiservice"
	routepolicy "github.com/nantian-gw/gateway/internal/gatewayexp/routepolicy"
	securitypolicy "github.com/nantian-gw/gateway/internal/gatewayexp/securitypolicy"
	tokenpolicy "github.com/nantian-gw/gateway/internal/gatewayexp/tokenpolicy"
	wasmplugin "github.com/nantian-gw/gateway/internal/gatewayexp/wasmplugin"
	"github.com/nantian-gw/gateway/internal/translator/backends"
)

func (r *Reconciler) ReconcileHTTPRouteObject(ctx context.Context, key client.ObjectKey) error {
	var current gatewayv1.HTTPRoute
	if err := r.reader.Get(ctx, key, &current); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}

	return r.reconcileRouteObject(ctx, key, httpRouteInput(current), r.reconcileHTTPRouteStatus)
}

func (r *Reconciler) ReconcileGRPCRouteObject(ctx context.Context, key client.ObjectKey) error {
	var current gatewayv1.GRPCRoute
	if err := r.reader.Get(ctx, key, &current); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}

	return r.reconcileRouteObject(ctx, key, grpcRouteInput(current), r.reconcileGRPCRouteStatus)
}

func (r *Reconciler) ReconcileTCPRouteObject(ctx context.Context, key client.ObjectKey) error {
	var current gatewayv1alpha2.TCPRoute
	if err := r.reader.Get(ctx, key, &current); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}

	return r.reconcileRouteObject(ctx, key, tcpRouteInput(current), r.reconcileTCPRouteStatus)
}

func (r *Reconciler) ReconcileUDPRouteObject(ctx context.Context, key client.ObjectKey) error {
	var current gatewayv1alpha2.UDPRoute
	if err := r.reader.Get(ctx, key, &current); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}

	return r.reconcileRouteObject(ctx, key, udpRouteInput(current), r.reconcileUDPRouteStatus)
}

func (r *Reconciler) ReconcileTLSRouteObject(ctx context.Context, key client.ObjectKey) error {
	var current gatewayv1alpha2.TLSRoute
	if err := r.reader.Get(ctx, key, &current); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}

	return r.reconcileRouteObject(ctx, key, tlsRouteInput(current), r.reconcileTLSRouteStatus)
}

func (r *Reconciler) reconcileRouteObject(
	ctx context.Context,
	key client.ObjectKey,
	route routeInput,
	updateStatus routeStatusUpdater,
) error {
	state, err := r.loadRouteObjectState(ctx, route)
	if err != nil {
		return err
	}

	if err := r.reconcileRouteListenerSetParentObjects(ctx, state); err != nil {
		return err
	}
	return updateStatus(ctx, key, evaluateRoute(state, route))
}

func (r *Reconciler) reconcileRouteListenerSetParentObjects(ctx context.Context, state *clusterState) error {
	if len(state.listenerSets) == 0 {
		return nil
	}

	seedsByGateway := make(map[client.ObjectKey][]gatewayv1.ListenerSet)
	for _, listenerSet := range state.listenerSets {
		if string(listenerSet.Spec.ParentRef.Name) == "" {
			continue
		}
		key := client.ObjectKey{
			Namespace: listenerSetParentGatewayNamespace(listenerSet),
			Name:      string(listenerSet.Spec.ParentRef.Name),
		}
		seedsByGateway[key] = append(seedsByGateway[key], listenerSet)
	}

	for key, seeds := range seedsByGateway {
		if err := r.reconcileGatewayObject(ctx, key, seeds); err != nil {
			return err
		}
	}
	return nil
}

func (r *Reconciler) loadRouteObjectState(ctx context.Context, route routeInput) (*clusterState, error) {
	state := r.newClusterState()

	if err := r.loadRouteParentGateways(ctx, state, route); err != nil {
		return nil, err
	}
	if err := r.loadGatewayClassesForLoadedGateways(ctx, state); err != nil {
		return nil, err
	}
	if err := r.loadRouteServices(ctx, state, route); err != nil {
		return nil, err
	}
	if err := r.loadRouteServiceImports(ctx, state, route); err != nil {
		return nil, err
	}
	if err := r.loadNamespace(ctx, state, route.namespace); err != nil {
		return nil, err
	}
	if err := r.loadRouteExtensionConfigMaps(ctx, state, route); err != nil {
		return nil, err
	}
	if err := r.loadRouteReferenceGrants(ctx, state, route); err != nil {
		return nil, err
	}

	state.index()
	return state, nil
}

func (r *Reconciler) loadRouteParentGateways(
	ctx context.Context,
	state *clusterState,
	route routeInput,
) error {
	keys := make(map[string]client.ObjectKey)
	listenerSetKeys := make(map[string]client.ObjectKey)
	for _, parentRef := range route.parentRefs {
		if isServiceParentRef(parentRef) {
			continue
		}

		if isListenerSetParentRef(parentRef) {
			if !r.experimentalGatewayEnabled() {
				continue
			}
			key := client.ObjectKey{
				Namespace: namespaceOrDefault(parentRef.Namespace, route.namespace),
				Name:      string(parentRef.Name),
			}
			listenerSetKeys[namespacedName(key.Namespace, key.Name)] = key
			continue
		}

		key := client.ObjectKey{
			Namespace: namespaceOrDefault(parentRef.Namespace, route.namespace),
			Name:      string(parentRef.Name),
		}
		keys[namespacedName(key.Namespace, key.Name)] = key
	}

	for _, key := range listenerSetKeys {
		var listenerSet gatewayv1.ListenerSet
		found, err := r.getOptional(ctx, key, &listenerSet)
		if err != nil {
			return err
		}
		if !found {
			continue
		}

		state.listenerSets = append(state.listenerSets, listenerSet)
		parentKey := client.ObjectKey{
			Namespace: listenerSetParentGatewayNamespace(listenerSet),
			Name:      string(listenerSet.Spec.ParentRef.Name),
		}
		keys[namespacedName(parentKey.Namespace, parentKey.Name)] = parentKey
	}

	for _, key := range keys {
		var gateway gatewayv1.Gateway
		found, err := r.getOptional(ctx, key, &gateway)
		if err != nil {
			return err
		}
		if found {
			state.gateways = append(state.gateways, gateway)
		}
	}

	if gatewayapi.UsesDefaultGateways(route.defaultGatewayScope) {
		if err := r.loadRouteDefaultGateways(ctx, state, route.defaultGatewayScope); err != nil {
			return err
		}
	}

	return nil
}

func (r *Reconciler) loadRouteDefaultGateways(
	ctx context.Context,
	state *clusterState,
	scope gatewayv1.GatewayDefaultScope,
) error {
	var classes gatewayv1.GatewayClassList
	if err := r.reader.List(ctx, &classes); err != nil {
		return err
	}

	managedClasses := make(map[string]struct{}, len(classes.Items))
	for _, gatewayClass := range classes.Items {
		if string(gatewayClass.Spec.ControllerName) != r.controllerName {
			continue
		}
		state.gatewayClasses = append(state.gatewayClasses, gatewayClass)
		managedClasses[gatewayClass.Name] = struct{}{}
	}
	if len(managedClasses) == 0 {
		return nil
	}

	seen := make(map[string]struct{}, len(state.gateways))
	for _, gateway := range state.gateways {
		seen[namespacedName(gateway.Namespace, gateway.Name)] = struct{}{}
	}

	var gateways gatewayv1.GatewayList
	if err := r.reader.List(ctx, &gateways); err != nil {
		return err
	}
	for _, gateway := range gateways.Items {
		if _, ok := managedClasses[string(gateway.Spec.GatewayClassName)]; !ok {
			continue
		}
		if !gatewayapi.GatewayMatchesDefaultScope(gateway, scope) {
			continue
		}
		key := namespacedName(gateway.Namespace, gateway.Name)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		state.gateways = append(state.gateways, gateway)
	}

	return nil
}

func (r *Reconciler) loadRouteServices(
	ctx context.Context,
	state *clusterState,
	route routeInput,
) error {
	keys := make(map[string]client.ObjectKey)

	for _, parentRef := range route.parentRefs {
		if !isServiceParentRef(parentRef) {
			continue
		}

		key := client.ObjectKey{
			Namespace: namespaceOrDefault(parentRef.Namespace, route.namespace),
			Name:      string(parentRef.Name),
		}
		keys[namespacedName(key.Namespace, key.Name)] = key
	}

	for _, backend := range route.backends {
		targetKind, ok := backendKindForStatus(backend.Group, backend.Kind)
		if !ok || targetKind != constants.KubeService {
			continue
		}

		key := client.ObjectKey{Namespace: backend.Namespace, Name: backend.Name}
		keys[namespacedName(key.Namespace, key.Name)] = key
	}

	for _, key := range keys {
		var service corev1.Service
		found, err := r.getOptional(ctx, key, &service)
		if err != nil {
			return err
		}
		if found {
			state.services = append(state.services, service)
		}
	}

	return nil
}

func (r *Reconciler) loadRouteServiceImports(
	ctx context.Context,
	state *clusterState,
	route routeInput,
) error {
	keys := make(map[string]client.ObjectKey)
	for _, backend := range route.backends {
		targetKind, ok := backendKindForStatus(backend.Group, backend.Kind)
		if !ok || targetKind != constants.KubeServiceImport {
			continue
		}

		key := client.ObjectKey{Namespace: backend.Namespace, Name: backend.Name}
		keys[namespacedName(key.Namespace, key.Name)] = key
	}

	for _, key := range keys {
		var serviceImport mcsv1alpha1.ServiceImport
		found, err := r.getOptional(ctx, key, &serviceImport)
		if err != nil {
			return err
		}
		if found {
			state.serviceImports = append(state.serviceImports, serviceImport)
		}
	}

	return nil
}

func (r *Reconciler) loadRouteNamespaces(ctx context.Context, state *clusterState) error {
	namespaces := make(map[string]struct{})
	for _, route := range state.httpRoutes {
		namespaces[route.Namespace] = struct{}{}
	}
	for _, route := range state.grpcRoutes {
		namespaces[route.Namespace] = struct{}{}
	}
	for _, route := range state.tcpRoutes {
		namespaces[route.Namespace] = struct{}{}
	}
	for _, route := range state.udpRoutes {
		namespaces[route.Namespace] = struct{}{}
	}
	for _, route := range state.tlsRoutes {
		namespaces[route.Namespace] = struct{}{}
	}

	for name := range namespaces {
		if err := r.loadNamespace(ctx, state, name); err != nil {
			return err
		}
	}

	return nil
}

func (r *Reconciler) loadRouteExtensionConfigMaps(
	ctx context.Context,
	state *clusterState,
	route routeInput,
) error {
	keys := make(map[string]client.ObjectKey)
	for _, ref := range route.extensionRefs {
		if ref.Group != "" || ref.Kind != extfilter.ConfigMapKind || strings.TrimSpace(ref.Name) == "" {
			continue
		}

		key := client.ObjectKey{Namespace: ref.Namespace, Name: ref.Name}
		keys[namespacedName(key.Namespace, key.Name)] = key
	}

	for _, key := range keys {
		var configMap corev1.ConfigMap
		found, err := r.getOptional(ctx, key, &configMap)
		if err != nil {
			return err
		}
		if found {
			state.configMaps = append(state.configMaps, configMap)
		}
	}

	return nil
}

func (r *Reconciler) reconcileBackendLBPolicyObject(ctx context.Context) error {
	return r.Reconcile(ctx)
}

func (r *Reconciler) reconcileBackendTLSPolicyObject(ctx context.Context) error {
	return r.Reconcile(ctx)
}

func (r *Reconciler) reconcileAIServiceObject(ctx context.Context, key client.ObjectKey) error {
	var obj aiservice.AIService
	if err := r.reader.Get(ctx, key, &obj); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}

	desired := obj.DeepCopy()
	desired.Status.Conditions = []metav1.Condition{
		{
			Type:               constants.StrAccepted,
			Status:             metav1.ConditionTrue,
			Reason:             constants.StrAccepted,
			Message:            "AIService is accepted by nantian-gw",
			ObservedGeneration: obj.Generation,
			LastTransitionTime: metav1.Now(),
		},
	}

	if apiequality.Semantic.DeepEqual(obj.Status, desired.Status) {
		return nil
	}
	return r.client.Status().Patch(ctx, desired, client.MergeFrom(&obj))
}

func (r *Reconciler) reconcileTokenPolicyObject(ctx context.Context, key client.ObjectKey) error {
	var obj tokenpolicy.TokenPolicy
	if err := r.reader.Get(ctx, key, &obj); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}

	desired := obj.DeepCopy()
	desired.Status.Conditions = []metav1.Condition{
		{
			Type:               constants.StrAccepted,
			Status:             metav1.ConditionTrue,
			Reason:             constants.StrAccepted,
			Message:            "TokenPolicy is accepted by nantian-gw",
			ObservedGeneration: obj.Generation,
			LastTransitionTime: metav1.Now(),
		},
	}

	if apiequality.Semantic.DeepEqual(obj.Status, desired.Status) {
		return nil
	}
	return r.client.Status().Patch(ctx, desired, client.MergeFrom(&obj))
}

func (r *Reconciler) reconcileWasmPluginObject(ctx context.Context, key client.ObjectKey) error {
	var obj wasmplugin.WasmPlugin
	if err := r.reader.Get(ctx, key, &obj); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}

	desired := obj.DeepCopy()
	desired.Status.Conditions = []metav1.Condition{
		{
			Type:               constants.StrAccepted,
			Status:             metav1.ConditionTrue,
			Reason:             constants.StrAccepted,
			Message:            "WasmPlugin is accepted by nantian-gw",
			ObservedGeneration: obj.Generation,
			LastTransitionTime: metav1.Now(),
		},
		{
			Type:               constants.StrProgrammed,
			Status:             metav1.ConditionTrue,
			Reason:             constants.StrProgrammed,
			Message:            "WasmPlugin has been programmed into the data plane",
			ObservedGeneration: obj.Generation,
			LastTransitionTime: metav1.Now(),
		},
	}

	if apiequality.Semantic.DeepEqual(obj.Status, desired.Status) {
		return nil
	}
	return r.client.Status().Patch(ctx, desired, client.MergeFrom(&obj))
}

func (r *Reconciler) reconcileRoutePolicyObject(ctx context.Context, key client.ObjectKey) error {
	var obj routepolicy.RoutePolicy
	if err := r.reader.Get(ctx, key, &obj); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}

	desired := obj.DeepCopy()
	desired.Status.Conditions = []metav1.Condition{
		{
			Type:               constants.StrAccepted,
			Status:             metav1.ConditionTrue,
			Reason:             constants.StrAccepted,
			Message:            "RoutePolicy is accepted by nantian-gw",
			ObservedGeneration: obj.Generation,
			LastTransitionTime: metav1.Now(),
		},
	}

	if apiequality.Semantic.DeepEqual(obj.Status, desired.Status) {
		return nil
	}
	return r.client.Status().Patch(ctx, desired, client.MergeFrom(&obj))
}

func (r *Reconciler) reconcileSecurityPolicyObject(ctx context.Context, key client.ObjectKey) error {
	var obj securitypolicy.SecurityPolicy
	if err := r.reader.Get(ctx, key, &obj); err != nil {
		if apierrors.IsNotFound(err) {
			return nil
		}
		return err
	}

	desired := obj.DeepCopy()
	condition := metav1.Condition{
		Type:               constants.StrAccepted,
		Status:             metav1.ConditionTrue,
		Reason:             constants.StrAccepted,
		Message:            "SecurityPolicy is accepted by nantian-gw",
		ObservedGeneration: obj.Generation,
		LastTransitionTime: metav1.Now(),
	}
	if reason, message := r.securityPolicySecretIssue(ctx, &obj); reason != "" {
		condition.Status = metav1.ConditionFalse
		condition.Reason = reason
		condition.Message = message
	}
	desired.Status.Conditions = []metav1.Condition{condition}

	if apiequality.Semantic.DeepEqual(obj.Status, desired.Status) {
		return nil
	}
	if condition.Status == metav1.ConditionFalse {
		r.recorder.Eventf(&obj, corev1.EventTypeWarning, condition.Reason, "%s", condition.Message)
	}
	return r.client.Status().Patch(ctx, desired, client.MergeFrom(&obj))
}

type securityPolicySecretRef struct {
	field      string
	secretName string
	key        string
}

func (r *Reconciler) securityPolicySecretIssue(
	ctx context.Context,
	obj *securitypolicy.SecurityPolicy,
) (string, string) {
	if obj.Spec.AuthN == nil {
		return "", ""
	}

	var refs []securityPolicySecretRef
	if obj.Spec.AuthN.BasicAuth != nil && obj.Spec.AuthN.BasicAuth.HtpasswdRef != "" {
		refs = append(refs, securityPolicySecretRef{
			field:      "authn.basicAuth.htpasswdRef",
			secretName: obj.Spec.AuthN.BasicAuth.HtpasswdRef,
			key:        backends.SecretKeyHtpasswd,
		})
	}
	if obj.Spec.AuthN.OIDC != nil {
		if obj.Spec.AuthN.OIDC.ClientSecretRef != "" {
			refs = append(refs, securityPolicySecretRef{
				field:      "authn.oidc.clientSecretRef",
				secretName: obj.Spec.AuthN.OIDC.ClientSecretRef,
				key:        backends.SecretKeyClientSecret,
			})
		}
		if obj.Spec.AuthN.OIDC.SessionSigningKeyRef != "" {
			refs = append(refs, securityPolicySecretRef{
				field:      "authn.oidc.sessionSigningKeyRef",
				secretName: obj.Spec.AuthN.OIDC.SessionSigningKeyRef,
				key:        backends.SecretKeySessionSigningKey,
			})
		}
	}

	for _, ref := range refs {
		var secret corev1.Secret
		key := client.ObjectKey{Namespace: obj.Namespace, Name: ref.secretName}
		if err := r.reader.Get(ctx, key, &secret); err != nil {
			if apierrors.IsNotFound(err) {
				return "SecretNotFound", fmt.Sprintf(
					"referenced Secret %q for %s was not found",
					ref.secretName,
					ref.field,
				)
			}
			return "SecretUnreadable", fmt.Sprintf(
				"referenced Secret %q for %s could not be read: %v",
				ref.secretName,
				ref.field,
				err,
			)
		}
		if strings.TrimSpace(string(secret.Data[ref.key])) == "" {
			return "SecretKeyMissing", fmt.Sprintf(
				"referenced Secret %q for %s does not contain a non-empty %q key",
				ref.secretName,
				ref.field,
				ref.key,
			)
		}
	}
	return "", ""
}
