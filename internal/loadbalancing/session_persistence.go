package loadbalancing

import (
	"fmt"

	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
)

// ValidateSessionPersistence validates the SessionPersistence configuration
// of a BackendLBPolicy. It returns nil if the configuration is valid, or an
// error describing the issue.
func ValidateSessionPersistence(sp *gatewayv1.SessionPersistence) error {
	if sp == nil {
		return nil
	}

	if sp.Cookie != nil && sp.Cookie.Name != nil && len(*sp.Cookie.Name) > 128 {
		return fmt.Errorf("BackendLBPolicy session persistence cookie name must not exceed 128 characters")
	}

	if sp.Header != nil && len(sp.Header.Name) > 128 {
		return fmt.Errorf("BackendLBPolicy session persistence header name must not exceed 128 characters")
	}

	if sp.Cookie != nil &&
		sp.Cookie.LifetimeType != nil &&
		*sp.Cookie.LifetimeType == gatewayv1.PermanentCookieLifetimeType &&
		sp.AbsoluteTimeout == nil {
		return fmt.Errorf("BackendLBPolicy session persistence with Permanent lifetimeType requires absoluteTimeout")
	}

	return nil
}
