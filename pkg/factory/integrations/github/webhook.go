package github

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// Webhook errors, each with the status the handler answers.
var (
	ErrBadSignature    = errors.New("github webhook: missing or invalid X-Hub-Signature-256") // 401
	ErrPayloadTooLarge = errors.New("github webhook: body over 25 MiB")                       // 413
	ErrNoDeliveryID    = errors.New("github webhook: missing X-GitHub-Delivery")              // 422
)

// MaxWebhookBytes is GitHub's payload cap.
const MaxWebhookBytes = 25 << 20

// VerifySignature checks header (the X-Hub-Signature-256 value,
// "sha256=<hex>") against the HMAC-SHA256 of the raw body under secret, in
// constant time. The legacy SHA-1 header is never accepted.
func VerifySignature(secret, body []byte, header string) error {
	if len(secret) == 0 {
		return errors.New("github webhook: no secret configured")
	}
	hexSig, ok := strings.CutPrefix(header, "sha256=")
	if !ok {
		return ErrBadSignature
	}
	got, err := hex.DecodeString(hexSig)
	if err != nil {
		return ErrBadSignature
	}
	m := hmac.New(sha256.New, secret)
	m.Write(body)
	if !hmac.Equal(got, m.Sum(nil)) {
		return ErrBadSignature
	}
	return nil
}

// Sign returns the X-Hub-Signature-256 value for body (tests and fakes).
func Sign(secret, body []byte) string {
	m := hmac.New(sha256.New, secret)
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

// Delivery is a verified webhook delivery. Treat it as a hint: re-read the
// state from the API before acting on it.
type Delivery struct {
	ID             string // X-GitHub-Delivery: the dedup key
	Event          string // X-GitHub-Event
	Action         string
	InstallationID int64
	Repository     string // owner/name
	Body           []byte // the raw, verified body
}

// ReadWebhook reads and verifies one delivery from r: the size cap first,
// then the signature on the raw body, then the delivery id. Errors map to
// statuses with WebhookStatus.
func ReadWebhook(r *http.Request, secret []byte) (*Delivery, error) {
	if r.ContentLength > MaxWebhookBytes {
		return nil, ErrPayloadTooLarge
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, MaxWebhookBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > MaxWebhookBytes {
		return nil, ErrPayloadTooLarge
	}
	if err := VerifySignature(secret, body, r.Header.Get("X-Hub-Signature-256")); err != nil {
		return nil, err
	}
	d := &Delivery{ID: r.Header.Get("X-GitHub-Delivery"), Event: r.Header.Get("X-GitHub-Event"), Body: body}
	if d.ID == "" {
		return nil, ErrNoDeliveryID
	}
	var env struct {
		Action       string `json:"action"`
		Installation struct {
			ID int64 `json:"id"`
		} `json:"installation"`
		Repository struct {
			FullName string `json:"full_name"`
		} `json:"repository"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, fmt.Errorf("github webhook: body is not JSON: %w", err)
	}
	d.Action, d.InstallationID, d.Repository = env.Action, env.Installation.ID, env.Repository.FullName
	return d, nil
}

// WebhookStatus is the HTTP status for a ReadWebhook error.
func WebhookStatus(err error) int {
	switch {
	case err == nil:
		return http.StatusAccepted
	case errors.Is(err, ErrPayloadTooLarge):
		return http.StatusRequestEntityTooLarge
	case errors.Is(err, ErrBadSignature):
		return http.StatusUnauthorized
	case errors.Is(err, ErrNoDeliveryID):
		return http.StatusUnprocessableEntity
	default:
		return http.StatusBadRequest
	}
}

// WebhookHandler verifies each delivery and hands it to fn, answering 202
// (receive fast, process later: fn should store and queue, not process).
// An error from fn answers 500 so GitHub's redelivery can be used.
func WebhookHandler(secret []byte, fn func(*http.Request, *Delivery) error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		d, err := ReadWebhook(r, secret)
		if err != nil {
			http.Error(w, err.Error(), WebhookStatus(err))
			return
		}
		if err := fn(r, d); err != nil {
			http.Error(w, "delivery not stored", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
}
