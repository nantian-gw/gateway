package policies

import (
	"sort"

	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/nantian-gw/gateway/internal/constants"
	"github.com/nantian-gw/gateway/internal/gatewayexp/securitypolicy"
	"github.com/nantian-gw/gateway/internal/ir"
)

// TranslateSecurityPolicy translates a single SecurityPolicy CRD to IR SecurityPolicyConfig.
func TranslateSecurityPolicy(policy securitypolicy.SecurityPolicy) ir.SecurityPolicyConfig {
	out := ir.SecurityPolicyConfig{}
	if policy.Spec.AuthN != nil {
		out.AuthN = translateAuthN(policy.Spec.AuthN)
	}
	if policy.Spec.AuthZ != nil {
		out.AuthZ = translateAuthZ(policy.Spec.AuthZ)
	}
	if policy.Spec.CORS != nil {
		out.CORS = translateCORS(policy.Spec.CORS)
	}
	if len(policy.Spec.RateLimit) > 0 {
		out.RateLimit = make([]ir.RateLimitRule, len(policy.Spec.RateLimit))
		for i, r := range policy.Spec.RateLimit {
			out.RateLimit[i] = ir.RateLimitRule{
				Scope:             r.Scope,
				RequestsPerSecond: r.RequestsPerSecond,
				Burst:             r.Burst,
				KeyType:           r.KeyType,
				KeyHeaderName:     r.KeyHeaderName,
				OnLimit:           r.OnLimit,
			}
		}
	}
	if policy.Spec.IP != nil {
		out.IP = &ir.SecurityIPConfig{
			AllowCIDRs: policy.Spec.IP.AllowCIDRs,
			DenyCIDRs:  policy.Spec.IP.DenyCIDRs,
		}
	}
	return out
}

func translateAuthN(in *securitypolicy.SecurityAuthNConfig) *ir.SecurityAuthNConfig {
	if in == nil {
		return nil
	}
	out := &ir.SecurityAuthNConfig{}
	if in.JWT != nil {
		j := &ir.JwtAuthConfig{}
		if len(in.JWT.Issuers) > 0 {
			iss := in.JWT.Issuers[0]
			j.Issuer = iss.Issuer
			j.JwksURL = iss.JwksURL
			if iss.Audience != "" {
				j.Audience = iss.Audience
			}
			j.HeaderName = iss.HeaderName
			j.TokenPrefix = iss.TokenPrefix
			j.CacheTTLSecs = iss.CacheTTLSecs
			if len(iss.ClaimsToHeaders) > 0 {
				j.ClaimsToHeader = make([]ir.ClaimToHeader, 0, len(iss.ClaimsToHeaders))
				claims := make([]string, 0, len(iss.ClaimsToHeaders))
				for claim := range iss.ClaimsToHeaders {
					claims = append(claims, claim)
				}
				sort.Strings(claims)
				for _, claim := range claims {
					j.ClaimsToHeader = append(j.ClaimsToHeader, ir.ClaimToHeader{
						Claim:  claim,
						Header: iss.ClaimsToHeaders[claim],
					})
				}
			}
		}
		out.JWT = j
	}
	if in.OIDC != nil {
		out.OIDC = &ir.OIDCConfig{
			ProviderAuthorizationURL: in.OIDC.ProviderAuthorizationURL,
			ProviderTokenURL:         in.OIDC.ProviderTokenURL,
			ProviderJwksURL:          in.OIDC.ProviderJwksURL,
			ProviderUserinfoURL:      in.OIDC.ProviderUserinfoURL,
			ClientID:                 in.OIDC.ClientID,
			ClientSecretRef:          in.OIDC.ClientSecretRef,
			CallbackPath:             in.OIDC.CallbackPath,
			Scopes:                   in.OIDC.Scopes,
			RedirectURL:              in.OIDC.RedirectURL,
			SessionSigningKeyRef:     in.OIDC.SessionSigningKeyRef,
			SessionCookieName:        in.OIDC.SessionCookieName,
			SessionTTLSecs:           in.OIDC.SessionTTLSecs,
		}
	}
	if in.BasicAuth != nil {
		out.BasicAuth = &ir.BasicAuthConfig{
			HtpasswdRef: in.BasicAuth.HtpasswdRef,
			Bcrypt:      in.BasicAuth.Bcrypt,
			Realm:       in.BasicAuth.Realm,
		}
	}
	return out
}

func translateAuthZ(in *securitypolicy.SecurityAuthZConfig) *ir.SecurityAuthZConfig {
	if in == nil || in.External == nil {
		return nil
	}
	e := in.External
	ext := &ir.ExternalAuthConfig{
		Protocol:           e.Protocol,
		ForwardBodyMaxSize: e.ForwardBodyMaxSize,
	}
	if e.BackendRef != nil {
		ext.BackendRef = &ir.BackendRef{
			Namespace: e.BackendRef.Namespace,
			Name:      e.BackendRef.Name,
			Port:      e.BackendRef.Port,
		}
	}
	if e.HTTP != nil {
		ext.HTTP = &ir.ExternalHTTPAuth{
			PathPrefix:   e.HTTP.PathPrefix,
			HeadersToAdd: e.HTTP.HeadersToAdd,
		}
	}
	if e.GRPC != nil {
		ext.GRPC = &ir.ExternalGRPCAuth{
			GRPCService: e.GRPC.GRPCService,
		}
	}
	return &ir.SecurityAuthZConfig{External: ext}
}

func translateCORS(in *securitypolicy.SecurityCORSConfig) *ir.SecurityCORSConfig {
	if in == nil {
		return nil
	}
	return &ir.SecurityCORSConfig{
		AllowOrigins:     in.AllowOrigins,
		AllowMethods:     in.AllowMethods,
		AllowHeaders:     in.AllowHeaders,
		ExposeHeaders:    in.ExposeHeaders,
		AllowCredentials: in.AllowCredentials,
		MaxAge:           in.MaxAge,
	}
}

// TranslateSecurityPolicies translates a batch of SecurityPolicy CRDs to IR configs.
// Keys are namespaced as "<namespace>/<name>" using the policy's namespace because
// SecurityPolicy targetRefs are local references. When multiple policies target the
// same object, the oldest policy wins (CreationTimestamp, then namespace/name).
func TranslateSecurityPolicies(policies []securitypolicy.SecurityPolicy) (listenerPolicies, routePolicies, backendPolicies map[string]ir.SecurityPolicyConfig) {
	listenerPolicies = make(map[string]ir.SecurityPolicyConfig)
	routePolicies = make(map[string]ir.SecurityPolicyConfig)
	backendPolicies = make(map[string]ir.SecurityPolicyConfig)
	for _, p := range sortSecurityPolicies(policies) {
		if securitypolicy.ValidateSecurityPolicySpec(p.Spec) != nil {
			continue
		}
		cfg := TranslateSecurityPolicy(p)
		for _, ref := range p.Spec.TargetRefs {
			key := securityPolicyTargetKey(p.Namespace, string(ref.Name))
			switch {
			case isGatewayTargetRef(ref):
				if _, exists := listenerPolicies[key]; !exists {
					listenerPolicies[key] = cfg
				}
			case isHTTPRouteTargetRef(ref) || isGRPCRouteTargetRef(ref):
				if _, exists := routePolicies[key]; !exists {
					routePolicies[key] = cfg
				}
			case isServiceTargetRef(ref):
				if _, exists := backendPolicies[key]; !exists {
					backendPolicies[key] = cfg
				}
			}
		}
	}
	return
}

// ApplySecurityPolicies attaches translated SecurityPolicy configs to snapshot resources.
// Listener, HTTPRoute, GRPCRoute, and BackendCluster scopes are attached independently.
// TargetRefs are local to the policy namespace; conflicting policies for the same object
// resolve to the oldest policy first, then by namespace/name for determinism.
func ApplySecurityPolicies(snapshot *ir.Snapshot, policies []securitypolicy.SecurityPolicy) {
	if snapshot == nil {
		return
	}
	for i := range snapshot.Listeners {
		snapshot.Listeners[i].SecurityPolicy = nil
	}
	for i := range snapshot.HTTPRoutes {
		snapshot.HTTPRoutes[i].SecurityPolicy = nil
	}
	for i := range snapshot.GRPCRoutes {
		snapshot.GRPCRoutes[i].SecurityPolicy = nil
	}
	for i := range snapshot.StreamRoutes {
		snapshot.StreamRoutes[i].SecurityPolicy = nil
	}
	for i := range snapshot.Backends {
		snapshot.Backends[i].SecurityPolicy = nil
	}

	resolved := resolveSecurityPolicies(policies)
	for i := range snapshot.Listeners {
		listener := &snapshot.Listeners[i]
		if listener.Metadata == nil {
			continue
		}
		namespace := listener.Metadata[constants.KubeNamespace]
		gatewayName := listener.Metadata["gateway"]
		if namespace == "" || gatewayName == "" {
			continue
		}
		if cfg, ok := resolved.listeners[securityPolicyTargetKey(namespace, gatewayName)]; ok {
			cfgCopy := cfg
			listener.SecurityPolicy = &cfgCopy
		}
	}
	for i := range snapshot.HTTPRoutes {
		route := &snapshot.HTTPRoutes[i]
		if cfg, ok := resolved.httpRoutes[securityPolicyTargetKey(route.Namespace, route.Name)]; ok {
			cfgCopy := cfg
			route.SecurityPolicy = &cfgCopy
		}
	}
	for i := range snapshot.GRPCRoutes {
		route := &snapshot.GRPCRoutes[i]
		if cfg, ok := resolved.grpcRoutes[securityPolicyTargetKey(route.Namespace, route.Name)]; ok {
			cfgCopy := cfg
			route.SecurityPolicy = &cfgCopy
		}
	}
	for i := range snapshot.Backends {
		backend := &snapshot.Backends[i]
		key := backendSecurityPolicyTargetKey(*backend)
		if cfg, ok := resolved.backends[key]; ok {
			cfgCopy := cfg
			backend.SecurityPolicy = &cfgCopy
		}
	}
}

// ApplySecurityPoliciesToBackends attaches SecurityPolicy configs to a backend slice.
func ApplySecurityPoliciesToBackends(backends []ir.BackendCluster, policies []securitypolicy.SecurityPolicy) {
	if len(backends) == 0 {
		return
	}
	resolved := resolveSecurityPolicies(policies)
	for i := range backends {
		backends[i].SecurityPolicy = nil
		if cfg, ok := resolved.backends[backendSecurityPolicyTargetKey(backends[i])]; ok {
			cfgCopy := cfg
			backends[i].SecurityPolicy = &cfgCopy
		}
	}
}

func backendSecurityPolicyTargetKey(backend ir.BackendCluster) string {
	serviceName := backend.Name
	if name := backend.Metadata["service"]; name != "" {
		serviceName = name
	}
	return securityPolicyTargetKey(backend.Namespace, serviceName)
}

type resolvedSecurityPolicyConfigs struct {
	listeners  map[string]ir.SecurityPolicyConfig
	httpRoutes map[string]ir.SecurityPolicyConfig
	grpcRoutes map[string]ir.SecurityPolicyConfig
	backends   map[string]ir.SecurityPolicyConfig
}

func resolveSecurityPolicies(policies []securitypolicy.SecurityPolicy) resolvedSecurityPolicyConfigs {
	resolved := resolvedSecurityPolicyConfigs{
		listeners:  make(map[string]ir.SecurityPolicyConfig),
		httpRoutes: make(map[string]ir.SecurityPolicyConfig),
		grpcRoutes: make(map[string]ir.SecurityPolicyConfig),
		backends:   make(map[string]ir.SecurityPolicyConfig),
	}
	for _, policy := range sortSecurityPolicies(policies) {
		if securitypolicy.ValidateSecurityPolicySpec(policy.Spec) != nil {
			continue
		}
		cfg := TranslateSecurityPolicy(policy)
		for _, ref := range policy.Spec.TargetRefs {
			key := securityPolicyTargetKey(policy.Namespace, string(ref.Name))
			switch {
			case isGatewayTargetRef(ref):
				if _, exists := resolved.listeners[key]; !exists {
					resolved.listeners[key] = cfg
				}
			case isHTTPRouteTargetRef(ref):
				if _, exists := resolved.httpRoutes[key]; !exists {
					resolved.httpRoutes[key] = cfg
				}
			case isGRPCRouteTargetRef(ref):
				if _, exists := resolved.grpcRoutes[key]; !exists {
					resolved.grpcRoutes[key] = cfg
				}
			case isServiceTargetRef(ref):
				if _, exists := resolved.backends[key]; !exists {
					resolved.backends[key] = cfg
				}
			}
		}
	}
	return resolved
}

func sortSecurityPolicies(policies []securitypolicy.SecurityPolicy) []securitypolicy.SecurityPolicy {
	sorted := append([]securitypolicy.SecurityPolicy(nil), policies...)
	sort.SliceStable(sorted, func(i, j int) bool {
		ti := sorted[i].CreationTimestamp.Time
		tj := sorted[j].CreationTimestamp.Time
		if !ti.Equal(tj) {
			return ti.Before(tj)
		}
		if sorted[i].Namespace != sorted[j].Namespace {
			return sorted[i].Namespace < sorted[j].Namespace
		}
		return sorted[i].Name < sorted[j].Name
	})
	return sorted
}

func securityPolicyTargetKey(namespace, name string) string {
	return namespace + "/" + name
}

func isGatewayTargetRef(ref gatewayv1.LocalPolicyTargetReference) bool {
	return string(ref.Group) == "gateway.networking.k8s.io" && string(ref.Kind) == "Gateway"
}

func isHTTPRouteTargetRef(ref gatewayv1.LocalPolicyTargetReference) bool {
	return string(ref.Group) == "gateway.networking.k8s.io" && string(ref.Kind) == "HTTPRoute"
}

func isGRPCRouteTargetRef(ref gatewayv1.LocalPolicyTargetReference) bool {
	return string(ref.Group) == "gateway.networking.k8s.io" && string(ref.Kind) == "GRPCRoute"
}

func isServiceTargetRef(ref gatewayv1.LocalPolicyTargetReference) bool {
	return string(ref.Group) == "" && string(ref.Kind) == "Service"
}
