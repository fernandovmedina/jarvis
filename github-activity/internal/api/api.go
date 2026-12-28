// Package api is the public, read-only side.
package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/fernandovmedina/jarvis/github-activity/internal/store"
)

const (
	defaultLimit = 20
	maxLimit     = 50
)

// Checked here so a bad cursor is a 400 and not a Postgres cast error.
var uuid = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// Lister is what the handler needs from the store. Tests use a fake.
type Lister interface {
	List(ctx context.Context, before *store.Cursor, limit int) ([]store.Row, error)
}

type Handler struct {
	Store Lister
	Log   *slog.Logger
}

type page struct {
	Items []store.Row `json:"items"`
	// Null on the last page.
	NextCursor *string `json:"next_cursor"`
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := defaultLimit
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxLimit {
			fail(w, http.StatusBadRequest, "limit must be between 1 and 50")
			return
		}
		limit = n
	}
	var before *store.Cursor
	if v := q.Get("before"); v != "" {
		c, ok := decode(v)
		if !ok {
			fail(w, http.StatusBadRequest, "invalid cursor")
			return
		}
		before = c
	}

	// Ask for one extra row to know if there is another page without a COUNT.
	rows, err := h.Store.List(r.Context(), before, limit+1)
	if err != nil {
		h.Log.Error("list failed", "reason", err.Error())
		fail(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	out := page{Items: rows}
	if len(rows) > limit {
		out.Items = rows[:limit]
		next := encode(rows[limit-1])
		out.NextCursor = &next
	}
	// A nil slice encodes as null, and the frontend expects an array.
	if out.Items == nil {
		out.Items = []store.Row{}
	}
	// 30 seconds still feels live and takes most of the repeated traffic.
	w.Header().Set("Cache-Control", "public, max-age=30")
	write(w, http.StatusOK, out)
}

// The cursor is just "timestamp|id". Base64 keeps it URL-safe and hints that
// clients shouldn't build their own.
func encode(r store.Row) string {
	return base64.RawURLEncoding.EncodeToString([]byte(r.Timestamp.Format(time.RFC3339Nano) + "|" + r.ID))
}

func decode(s string) (*store.Cursor, bool) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, false
	}
	ts, id, ok := strings.Cut(string(b), "|")
	t, err := time.Parse(time.RFC3339Nano, ts)
	if !ok || err != nil || !uuid.MatchString(id) {
		return nil, false
	}
	return &store.Cursor{Time: t, ID: id}, true
}

// Errors must not be cached, or a short outage would outlive itself.
func fail(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Cache-Control", "no-store")
	write(w, code, map[string]string{"error": msg})
}

func write(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
