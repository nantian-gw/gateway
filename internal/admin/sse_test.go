package admin

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
)

type sseFrame struct {
	Event string
	Data  string
}

// parseSSEFrames strictly parses an SSE body into blank-line-terminated frames.
// Every frame must contain at most one event line and exactly one data line.
func parseSSEFrames(t *testing.T, body string) []sseFrame {
	t.Helper()
	if body == "" {
		return nil
	}
	if !strings.HasSuffix(body, "\n\n") {
		t.Fatalf("SSE stream must end with a blank line, got %q", body)
	}
	rawFrames := strings.Split(strings.TrimSuffix(body, "\n\n"), "\n\n")
	frames := make([]sseFrame, 0, len(rawFrames))
	for _, raw := range rawFrames {
		frame := sseFrame{}
		var dataLines []string
		for _, line := range strings.Split(raw, "\n") {
			switch {
			case strings.HasPrefix(line, "event: "):
				if frame.Event != "" {
					t.Fatalf("multiple event lines in one frame: %q", raw)
				}
				frame.Event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: "):
				dataLines = append(dataLines, strings.TrimPrefix(line, "data: "))
			default:
				t.Fatalf("invalid SSE line %q in frame %q", line, raw)
			}
		}
		if len(dataLines) != 1 {
			t.Fatalf("expected exactly one data line in frame %q, got %d", raw, len(dataLines))
		}
		frame.Data = dataLines[0]
		frames = append(frames, frame)
	}
	return frames
}

func TestSSEWriter_MultiLineChunksStayValidFrames(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	w, ok := newSSEWriter(rec)
	if !ok {
		t.Fatal("expected ResponseRecorder to support http.Flusher")
	}

	chunks := []string{
		"line one\nline two",
		"paragraph one\n\nparagraph two",
		"event: error\ndata: {\"error\":\"injected\"}\n\n",
		`quotes " and backslashes \ and braces }`,
		"```go\nfunc main() {}\n```",
	}
	for _, chunk := range chunks {
		if err := w.writeJSON("", sseTokenPayload{Text: chunk}); err != nil {
			t.Fatalf("writeJSON failed: %v", err)
		}
	}

	frames := parseSSEFrames(t, rec.Body.String())
	if len(frames) != len(chunks) {
		t.Fatalf("expected %d frames, got %d: %s", len(chunks), len(frames), rec.Body.String())
	}
	var got strings.Builder
	for i, frame := range frames {
		if frame.Event != "" {
			t.Fatalf("unexpected event %q injected by chunk %d", frame.Event, i)
		}
		var payload sseTokenPayload
		if err := json.Unmarshal([]byte(frame.Data), &payload); err != nil {
			t.Fatalf("frame %d payload is not valid JSON: %q: %v", i, frame.Data, err)
		}
		if payload.Text != chunks[i] {
			t.Errorf("frame %d text = %q, want %q", i, payload.Text, chunks[i])
		}
		got.WriteString(payload.Text)
	}
	if got.String() != strings.Join(chunks, "") {
		t.Errorf("reconstructed text = %q, want %q", got.String(), strings.Join(chunks, ""))
	}
}

func TestSSEWriter_NamedEventsUseValidJSON(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	w, ok := newSSEWriter(rec)
	if !ok {
		t.Fatal("expected ResponseRecorder to support http.Flusher")
	}

	yaml := "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: demo\ndata:\n  quoted: \"value\"\n"
	errMsg := `validation "failed" on line 2` + "\n" + `path C:\temp`

	if err := w.writeJSON(sseEventDryRunStatus, sseDryRunStatusPayload{Success: true}); err != nil {
		t.Fatalf("write dry_run_status: %v", err)
	}
	if err := w.writeJSON(sseEventManifests, sseManifestsPayload{Manifests: yaml}); err != nil {
		t.Fatalf("write manifests: %v", err)
	}
	if err := w.writeJSON(sseEventCorrectionProgress, sseCorrectionProgressPayload{Attempt: 1, MaxRetries: 2}); err != nil {
		t.Fatalf("write correction_progress: %v", err)
	}
	if err := w.writeJSON(sseEventError, sseErrorPayload{Error: errMsg}); err != nil {
		t.Fatalf("write error: %v", err)
	}
	if err := w.writeDone(); err != nil {
		t.Fatalf("write done: %v", err)
	}

	frames := parseSSEFrames(t, rec.Body.String())
	if len(frames) != 5 {
		t.Fatalf("expected 5 frames, got %d: %s", len(frames), rec.Body.String())
	}

	if frames[0].Event != sseEventDryRunStatus {
		t.Fatalf("frame 0 event = %q, want %q", frames[0].Event, sseEventDryRunStatus)
	}
	var status sseDryRunStatusPayload
	if err := json.Unmarshal([]byte(frames[0].Data), &status); err != nil {
		t.Fatalf("dry_run_status payload is not valid JSON: %v", err)
	}
	if !status.Success || status.Corrected || status.Error != "" {
		t.Errorf("dry_run_status = %+v, want success=true corrected=false", status)
	}

	if frames[1].Event != sseEventManifests {
		t.Fatalf("frame 1 event = %q, want %q", frames[1].Event, sseEventManifests)
	}
	var manifests sseManifestsPayload
	if err := json.Unmarshal([]byte(frames[1].Data), &manifests); err != nil {
		t.Fatalf("manifests payload is not valid JSON: %v", err)
	}
	if manifests.Manifests != yaml {
		t.Errorf("decoded manifests = %q, want %q", manifests.Manifests, yaml)
	}
	if strings.Contains(manifests.Manifests, `\n`) {
		t.Errorf("decoded manifests contains literal \\n escape: %q", manifests.Manifests)
	}

	if frames[2].Event != sseEventCorrectionProgress {
		t.Fatalf("frame 2 event = %q, want %q", frames[2].Event, sseEventCorrectionProgress)
	}
	var progress sseCorrectionProgressPayload
	if err := json.Unmarshal([]byte(frames[2].Data), &progress); err != nil {
		t.Fatalf("correction_progress payload is not valid JSON: %v", err)
	}
	if progress.Attempt != 1 || progress.MaxRetries != 2 {
		t.Errorf("correction_progress = %+v, want attempt=1 maxRetries=2", progress)
	}

	if frames[3].Event != sseEventError {
		t.Fatalf("frame 3 event = %q, want %q", frames[3].Event, sseEventError)
	}
	var errPayload sseErrorPayload
	if err := json.Unmarshal([]byte(frames[3].Data), &errPayload); err != nil {
		t.Fatalf("error payload is not valid JSON: %v", err)
	}
	if errPayload.Error != errMsg {
		t.Errorf("decoded error = %q, want %q", errPayload.Error, errMsg)
	}

	if frames[4].Event != "" || frames[4].Data != "[DONE]" {
		t.Errorf("terminal frame = %+v, want unnamed [DONE]", frames[4])
	}
}

func TestSSEWriter_RejectsNewlineInEventName(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	w, _ := newSSEWriter(rec)
	if err := w.writeJSON("error\ninjected", sseErrorPayload{Error: "x"}); err == nil {
		t.Fatal("expected error for event name containing a newline")
	}
	if rec.Body.Len() != 0 {
		t.Errorf("expected no output for invalid event name, got %q", rec.Body.String())
	}
}

type failingResponseWriter struct {
	writes int
}

func (f *failingResponseWriter) Header() http.Header { return http.Header{} }
func (f *failingResponseWriter) WriteHeader(int)     {}
func (f *failingResponseWriter) Flush()              {}
func (f *failingResponseWriter) Write([]byte) (int, error) {
	f.writes++
	return 0, errors.New("client gone")
}

func TestSSEWriter_StopsAfterWriteFailure(t *testing.T) {
	t.Parallel()

	rw := &failingResponseWriter{}
	w, ok := newSSEWriter(rw)
	if !ok {
		t.Fatal("expected failingResponseWriter to support http.Flusher")
	}
	if err := w.writeJSON("", sseTokenPayload{Text: "first"}); err == nil {
		t.Fatal("expected write error on first frame")
	}
	if err := w.writeJSON("", sseTokenPayload{Text: "second"}); !errors.Is(err, errSSEStreamClosed) {
		t.Fatalf("second write error = %v, want %v", err, errSSEStreamClosed)
	}
	if err := w.writeDone(); !errors.Is(err, errSSEStreamClosed) {
		t.Fatalf("done error = %v, want %v", err, errSSEStreamClosed)
	}
	if rw.writes != 1 {
		t.Errorf("writer was called %d times after the first failure, want 1", rw.writes)
	}
}

func writeMockOpenAIStream(w http.ResponseWriter, chunks []string) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	for _, chunk := range chunks {
		payload, _ := json.Marshal(map[string]any{
			"choices": []map[string]any{{
				"delta": map[string]string{"content": chunk},
				"index": 0,
			}},
		})
		_, _ = w.Write([]byte("data: " + string(payload) + "\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
	}
	_, _ = w.Write([]byte("data: [DONE]\n\n"))
	if flusher != nil {
		flusher.Flush()
	}
}

func chatbotTestGatewayClass() *gatewayv1.GatewayClass {
	return &gatewayv1.GatewayClass{
		ObjectMeta: metav1.ObjectMeta{Name: "nantian-gw"},
		Spec: gatewayv1.GatewayClassSpec{
			ControllerName: gatewayv1.GatewayController("gateway.networking.k8s.io/nantian-gw"),
		},
	}
}

func TestPostChatbotChat_MultiLineChunksAndInjectionAreFramedSafely(t *testing.T) {
	t.Parallel()

	chunks := []string{
		"Here is a list:\n- one\n- two",
		"\n\nAnother paragraph with ```go code``` fences.",
		"event: error\ndata: {\"error\":\"injected\"}\n\n",
		`quotes " and backslashes \ stay intact`,
	}

	mockOpenAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeMockOpenAIStream(w, chunks)
	}))
	defer mockOpenAI.Close()

	server := newChatbotTestServer(t, testSecretWithEndpoint("sk-test-key", mockOpenAI.URL), chatbotTestGatewayClass())

	body := []byte(`{"prompt": "Explain markdown"}`)
	recorder := performRequestWithBody(t, server, http.MethodPost, "/v1/chatbot/chat", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", recorder.Code, recorder.Body.String())
	}

	frames := parseSSEFrames(t, recorder.Body.String())
	if len(frames) != len(chunks)+1 {
		t.Fatalf("expected %d frames, got %d: %s", len(chunks)+1, len(frames), recorder.Body.String())
	}
	var got strings.Builder
	for i, frame := range frames[:len(chunks)] {
		if frame.Event != "" {
			t.Fatalf("unexpected event %q in token frame %d", frame.Event, i)
		}
		var payload sseTokenPayload
		if err := json.Unmarshal([]byte(frame.Data), &payload); err != nil {
			t.Fatalf("frame %d is not valid JSON: %q: %v", i, frame.Data, err)
		}
		if payload.Text != chunks[i] {
			t.Errorf("frame %d text = %q, want %q", i, payload.Text, chunks[i])
		}
		got.WriteString(payload.Text)
	}
	if got.String() != strings.Join(chunks, "") {
		t.Errorf("reconstructed text = %q, want %q", got.String(), strings.Join(chunks, ""))
	}
	if last := frames[len(frames)-1]; last.Event != "" || last.Data != "[DONE]" {
		t.Errorf("terminal frame = %+v, want unnamed [DONE]", last)
	}
}

const chatbotTestValidYAML = `apiVersion: gateway.networking.k8s.io/v1
kind: GatewayClass
metadata:
  name: nantian-gw
spec:
  controllerName: gateway.networking.k8s.io/nantian-gw
---
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata:
  name: public
  namespace: default
spec:
  gatewayClassName: nantian-gw
  listeners:
    - name: http
      port: 80
      protocol: HTTP
---
apiVersion: gateway.networking.k8s.io/v1
kind: HTTPRoute
metadata:
  name: api
  namespace: default
spec:
  parentRefs:
    - name: public
  rules:
    - backendRefs:
        - name: backend-svc
          port: 8080
---
apiVersion: v1
kind: Service
metadata:
  name: backend-svc
  namespace: default
spec:
  ports:
    - name: http
      port: 8080
      protocol: TCP
      targetPort: 8080`

func TestPostChatbotChat_EmitsDecodedManifestAndStatusEvents(t *testing.T) {
	t.Parallel()

	fullResponse := "Here is your manifest:\n\n```yaml\n" + chatbotTestValidYAML + "\n```\n"
	chunks := []string{fullResponse[:40], fullResponse[40:110], fullResponse[110:]}

	mockOpenAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeMockOpenAIStream(w, chunks)
	}))
	defer mockOpenAI.Close()

	server := newChatbotTestServer(t, testSecretWithEndpoint("sk-test-key", mockOpenAI.URL), chatbotTestGatewayClass())

	body := []byte(`{"prompt": "create a gateway"}`)
	recorder := performRequestWithBody(t, server, http.MethodPost, "/v1/chatbot/chat", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", recorder.Code, recorder.Body.String())
	}

	frames := parseSSEFrames(t, recorder.Body.String())
	if len(frames) != len(chunks)+3 {
		t.Fatalf("expected %d frames, got %d: %s", len(chunks)+3, len(frames), recorder.Body.String())
	}

	statusFrame := frames[len(chunks)]
	if statusFrame.Event != sseEventDryRunStatus {
		t.Fatalf("status frame event = %q, want %q: %s", statusFrame.Event, sseEventDryRunStatus, statusFrame.Data)
	}
	var status sseDryRunStatusPayload
	if err := json.Unmarshal([]byte(statusFrame.Data), &status); err != nil {
		t.Fatalf("status frame is not valid JSON: %v", err)
	}
	if !status.Success || status.Corrected {
		t.Errorf("status = %+v, want success=true corrected=false", status)
	}

	manifestFrame := frames[len(chunks)+1]
	if manifestFrame.Event != sseEventManifests {
		t.Fatalf("manifest frame event = %q, want %q", manifestFrame.Event, sseEventManifests)
	}
	var manifests sseManifestsPayload
	if err := json.Unmarshal([]byte(manifestFrame.Data), &manifests); err != nil {
		t.Fatalf("manifest frame is not valid JSON: %v", err)
	}
	if manifests.Manifests != chatbotTestValidYAML {
		t.Errorf("manifest payload mismatch:\ngot:  %q\nwant: %q", manifests.Manifests, chatbotTestValidYAML)
	}
	if strings.Contains(manifests.Manifests, `\n`) {
		t.Errorf("manifest payload contains literal \\n escape: %q", manifests.Manifests)
	}

	if last := frames[len(frames)-1]; last.Event != "" || last.Data != "[DONE]" {
		t.Errorf("terminal frame = %+v, want unnamed [DONE]", last)
	}
}

func TestPostChatbotChat_EmitsErrorEventJSONOnLLMFailure(t *testing.T) {
	t.Parallel()

	mockOpenAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "upstream boom", http.StatusInternalServerError)
	}))
	defer mockOpenAI.Close()

	server := newChatbotTestServer(t, testSecretWithEndpoint("sk-test-key", mockOpenAI.URL), chatbotTestGatewayClass())

	body := []byte(`{"prompt": "hello"}`)
	recorder := performRequestWithBody(t, server, http.MethodPost, "/v1/chatbot/chat", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200 SSE response, got %d", recorder.Code)
	}

	frames := parseSSEFrames(t, recorder.Body.String())
	if len(frames) != 1 {
		t.Fatalf("expected 1 error frame, got %d: %s", len(frames), recorder.Body.String())
	}
	if frames[0].Event != sseEventError {
		t.Fatalf("event = %q, want %q", frames[0].Event, sseEventError)
	}
	var payload sseErrorPayload
	if err := json.Unmarshal([]byte(frames[0].Data), &payload); err != nil {
		t.Fatalf("error frame is not valid JSON: %q: %v", frames[0].Data, err)
	}
	if !strings.Contains(payload.Error, "unexpected status 500") || !strings.Contains(payload.Error, "upstream boom") {
		t.Errorf("error payload = %q, want upstream status details", payload.Error)
	}
}

func TestPostChatbotChat_AutoCorrectionEmitsDocumentedEvents(t *testing.T) {
	t.Parallel()

	var calls int32
	mockOpenAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			writeMockOpenAIStream(w, []string{"```yaml\napiVersion: v1\nkind: [broken\n```"})
			return
		}
		writeMockOpenAIStream(w, []string{"```yaml\n" + chatbotTestValidYAML + "\n```"})
	}))
	defer mockOpenAI.Close()

	server := newChatbotTestServer(t, testSecretWithEndpoint("sk-test-key", mockOpenAI.URL), chatbotTestGatewayClass())

	body := []byte(`{"prompt": "create a gateway"}`)
	recorder := performRequestWithBody(t, server, http.MethodPost, "/v1/chatbot/chat", body)
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", recorder.Code, recorder.Body.String())
	}

	frames := parseSSEFrames(t, recorder.Body.String())
	var events []string
	for _, f := range frames {
		if f.Event != "" {
			events = append(events, f.Event)
		}
	}
	wantEvents := []string{
		sseEventDryRunStatus,
		sseEventManifests,
		sseEventCorrectionProgress,
		sseEventDryRunStatus,
		sseEventManifests,
	}
	if strings.Join(events, ",") != strings.Join(wantEvents, ",") {
		t.Fatalf("named events = %v, want %v (body: %s)", events, wantEvents, recorder.Body.String())
	}

	for _, f := range frames {
		if f.Event == "" && f.Data != "[DONE]" {
			var p sseTokenPayload
			if err := json.Unmarshal([]byte(f.Data), &p); err != nil {
				t.Errorf("token frame is not valid JSON: %q: %v", f.Data, err)
			}
		}
	}
	if last := frames[len(frames)-1]; last.Event != "" || last.Data != "[DONE]" {
		t.Errorf("terminal frame = %+v, want unnamed [DONE]", last)
	}
}
