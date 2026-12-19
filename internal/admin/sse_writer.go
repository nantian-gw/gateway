package admin

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

const (
	sseEventError              = "error"
	sseEventManifests          = "manifests"
	sseEventDryRunStatus       = "dry_run_status"
	sseEventCorrectionProgress = "correction_progress"
	sseEventCorrectionError    = "correction_error"
	sseEventCorrectionFailed   = "correction_failed"
)

type sseTokenPayload struct {
	Text string `json:"text"`
}

type sseManifestsPayload struct {
	Manifests string `json:"manifests"`
}

type sseDryRunStatusPayload struct {
	Success   bool   `json:"success"`
	Corrected bool   `json:"corrected"`
	Error     string `json:"error,omitempty"`
}

type sseCorrectionProgressPayload struct {
	Attempt    int `json:"attempt"`
	MaxRetries int `json:"maxRetries"`
}

type sseErrorPayload struct {
	Error string `json:"error"`
}

var errSSEStreamClosed = errors.New("sse: stream closed after write failure")

// sseWriter emits Server-Sent Events with JSON-encoded payloads. Every JSON
// payload is marshaled into a single data line so raw newlines from model or
// YAML content cannot break framing or inject additional events.
type sseWriter struct {
	w       http.ResponseWriter
	flusher http.Flusher
	failed  bool
}

func newSSEWriter(w http.ResponseWriter) (*sseWriter, bool) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		return nil, false
	}
	return &sseWriter{w: w, flusher: flusher}, true
}

func (s *sseWriter) writeJSON(event string, payload any) error {
	if s.failed {
		return errSSEStreamClosed
	}
	if strings.ContainsAny(event, "\r\n") {
		return errors.New("sse: event name contains a newline")
	}
	data, err := json.Marshal(payload)
	if err != nil {
		s.failed = true
		return err
	}

	var frame strings.Builder
	if event != "" {
		frame.WriteString("event: ")
		frame.WriteString(event)
		frame.WriteByte('\n')
	}
	frame.WriteString("data: ")
	frame.Write(data)
	frame.WriteString("\n\n")

	if _, err := io.WriteString(s.w, frame.String()); err != nil {
		s.failed = true
		return err
	}
	s.flusher.Flush()
	return nil
}

func (s *sseWriter) writeDone() error {
	if s.failed {
		return errSSEStreamClosed
	}
	if _, err := io.WriteString(s.w, "data: [DONE]\n\n"); err != nil {
		s.failed = true
		return err
	}
	s.flusher.Flush()
	return nil
}
