package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// maxBodyBytes caps request bodies read whole (webhooks, hooks, triggers).
const maxBodyBytes = 1 << 20

// sseWriter writes Server-Sent Events frames ("data: <json>\n\n").
type sseWriter struct {
	w       http.ResponseWriter
	flusher http.Flusher
}

// newSSEWriter sets the SSE headers, sends them and returns a writer.
func newSSEWriter(w http.ResponseWriter) *sseWriter {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	sw := &sseWriter{w: w}
	sw.flusher, _ = w.(http.Flusher)
	sw.flush()
	return sw
}

func (sw *sseWriter) flush() {
	if sw.flusher != nil {
		sw.flusher.Flush()
	}
}

// send writes one JSON frame.
func (sw *sseWriter) send(payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		data, _ = json.Marshal(map[string]string{"type": "error", "error": "encode event: " + err.Error()})
	}
	fmt.Fprintf(sw.w, "data: %s\n\n", data)
	sw.flush()
}

// done writes the "data: [DONE]" terminator.
func (sw *sseWriter) done() {
	fmt.Fprint(sw.w, "data: [DONE]\n\n")
	sw.flush()
}

// decodeOptionalJSON decodes a JSON body into v; an empty body is not an error.
func decodeOptionalJSON(r *http.Request, v any) error {
	if r.Body == nil {
		return nil
	}
	err := json.NewDecoder(r.Body).Decode(v)
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

// readBody reads at most maxBodyBytes of the request body.
func readBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	if r.Body == nil {
		return nil, nil
	}
	defer r.Body.Close()
	return io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
}
