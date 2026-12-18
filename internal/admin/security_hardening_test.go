package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	authenticationv1 "k8s.io/api/authentication/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func newFakeTokenReviewClient(t *testing.T, authenticated bool, user string, groups []string, calls *int, audiences *[]string) *fake.Clientset {
	t.Helper()
	cs := fake.NewSimpleClientset()
	cs.PrependReactor("create", "tokenreviews", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if calls != nil {
			*calls++
		}
		tr := action.(k8stesting.CreateAction).GetObject().(*authenticationv1.TokenReview)
		if audiences != nil {
			*audiences = tr.Spec.Audiences
		}
		return true, &authenticationv1.TokenReview{
			Status: authenticationv1.TokenReviewStatus{
				Authenticated: authenticated,
				User:          authenticationv1.UserInfo{Username: user, Groups: groups},
			},
		}, nil
	})
	return cs
}

func TestTokenReviewAuthenticatorPassesAudiencesAndCaches(t *testing.T) {
	var calls int
	var seenAudiences []string
	cs := newFakeTokenReviewClient(t, true, "alice", []string{"devs"}, &calls, &seenAudiences)

	auth := &tokenReviewAuthenticator{
		clientset: cs,
		audiences: []string{"nantian-controlplane-admin"},
		cacheTTL:  time.Minute,
	}

	res, err := auth.authenticate(context.Background(), "token-xyz")
	if err != nil {
		t.Fatalf("authenticate error: %v", err)
	}
	if !res.authenticated || res.username != "alice" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if len(seenAudiences) != 1 || seenAudiences[0] != "nantian-controlplane-admin" {
		t.Fatalf("audiences not forwarded to TokenReview: %v", seenAudiences)
	}

	if _, err := auth.authenticate(context.Background(), "token-xyz"); err != nil {
		t.Fatalf("second authenticate error: %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected TokenReview to be cached (1 call), got %d", calls)
	}
}

func TestTokenReviewAuthenticatorAuthorization(t *testing.T) {
	auth := &tokenReviewAuthenticator{
		users:  toSet([]string{"bob"}),
		groups: toSet([]string{"platform"}),
	}

	if !auth.authorizeWrite(authResult{authenticated: true, username: "alice", groups: []string{"platform"}}) {
		t.Fatal("expected group-based authorization to allow")
	}
	if !auth.authorizeWrite(authResult{authenticated: true, username: "bob", groups: []string{"other"}}) {
		t.Fatal("expected user-based authorization to allow")
	}
	if auth.authorizeWrite(authResult{authenticated: true, username: "carol", groups: []string{"ops"}}) {
		t.Fatal("expected authorization to deny identity outside allowlists")
	}

	// No allowlist configured: writes fail closed even for authenticated identities.
	open := &tokenReviewAuthenticator{}
	if open.authorizeWrite(authResult{authenticated: true, username: "anyone"}) {
		t.Fatal("expected writes to be denied when no allowlist configured")
	}
}

func TestRateLimiterHonorsXFFOnlyFromTrustedProxy(t *testing.T) {
	req := func() *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/v1/summary", http.NoBody)
		r.RemoteAddr = "10.1.2.3:5000"
		r.Header.Set("X-Forwarded-For", "203.0.113.9")
		return r
	}

	untrusted := newRateLimiter(100, 100, nil)
	if got := untrusted.clientIP(req()); got != "10.1.2.3" {
		t.Fatalf("untrusted peer must use RemoteAddr, got %q", got)
	}

	trusted := newRateLimiter(100, 100, []string{"10.0.0.0/8"})
	if got := trusted.clientIP(req()); got != "203.0.113.9" {
		t.Fatalf("trusted peer must honor XFF, got %q", got)
	}
}

func TestRateLimiterXFFSkipsTrustedProxyHopsFromRight(t *testing.T) {
	limiter := newRateLimiter(100, 100, []string{"10.0.0.0/8"})
	defer limiter.Stop()

	r := httptest.NewRequest(http.MethodGet, "/v1/summary", http.NoBody)
	r.RemoteAddr = "10.1.2.3:5000"
	r.Header.Set("X-Forwarded-For", "127.0.0.1, 203.0.113.9, 10.9.9.9")
	if got := limiter.clientIP(r); got != "203.0.113.9" {
		t.Fatalf("expected rightmost untrusted hop 203.0.113.9, got %q", got)
	}

	r.Header.Set("X-Forwarded-For", "127.0.0.1, not-an-ip")
	if got := limiter.clientIP(r); got != "10.1.2.3" {
		t.Fatalf("malformed XFF must fall back to the direct peer, got %q", got)
	}

	r.Header.Del("X-Forwarded-For")
	r.Header.Add("X-Forwarded-For", "10.5.5.5")
	r.Header.Add("X-Forwarded-For", "203.0.113.9")
	if got := limiter.clientIP(r); got != "203.0.113.9" {
		t.Fatalf("expected rightmost untrusted hop across repeated lines, got %q", got)
	}
}

func TestIPWhitelistIgnoresForwardedHeadersFromUntrustedPeer(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	handler := ipWhitelistMiddleware(next, Options{
		AllowFromCIDRs: []string{"10.0.0.0/8"},
	})

	cases := []struct {
		name string
		xff  string
		xri  string
	}{
		{name: "spoofed XFF loopback", xff: "127.0.0.1"},
		{name: "spoofed XFF allowed CIDR", xff: "10.1.2.3"},
		{name: "spoofed X-Real-IP allowed CIDR", xri: "10.1.2.3"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/v1/summary", http.NoBody)
			r.RemoteAddr = "203.0.113.5:1234"
			if tc.xff != "" {
				r.Header.Set("X-Forwarded-For", tc.xff)
			}
			if tc.xri != "" {
				r.Header.Set("X-Real-IP", tc.xri)
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != http.StatusForbidden {
				t.Fatalf("expected 403 for untrusted peer with spoofed headers, got %d", w.Code)
			}
		})
	}

	// Empty trustedProxies default: direct untrusted peer in the allowed CIDR is admitted.
	r := httptest.NewRequest(http.MethodGet, "/v1/summary", http.NoBody)
	r.RemoteAddr = "10.1.2.3:1234"
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for allowed direct peer, got %d", w.Code)
	}
}

func TestIPWhitelistHonorsForwardedHeadersFromTrustedProxy(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	handler := ipWhitelistMiddleware(next, Options{
		AllowFromCIDRs: []string{"10.0.0.0/8"},
		TrustedProxies: []string{"10.0.0.0/8"},
	})

	cases := []struct {
		name       string
		xff        string
		xri        string
		wantStatus int
	}{
		{name: "forwarded client inside CIDR", xff: "10.5.5.5", wantStatus: http.StatusOK},
		{name: "forwarded client outside CIDR", xff: "203.0.113.9", wantStatus: http.StatusForbidden},
		{name: "spoofed leftmost ignored when rightmost untrusted outside", xff: "10.5.5.5, 203.0.113.9", wantStatus: http.StatusForbidden},
		{name: "trusted hops skipped from right", xff: "10.5.5.5, 10.9.9.9", wantStatus: http.StatusOK},
		{name: "X-Real-IP from trusted peer inside CIDR", xri: "10.7.7.7", wantStatus: http.StatusOK},
		{name: "X-Real-IP from trusted peer outside CIDR", xri: "203.0.113.9", wantStatus: http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/v1/summary", http.NoBody)
			r.RemoteAddr = "10.0.0.1:1234"
			if tc.xff != "" {
				r.Header.Set("X-Forwarded-For", tc.xff)
			}
			if tc.xri != "" {
				r.Header.Set("X-Real-IP", tc.xri)
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != tc.wantStatus {
				t.Fatalf("expected %d, got %d", tc.wantStatus, w.Code)
			}
		})
	}
}

func TestIPWhitelistFailsClosedOnMalformedForwardedHeaders(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	handler := ipWhitelistMiddleware(next, Options{
		AllowFromCIDRs: []string{"10.0.0.0/8"},
		TrustedProxies: []string{"10.0.0.0/8"},
	})
	r := httptest.NewRequest(http.MethodGet, "/v1/summary", http.NoBody)
	r.RemoteAddr = "10.0.0.1:1234"
	r.Header.Set("X-Forwarded-For", "not-an-ip")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for malformed XFF, got %d", w.Code)
	}
}

func TestIPWhitelistHandlesRepeatedForwardedHeaderLines(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	handler := ipWhitelistMiddleware(next, Options{
		AllowFromCIDRs: []string{"10.0.0.0/8"},
		TrustedProxies: []string{"10.0.0.0/8"},
	})

	cases := []struct {
		name       string
		headers    func(http.Header)
		wantStatus int
	}{
		{
			name: "client allowed value first, proxy appended separate line",
			headers: func(h http.Header) {
				h.Add("X-Forwarded-For", "10.5.5.5")
				h.Add("X-Forwarded-For", "203.0.113.9")
			},
			wantStatus: http.StatusForbidden,
		},
		{
			name: "trusted proxy hop on separate line is skipped",
			headers: func(h http.Header) {
				h.Add("X-Forwarded-For", "10.5.5.5")
				h.Add("X-Forwarded-For", "10.9.9.9")
			},
			wantStatus: http.StatusOK,
		},
		{
			name: "conflicting X-Real-IP lines fail closed",
			headers: func(h http.Header) {
				h.Add("X-Real-IP", "10.7.7.7")
				h.Add("X-Real-IP", "203.0.113.9")
			},
			wantStatus: http.StatusForbidden,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/v1/summary", http.NoBody)
			r.RemoteAddr = "10.0.0.1:1234"
			tc.headers(r.Header)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != tc.wantStatus {
				t.Fatalf("expected %d, got %d", tc.wantStatus, w.Code)
			}
		})
	}
}
