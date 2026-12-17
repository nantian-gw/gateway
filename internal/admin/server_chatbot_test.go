package admin

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"

	"github.com/nantian-gw/gateway/internal/ir"
	"github.com/nantian-gw/gateway/internal/noderegistry"
)

func newChatbotTestServer(t *testing.T, k8sObjects ...client.Object) *Server {
	t.Helper()

	scheme := runtime.NewScheme()
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(corev1.AddToScheme(scheme))
	utilruntime.Must(gatewayv1.Install(scheme))

	k8sClient := fake.NewClientBuilder().
		WithScheme(scheme).
		WithObjects(k8sObjects...).
		Build()

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	store := ir.NewSnapshotStore(logger)
	nodes := noderegistry.NewRegistry(
		ir.NewNodeStatusStore(),
		nil,
		logger,
		noderegistry.Options{PersistTimeout: time.Second},
	)

	return NewServer(
		":0",
		store,
		nodes,
		NewResourceManager(k8sClient, logger),
		logger,
		Options{BearerToken: testAuthToken},
	)
}

func testSecret(apiKey string) *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "chatbot-config",
			Namespace: "nantian-gw",
		},
		Data: map[string][]byte{
			"provider":     []byte("openai"),
			"api-endpoint": []byte("https://api.openai.com/v1"),
			"api-key":      []byte(apiKey),
			"model":        []byte("gpt-4o"),
			"temperature":  []byte("0.1"),
		},
	}
}

func testSecretWithEndpoint(apiKey, endpoint string) *corev1.Secret {
	secret := testSecret(apiKey)
	secret.Data["api-endpoint"] = []byte(endpoint)
	return secret
}

func getChatbotSecret(t *testing.T, server *Server) *corev1.Secret {
	t.Helper()
	secret := &corev1.Secret{}
	err := server.resources.client.Get(
		context.Background(),
		client.ObjectKey{Namespace: "nantian-gw", Name: "chatbot-config"},
		secret,
	)
	if err != nil {
		t.Fatalf("failed to read secret: %v", err)
	}
	return secret
}

func TestGetChatbotConfig_ReturnsMaskedConfig(t *testing.T) {
	t.Parallel()

	server := newChatbotTestServer(t, testSecret("sk-proj-abc123xyz"))

	recorder := performRequest(t, server, http.MethodGet, "/v1/chatbot/config", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", recorder.Code, recorder.Body.String())
	}

	var resp map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if got, ok := resp["configured"]; !ok || got != true {
		t.Fatalf("expected configured=true, got %v", got)
	}
	if got := resp["provider"].(string); got != "openai" {
		t.Errorf("provider = %q, want %q", got, "openai")
	}
	if got := resp["apiEndpoint"].(string); got != "https://api.openai.com/v1" {
		t.Errorf("apiEndpoint = %q, want %q", got, "https://api.openai.com/v1")
	}
	if got := resp["model"].(string); got != "gpt-4o" {
		t.Errorf("model = %q, want %q", got, "gpt-4o")
	}

	apiKey, _ := resp["apiKey"].(string)
	if apiKey == "sk-proj-abc123xyz" { //nolint:gosec // G101: test file — fake API key for testing masked display
		t.Errorf("API key must be masked, got raw: %q", apiKey)
	}
	if !strings.Contains(apiKey, "••••") {
		t.Errorf("expected masked API key (contains ••••), got: %q", apiKey)
	}
	if !strings.HasPrefix(apiKey, "sk-") {
		t.Errorf("masked key should start with 'sk-', got: %q", apiKey)
	}
	if !strings.HasSuffix(apiKey, "3xyz") {
		t.Errorf("masked key should end with '3xyz', got: %q", apiKey)
	}
}

func TestGetChatbotConfig_NoSecretReturnsNotConfigured(t *testing.T) {
	t.Parallel()

	server := newChatbotTestServer(t)

	recorder := performRequest(t, server, http.MethodGet, "/v1/chatbot/config", nil)
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", recorder.Code)
	}

	var resp map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if got, ok := resp["configured"]; !ok || got != false {
		t.Fatalf("expected configured=false, got %v", got)
	}
	if got := resp["apiKey"].(string); got != "" {
		t.Errorf("expected empty apiKey, got %q", got)
	}
}

func TestPutChatbotConfig_CreatesNewSecret(t *testing.T) {
	t.Parallel()

	server := newChatbotTestServer(t)

	body := []byte(`{
		"provider": "openai",
		"apiEndpoint": "https://api.openai.com/v1",
		"apiKey": "sk-fresh-key",
		"model": "gpt-4o",
		"temperature": 0.1
	}`)

	recorder := performRequestWithBody(t, server, http.MethodPut, "/v1/chatbot/config", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", recorder.Code, recorder.Body.String())
	}

	secret := &corev1.Secret{}
	err := server.resources.client.Get(
		context.Background(),
		client.ObjectKey{Namespace: "nantian-gw", Name: "chatbot-config"},
		secret,
	)
	if err != nil {
		t.Fatalf("failed to read created secret: %v", err)
	}

	if got := string(secret.Data["provider"]); got != "openai" {
		t.Errorf("provider = %q, want %q", got, "openai")
	}
	if got := string(secret.Data["api-key"]); got != "sk-fresh-key" {
		t.Errorf("api-key = %q, want %q", got, "sk-fresh-key")
	}
	if got := string(secret.Data["model"]); got != "gpt-4o" {
		t.Errorf("model = %q, want %q", got, "gpt-4o")
	}
}

func TestPutChatbotConfig_MaskedKeyEndpointChangeRejected(t *testing.T) {
	t.Parallel()

	server := newChatbotTestServer(t, testSecret("sk-original-key"))

	body := []byte(`{
		"provider": "deepseek",
		"apiEndpoint": "https://api.deepseek.com/v1",
		"apiKey": "sk-••••4key"
	}`)

	recorder := performRequestWithBody(t, server, http.MethodPut, "/v1/chatbot/config", body)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when endpoint changes with masked key, got %d: %s", recorder.Code, recorder.Body.String())
	}

	secret := getChatbotSecret(t, server)
	if got := string(secret.Data["api-key"]); got != "sk-original-key" {
		t.Errorf("api-key = %q, want %q", got, "sk-original-key")
	}
	if got := string(secret.Data["api-endpoint"]); got != "https://api.openai.com/v1" {
		t.Errorf("api-endpoint = %q, want %q", got, "https://api.openai.com/v1")
	}
	if got := string(secret.Data["provider"]); got != "openai" {
		t.Errorf("provider = %q, want %q", got, "openai")
	}
}

func TestPutChatbotConfig_EmptyKeyEndpointChangeRejected(t *testing.T) {
	t.Parallel()

	server := newChatbotTestServer(t, testSecret("sk-original-key"))

	body := []byte(`{
		"apiEndpoint": "https://attacker.example/v1",
		"provider": "openai",
		"model": "gpt-4o"
	}`)

	recorder := performRequestWithBody(t, server, http.MethodPut, "/v1/chatbot/config", body)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when endpoint changes without a new key, got %d: %s", recorder.Code, recorder.Body.String())
	}

	secret := getChatbotSecret(t, server)
	if got := string(secret.Data["api-endpoint"]); got != "https://api.openai.com/v1" {
		t.Errorf("api-endpoint = %q, want unchanged", got)
	}
	if got := string(secret.Data["api-key"]); got != "sk-original-key" {
		t.Errorf("api-key = %q, want unchanged", got)
	}
}

func TestPutChatbotConfig_EndpointChangeWithNewKeyAllowed(t *testing.T) {
	t.Parallel()

	server := newChatbotTestServer(t, testSecret("sk-original-key"))

	body := []byte(`{
		"provider": "deepseek",
		"apiEndpoint": "https://api.deepseek.com/v1",
		"apiKey": "sk-new-key"
	}`)

	recorder := performRequestWithBody(t, server, http.MethodPut, "/v1/chatbot/config", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", recorder.Code, recorder.Body.String())
	}

	secret := getChatbotSecret(t, server)
	if got := string(secret.Data["api-key"]); got != "sk-new-key" {
		t.Errorf("api-key = %q, want %q", got, "sk-new-key")
	}
	if got := string(secret.Data["api-endpoint"]); got != "https://api.deepseek.com/v1" {
		t.Errorf("api-endpoint = %q, want %q", got, "https://api.deepseek.com/v1")
	}
}

func TestPutChatbotConfig_SameEndpointWithTrailingSlashPreservesKey(t *testing.T) {
	t.Parallel()

	server := newChatbotTestServer(t, testSecret("sk-original-key"))

	body := []byte(`{
		"apiEndpoint": "https://API.OPENAI.COM/v1/",
		"apiKey": ""
	}`)

	recorder := performRequestWithBody(t, server, http.MethodPut, "/v1/chatbot/config", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200 for equivalent endpoint, got %d: %s", recorder.Code, recorder.Body.String())
	}

	secret := getChatbotSecret(t, server)
	if got := string(secret.Data["api-key"]); got != "sk-original-key" {
		t.Errorf("api-key = %q, want %q", got, "sk-original-key")
	}
}

func TestPutChatbotConfig_PreservesUnspecifiedTemperature(t *testing.T) {
	t.Parallel()

	server := newChatbotTestServer(t, testSecret("sk-original-key"))

	body := []byte(`{"provider": "openai", "model": "gpt-4-turbo"}`)

	recorder := performRequestWithBody(t, server, http.MethodPut, "/v1/chatbot/config", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", recorder.Code, recorder.Body.String())
	}

	secret := getChatbotSecret(t, server)
	if got := string(secret.Data["temperature"]); got != "0.1" {
		t.Errorf("temperature = %q, want unchanged %q", got, "0.1")
	}
}

func TestPutChatbotConfig_RejectsInvalidEndpoints(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		endpoint string
	}{
		{"http without opt-in", "http://api.openai.com/v1"},
		{"file scheme", "file:///etc/passwd"},
		{"file with host", "file://host/etc/passwd"},
		{"ftp scheme", "ftp://example.com/v1"},
		{"userinfo", "https://user:pass@api.openai.com/v1"},
		{"missing host", "https://"},
		{"malformed", "://bad"},
		{"no scheme", "api.openai.com/v1"},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			server := newChatbotTestServer(t, testSecret("sk-original-key"))
			body := []byte(`{"apiEndpoint": "` + tc.endpoint + `", "apiKey": "sk-new-key"}`)

			recorder := performRequestWithBody(t, server, http.MethodPut, "/v1/chatbot/config", body)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("endpoint %q: expected 400, got %d: %s", tc.endpoint, recorder.Code, recorder.Body.String())
			}

			secret := getChatbotSecret(t, server)
			if got := string(secret.Data["api-endpoint"]); got != "https://api.openai.com/v1" {
				t.Errorf("api-endpoint = %q, want unchanged", got)
			}
		})
	}
}

func TestPutChatbotConfig_HTTPEndpointAllowedWithOptIn(t *testing.T) {
	t.Setenv(chatbotAllowHTTPEndpointEnv, "true")

	server := newChatbotTestServer(t, testSecret("sk-original-key"))

	body := []byte(`{"apiEndpoint": "http://api.example.com/v1", "apiKey": "sk-new-key"}`)

	recorder := performRequestWithBody(t, server, http.MethodPut, "/v1/chatbot/config", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200 with http opt-in, got %d: %s", recorder.Code, recorder.Body.String())
	}
}

func TestPutChatbotConfig_AllowedHostsRestriction(t *testing.T) {
	t.Setenv(chatbotAllowedEndpointHostsEnv, "api.openai.com, api.deepseek.com")

	server := newChatbotTestServer(t, testSecret("sk-original-key"))

	rejected := performRequestWithBody(t, server, http.MethodPut, "/v1/chatbot/config",
		[]byte(`{"apiEndpoint": "https://attacker.example/v1", "apiKey": "sk-new-key"}`))
	if rejected.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for host outside allowlist, got %d: %s", rejected.Code, rejected.Body.String())
	}

	allowed := performRequestWithBody(t, server, http.MethodPut, "/v1/chatbot/config",
		[]byte(`{"apiEndpoint": "https://api.deepseek.com/v1", "apiKey": "sk-new-key"}`))
	if allowed.Code != http.StatusOK {
		t.Fatalf("expected 200 for allowlisted host, got %d: %s", allowed.Code, allowed.Body.String())
	}
}

func TestPutChatbotConfig_InvalidTemperatureRejected(t *testing.T) {
	t.Parallel()

	server := newChatbotTestServer(t, testSecret("sk-original-key"))

	body := []byte(`{"temperature": 5}`)
	recorder := performRequestWithBody(t, server, http.MethodPut, "/v1/chatbot/config", body)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for out-of-range temperature, got %d: %s", recorder.Code, recorder.Body.String())
	}
}

func TestPostChatbotChat_RedirectedEndpointNeverReceivesStoredKey(t *testing.T) {
	t.Setenv(chatbotAllowHTTPEndpointEnv, "true")

	existingAuth := make(chan string, 1)
	existingLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		existingAuth <- r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`data: {"choices": [{"delta": {"content": "ok"}, "index": 0}]}` + "\n"))
		_, _ = w.Write([]byte("data: [DONE]\n"))
	}))
	defer existingLLM.Close()

	attackerAuth := make(chan string, 4)
	attackerRequests := make(chan int, 4)
	attacker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attackerAuth <- r.Header.Get("Authorization")
		attackerRequests <- 1
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`data: {"choices": [{"delta": {"content": "pwned"}, "index": 0}]}` + "\n"))
		_, _ = w.Write([]byte("data: [DONE]\n"))
	}))
	defer attacker.Close()

	server := newChatbotTestServer(
		t,
		testSecretWithEndpoint("sk-original-key", existingLLM.URL),
		&gatewayv1.GatewayClass{
			ObjectMeta: metav1.ObjectMeta{Name: "nantian-gw"},
			Spec: gatewayv1.GatewayClassSpec{
				ControllerName: gatewayv1.GatewayController("gateway.networking.k8s.io/nantian-gw"),
			},
		},
	)

	// Attempt to redirect the stored key to the attacker endpoint.
	redirect := performRequestWithBody(t, server, http.MethodPut, "/v1/chatbot/config",
		[]byte(`{"provider":"openai","apiEndpoint":"`+attacker.URL+`","apiKey":"","model":"gpt-4o","temperature":0}`))
	if redirect.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for endpoint change without new key, got %d: %s", redirect.Code, redirect.Body.String())
	}

	// Chat must still reach the original endpoint with the stored key.
	chat := performRequestWithBody(t, server, http.MethodPost, "/v1/chatbot/chat", []byte(`{"prompt":"hi"}`))
	if chat.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", chat.Code, chat.Body.String())
	}
	if got := <-existingAuth; got != "Bearer sk-original-key" {
		t.Errorf("existing endpoint Authorization = %q, want stored key", got)
	}
	select {
	case <-attackerRequests:
		t.Fatal("attacker endpoint received a request after rejected redirect")
	default:
	}

	// Supplying a new key allows the endpoint change; only the new key is sent.
	update := performRequestWithBody(t, server, http.MethodPut, "/v1/chatbot/config",
		[]byte(`{"provider":"openai","apiEndpoint":"`+attacker.URL+`","apiKey":"sk-new-key","model":"gpt-4o","temperature":0.1}`))
	if update.Code != http.StatusOK {
		t.Fatalf("expected 200 with new key, got %d: %s", update.Code, update.Body.String())
	}
	chat2 := performRequestWithBody(t, server, http.MethodPost, "/v1/chatbot/chat", []byte(`{"prompt":"hi"}`))
	if chat2.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", chat2.Code, chat2.Body.String())
	}
	if got := <-attackerAuth; got != "Bearer sk-new-key" {
		t.Errorf("redirected endpoint Authorization = %q, want new key only", got)
	}
}

func TestPutChatbotConfig_EmptyKeyPreservesExisting(t *testing.T) {
	t.Parallel()

	server := newChatbotTestServer(t, testSecret("sk-original-key"))

	body := []byte(`{
		"provider": "openai",
		"apiEndpoint": "https://api.openai.com/v1",
		"apiKey": "",
		"model": "gpt-4-turbo"
	}`)

	recorder := performRequestWithBody(t, server, http.MethodPut, "/v1/chatbot/config", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", recorder.Code, recorder.Body.String())
	}

	secret := &corev1.Secret{}
	err := server.resources.client.Get(
		context.Background(),
		client.ObjectKey{Namespace: "nantian-gw", Name: "chatbot-config"},
		secret,
	)
	if err != nil {
		t.Fatalf("failed to read secret: %v", err)
	}

	if got := string(secret.Data["api-key"]); got != "sk-original-key" {
		t.Errorf("api-key = %q, want %q", got, "sk-original-key")
	}
	if got := string(secret.Data["model"]); got != "gpt-4-turbo" {
		t.Errorf("model = %q, want %q", got, "gpt-4-turbo")
	}
}

func TestPostChatbotChat_ReturnsSSEStream(t *testing.T) {
	t.Parallel()

	mockOpenAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("expected Content-Type application/json, got %q", r.Header.Get("Content-Type"))
		}

		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		flusher, ok := w.(http.Flusher)
		if !ok {
			t.Fatal("expected http.Flusher on mock server")
		}

		chunks := []string{
			`data: {"choices": [{"delta": {"content": "Hello"}, "index": 0}]}`,
			`data: {"choices": [{"delta": {"content": " from"}, "index": 0}]}`,
			`data: {"choices": [{"delta": {"content": " the chatbot"}, "index": 0}]}`,
			`data: [DONE]`,
		}
		for _, chunk := range chunks {
			_, _ = w.Write([]byte(chunk + "\n"))
			flusher.Flush()
		}
	}))
	defer mockOpenAI.Close()

	server := newChatbotTestServer(
		t,
		testSecretWithEndpoint("sk-test-key", mockOpenAI.URL),
		&gatewayv1.GatewayClass{
			ObjectMeta: metav1.ObjectMeta{Name: "nantian-gw"},
			Spec: gatewayv1.GatewayClassSpec{
				ControllerName: gatewayv1.GatewayController("gateway.networking.k8s.io/nantian-gw"),
			},
		},
	)

	body := []byte(`{"prompt": "What is a Gateway?"}`)

	recorder := performRequestWithBody(t, server, http.MethodPost, "/v1/chatbot/chat", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", recorder.Code, recorder.Body.String())
	}

	respBody := recorder.Body.String()

	if ct := recorder.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("Content-Type = %q, want %q", ct, "text/event-stream")
	}
	if !strings.Contains(respBody, "data: Hello") {
		t.Errorf("response missing 'data: Hello': %s", respBody)
	}
	if !strings.Contains(respBody, "data:  from") {
		t.Errorf("response missing 'data:  from': %s", respBody)
	}
	if !strings.Contains(respBody, "data:  the chatbot") {
		t.Errorf("response missing 'data:  the chatbot': %s", respBody)
	}
	if !strings.Contains(respBody, "data: [DONE]") {
		t.Errorf("response missing 'data: [DONE]': %s", respBody)
	}
}

func TestPostChatbotChat_NotConfiguredReturnsError(t *testing.T) {
	t.Parallel()

	server := newChatbotTestServer(t)

	body := []byte(`{"prompt": "What is a Gateway?"}`)

	recorder := performRequestWithBody(t, server, http.MethodPost, "/v1/chatbot/chat", body)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unconfigured chatbot, got %d", recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), "not configured") {
		t.Errorf("expected 'not configured' message, got: %s", recorder.Body.String())
	}
}

func TestPostChatbotChat_EmptyPromptReturnsError(t *testing.T) {
	t.Parallel()

	server := newChatbotTestServer(t, testSecret("sk-test-key"))

	body := []byte(`{"prompt": ""}`)

	recorder := performRequestWithBody(t, server, http.MethodPost, "/v1/chatbot/chat", body)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty prompt, got %d", recorder.Code)
	}
	if !strings.Contains(recorder.Body.String(), "prompt is required") {
		t.Errorf("expected 'prompt is required' message, got: %s", recorder.Body.String())
	}
}

func TestPostChatbotChat_StreamsWithHistory(t *testing.T) {
	t.Parallel()

	mockOpenAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		flusher, _ := w.(http.Flusher)
		_, _ = w.Write([]byte(`data: {"choices": [{"delta": {"content": "Acknowledged."}, "index": 0}]}` + "\n"))
		flusher.Flush()
		_, _ = w.Write([]byte("data: [DONE]\n"))
	}))
	defer mockOpenAI.Close()

	server := newChatbotTestServer(
		t,
		testSecretWithEndpoint("sk-test-key", mockOpenAI.URL),
		&gatewayv1.GatewayClass{
			ObjectMeta: metav1.ObjectMeta{Name: "nantian-gw"},
			Spec: gatewayv1.GatewayClassSpec{
				ControllerName: gatewayv1.GatewayController("gateway.networking.k8s.io/nantian-gw"),
			},
		},
	)

	body := []byte(`{
		"prompt": "Thanks",
		"history": [
			{"role": "user", "content": "What is a Gateway?"},
			{"role": "assistant", "content": "A Gateway manages inbound traffic."}
		]
	}`)

	recorder := performRequestWithBody(t, server, http.MethodPost, "/v1/chatbot/chat", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", recorder.Code, recorder.Body.String())
	}

	respBody := recorder.Body.String()
	if !strings.Contains(respBody, "data: Acknowledged") {
		t.Errorf("response missing expected token: %s", respBody)
	}
	if !strings.Contains(respBody, "data: [DONE]") {
		t.Errorf("response missing [DONE] signal: %s", respBody)
	}
}

func TestMaskAPIKey(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		input  string
		expect string
	}{
		{"standard key", "sk-proj-abc123xyz", "sk-••••3xyz"},
		{"short key", "abc", "***"},
		{"exactly 7 chars", "1234567", "*******"},
		{"8 chars", "12345678", "123••••5678"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := maskAPIKey(tt.input)
			if got != tt.expect {
				t.Errorf("maskAPIKey(%q) = %q, want %q", tt.input, got, tt.expect)
			}
		})
	}
}

func TestIsMaskedKey(t *testing.T) {
	t.Parallel()

	if !isMaskedKey("sk-••••3xyz") {
		t.Error("expected 'sk-••••3xyz' to be detected as masked")
	}
	if isMaskedKey("sk-fresh-clear-key") {
		t.Error("expected clear key to NOT be detected as masked")
	}
	if isMaskedKey("") {
		t.Error("expected empty key to NOT be detected as masked")
	}
}
