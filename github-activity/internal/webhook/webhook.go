// Package webhook receives GitHub deliveries.
package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"regexp"
	"strings"

	"github.com/fernandovmedina/jarvis/github-activity/internal/activity"
)

const maxBody = 5 << 20

var deliveryID = regexp.MustCompile(`^[0-9A-Za-z-]{1,64}$`)

// Store saves sanitized results. A delivery that was already saved is a no-op.
type Store interface {
	Save(ctx context.Context, delivery string, res activity.Result) error
}

type Handler struct {
	Secret    []byte
	Sanitizer *activity.Sanitizer
	Store     Store
	Log       *slog.Logger
}

// ServeHTTP answers only once the sanitized rows are committed, so a 2xx means
// the event is safe and there is no queue of raw payloads to protect. Logs
// carry the event type and delivery id, never anything from the body.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "cannot read body", http.StatusBadRequest)
		return
	}
	if !validSignature(h.Secret, body, r.Header.Get("X-Hub-Signature-256")) {
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}

	event, delivery := r.Header.Get("X-GitHub-Event"), r.Header.Get("X-GitHub-Delivery")
	if !deliveryID.MatchString(delivery) {
		http.Error(w, "invalid delivery id", http.StatusBadRequest)
		return
	}
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/json" {
		http.Error(w, "content type must be application/json", http.StatusUnsupportedMediaType)
		return
	}
	if event == "ping" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !activity.Supported(event) {
		http.Error(w, "unsupported event", http.StatusBadRequest)
		return
	}

	log := h.Log.With("event", event, "delivery", delivery)
	res, err := h.Sanitizer.Sanitize(event, body)
	if err != nil {
		log.Warn("rejected", "reason", err.Error())
		http.Error(w, "invalid payload", http.StatusUnprocessableEntity)
		return
	}
	if len(res.Items) == 0 && res.RedactRepositoryID == nil {
		log.Info("nothing to store")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err := h.Store.Save(r.Context(), delivery, res); err != nil {
		log.Error("store failed", "reason", err.Error())
		http.Error(w, "try again later", http.StatusServiceUnavailable)
		return
	}
	log.Info("accepted", "items", len(res.Items), "redaction", res.RedactRepositoryID != nil)
	w.WriteHeader(http.StatusAccepted)
}

func validSignature(secret, body []byte, header string) bool {
	hexSum, ok := strings.CutPrefix(header, "sha256=")
	if !ok || len(secret) == 0 {
		return false
	}
	got, err := hex.DecodeString(hexSum)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	return hmac.Equal(got, mac.Sum(nil))
}
