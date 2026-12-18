package admin

import (
	"net"
	"net/http"
	"strings"
)

// clientIPResolver resolves the effective client IP for an admin request.
//
// Forwarded headers are only honored when the direct peer (RemoteAddr) matches
// one of the configured trusted proxies. When the peer is trusted, the
// X-Forwarded-For chain is walked from right to left, skipping trusted proxy
// hops, and the first untrusted hop is selected as the client. Malformed
// values fail closed by returning nil. X-Real-IP is only consulted when the
// peer is trusted and X-Forwarded-For is absent.
//
// When trustedProxies is empty, forwarded headers never influence the result
// and the direct peer address is used. Keep trustedProxies at least as narrow
// as the hosts trusted to supply forwarded headers: a trusted peer can supply
// an arbitrary leftmost value, which is selected if every hop is trusted.
type clientIPResolver struct {
	trustedProxies []*net.IPNet
}

func newClientIPResolver(trustedProxies []string) *clientIPResolver {
	return &clientIPResolver{trustedProxies: parseTrustedProxies(trustedProxies)}
}

func (r *clientIPResolver) resolve(req *http.Request) net.IP {
	peer := parseRemoteIP(req.RemoteAddr)
	if peer == nil {
		return nil
	}
	if !r.trustsPeerIP(peer) {
		return peer
	}
	if values := req.Header.Values("X-Forwarded-For"); len(values) > 0 {
		// Repeated header lines are semantically equivalent to a comma-joined
		// list, but net/http's Header.Get would return only the first line.
		xff := strings.Join(values, ",")
		if strings.TrimSpace(xff) != "" {
			return r.clientFromXFF(xff)
		}
	}
	var realIP string
	for _, value := range req.Header.Values("X-Real-IP") {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if realIP != "" {
			return nil
		}
		realIP = value
	}
	if realIP != "" {
		if ip := net.ParseIP(realIP); ip != nil {
			return ip
		}
		return nil
	}
	return peer
}

func (r *clientIPResolver) clientFromXFF(xff string) net.IP {
	parts := strings.Split(xff, ",")
	var leftmost net.IP
	for i := len(parts) - 1; i >= 0; i-- {
		ip := net.ParseIP(strings.TrimSpace(parts[i]))
		if ip == nil {
			return nil
		}
		if !r.trustsPeerIP(ip) {
			return ip
		}
		leftmost = ip
	}
	return leftmost
}

func (r *clientIPResolver) trustsPeerIP(ip net.IP) bool {
	if ip == nil || len(r.trustedProxies) == 0 {
		return false
	}
	for _, network := range r.trustedProxies {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

func parseRemoteIP(remoteAddr string) net.IP {
	host := normalizeClientIP(remoteAddr)
	if host == "" {
		return nil
	}
	return net.ParseIP(host)
}
