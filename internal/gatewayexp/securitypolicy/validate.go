package securitypolicy

import (
	"fmt"
	"net"
	"strings"

	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
)

// Supported target groups and kinds for SecurityPolicy targetRefs.
const (
	TargetGroupGateway  = "gateway.networking.k8s.io"
	TargetKindGateway   = "Gateway"
	TargetKindHTTPRoute = "HTTPRoute"
	TargetKindGRPCRoute = "GRPCRoute"
	TargetKindService   = "Service"
)

// Validation reasons written to the SecurityPolicy Accepted condition.
const (
	ReasonInvalidSpec       = "InvalidSpec"
	ReasonInvalidCIDR       = "InvalidCIDR"
	ReasonInvalidRateLimit  = "InvalidRateLimit"
	ReasonInvalidJWT        = "InvalidJWT"
	ReasonUnsupportedTarget = "UnsupportedTarget"
	ReasonTargetNotFound    = "TargetNotFound"
)

// ValidationError describes why a SecurityPolicy was rejected.
type ValidationError struct {
	Reason  string
	Message string
}

func (e *ValidationError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

func validationError(reason string, format string, args ...any) *ValidationError {
	return &ValidationError{Reason: reason, Message: fmt.Sprintf(format, args...)}
}

// IsSupportedTargetRef reports whether ref points at a target kind supported by
// nantian-gw. Supported targets are gateway.networking.k8s.io Gateway, HTTPRoute,
// and GRPCRoute, and the core Service kind.
func IsSupportedTargetRef(ref gatewayv1.LocalPolicyTargetReference) bool {
	return isGatewayTargetRef(ref) || isHTTPRouteTargetRef(ref) ||
		isGRPCRouteTargetRef(ref) || isServiceTargetRef(ref)
}

func isGatewayTargetRef(ref gatewayv1.LocalPolicyTargetReference) bool {
	return string(ref.Group) == TargetGroupGateway && string(ref.Kind) == TargetKindGateway
}

func isHTTPRouteTargetRef(ref gatewayv1.LocalPolicyTargetReference) bool {
	return string(ref.Group) == TargetGroupGateway && string(ref.Kind) == TargetKindHTTPRoute
}

func isGRPCRouteTargetRef(ref gatewayv1.LocalPolicyTargetReference) bool {
	return string(ref.Group) == TargetGroupGateway && string(ref.Kind) == TargetKindGRPCRoute
}

func isServiceTargetRef(ref gatewayv1.LocalPolicyTargetReference) bool {
	return string(ref.Group) == "" && string(ref.Kind) == TargetKindService
}

// ValidateSecurityPolicySpec validates a SecurityPolicy spec without cluster
// access. It returns nil when the spec is structurally valid and has at least
// one supported target reference and one non-empty policy section.
func ValidateSecurityPolicySpec(spec SecurityPolicySpec) *ValidationError {
	if len(spec.TargetRefs) == 0 {
		return validationError(
			ReasonInvalidSpec,
			"spec.targetRefs must contain at least one supported target (Gateway, HTTPRoute, GRPCRoute, or Service)",
		)
	}
	for i, ref := range spec.TargetRefs {
		if !IsSupportedTargetRef(ref) {
			return validationError(
				ReasonUnsupportedTarget,
				"spec.targetRefs[%d] (group %q, kind %q) is not supported; supported targets are gateway.networking.k8s.io/{Gateway,HTTPRoute,GRPCRoute} and /Service",
				i, ref.Group, ref.Kind,
			)
		}
		if strings.TrimSpace(string(ref.Name)) == "" {
			return validationError(ReasonInvalidSpec, "spec.targetRefs[%d].name must not be empty", i)
		}
	}

	if err := validateSecurityAuthN(spec.AuthN); err != nil {
		return err
	}
	if err := validateSecurityAuthZ(spec.AuthZ); err != nil {
		return err
	}
	if err := validateSecurityCORS(spec.CORS); err != nil {
		return err
	}
	if err := validateSecurityRateLimit(spec.RateLimit); err != nil {
		return err
	}
	if err := validateSecurityIP(spec.IP); err != nil {
		return err
	}

	if !hasSecurityPolicySection(spec) {
		return validationError(
			ReasonInvalidSpec,
			"spec must configure at least one of authn, authz, cors, rateLimit, or ip",
		)
	}
	return nil
}

func hasSecurityPolicySection(spec SecurityPolicySpec) bool {
	return spec.AuthN != nil || spec.AuthZ != nil || spec.CORS != nil ||
		len(spec.RateLimit) > 0 || spec.IP != nil
}

func validateSecurityAuthN(in *SecurityAuthNConfig) *ValidationError {
	if in == nil {
		return nil
	}
	if in.JWT == nil && in.OIDC == nil && in.BasicAuth == nil {
		return validationError(
			ReasonInvalidSpec,
			"spec.authn must configure at least one of jwt, oidc, or basicAuth",
		)
	}
	if in.JWT != nil {
		if len(in.JWT.Issuers) == 0 {
			return validationError(ReasonInvalidJWT, "spec.authn.jwt.issuers must contain at least one issuer")
		}
		if len(in.JWT.Issuers) > 1 {
			return validationError(
				ReasonInvalidJWT,
				"spec.authn.jwt supports a single issuer; got %d",
				len(in.JWT.Issuers),
			)
		}
		for i, issuer := range in.JWT.Issuers {
			if strings.TrimSpace(issuer.Issuer) == "" {
				return validationError(ReasonInvalidJWT, "spec.authn.jwt.issuers[%d].issuer must not be empty", i)
			}
			if strings.TrimSpace(issuer.JwksURL) == "" {
				return validationError(ReasonInvalidJWT, "spec.authn.jwt.issuers[%d].jwksUrl must not be empty", i)
			}
		}
	}
	if in.OIDC != nil && isEmptyOIDCConfig(in.OIDC) {
		return validationError(ReasonInvalidSpec, "spec.authn.oidc must not be empty")
	}
	if in.BasicAuth != nil && isEmptyBasicAuthConfig(in.BasicAuth) {
		return validationError(ReasonInvalidSpec, "spec.authn.basicAuth must not be empty")
	}
	return nil
}

func isEmptyOIDCConfig(in *OIDCConfig) bool {
	return strings.TrimSpace(in.ProviderAuthorizationURL) == "" &&
		strings.TrimSpace(in.ProviderTokenURL) == "" &&
		strings.TrimSpace(in.ProviderJwksURL) == "" &&
		strings.TrimSpace(in.ProviderUserinfoURL) == "" &&
		strings.TrimSpace(in.ClientID) == "" &&
		strings.TrimSpace(in.ClientSecretRef) == "" &&
		strings.TrimSpace(in.CallbackPath) == "" &&
		len(in.Scopes) == 0 &&
		strings.TrimSpace(in.RedirectURL) == "" &&
		strings.TrimSpace(in.SessionSigningKeyRef) == "" &&
		strings.TrimSpace(in.SessionCookieName) == "" &&
		in.SessionTTLSecs == 0
}

func isEmptyBasicAuthConfig(in *BasicAuthConfig) bool {
	return strings.TrimSpace(in.HtpasswdRef) == "" && !in.Bcrypt && strings.TrimSpace(in.Realm) == ""
}

func validateSecurityAuthZ(in *SecurityAuthZConfig) *ValidationError {
	if in == nil {
		return nil
	}
	if in.External == nil {
		return validationError(ReasonInvalidSpec, "spec.authz must configure external")
	}
	return nil
}

func validateSecurityCORS(in *SecurityCORSConfig) *ValidationError {
	if in == nil {
		return nil
	}
	if len(in.AllowOrigins) == 0 && len(in.AllowMethods) == 0 &&
		len(in.AllowHeaders) == 0 && len(in.ExposeHeaders) == 0 &&
		!in.AllowCredentials && in.MaxAge == 0 {
		return validationError(ReasonInvalidSpec, "spec.cors must configure at least one option")
	}
	return nil
}

func validateSecurityRateLimit(rules []RateLimitRule) *ValidationError {
	for i, rule := range rules {
		if rule.RequestsPerSecond == 0 {
			return validationError(
				ReasonInvalidRateLimit,
				"spec.rateLimit[%d].requestsPerSecond must be greater than 0",
				i,
			)
		}
		if rule.Scope != "" && !isValidRateLimitScope(rule.Scope) {
			return validationError(
				ReasonInvalidRateLimit,
				"spec.rateLimit[%d].scope %q is not valid; expected global, listener, route, or backend",
				i, rule.Scope,
			)
		}
		if rule.OnLimit != "" && !isValidRateLimitAction(rule.OnLimit) {
			return validationError(
				ReasonInvalidRateLimit,
				"spec.rateLimit[%d].onLimit %q is not valid; expected reject or queue",
				i, rule.OnLimit,
			)
		}
	}
	return nil
}

func isValidRateLimitScope(scope string) bool {
	switch strings.ToLower(scope) {
	case "global", "listener", "route", "backend":
		return true
	default:
		return false
	}
}

func isValidRateLimitAction(action string) bool {
	switch strings.ToLower(action) {
	case "reject", "queue":
		return true
	default:
		return false
	}
}

func validateSecurityIP(in *SecurityIPConfig) *ValidationError {
	if in == nil {
		return nil
	}
	if len(in.AllowCIDRs) == 0 && len(in.DenyCIDRs) == 0 {
		return validationError(ReasonInvalidSpec, "spec.ip must configure allowCIDRs or denyCIDRs")
	}
	for i, cidr := range in.AllowCIDRs {
		if _, _, err := net.ParseCIDR(cidr); err != nil {
			return validationError(
				ReasonInvalidCIDR,
				"spec.ip.allowCIDRs[%d] %q is not a valid CIDR",
				i, cidr,
			)
		}
	}
	for i, cidr := range in.DenyCIDRs {
		if _, _, err := net.ParseCIDR(cidr); err != nil {
			return validationError(
				ReasonInvalidCIDR,
				"spec.ip.denyCIDRs[%d] %q is not a valid CIDR",
				i, cidr,
			)
		}
	}
	return nil
}
