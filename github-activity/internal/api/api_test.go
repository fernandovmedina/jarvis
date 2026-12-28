package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/fernandovmedina/jarvis/github-activity/internal/store"
)

type fakeLister struct {
	rows   []store.Row
	err    error
	before *store.Cursor
}

func (f *fakeLister) List(_ context.Context, b *store.Cursor, limit int) ([]store.Row, error) {
	f.before = b
	return f.rows[:min(limit, len(f.rows))], f.err
}

func get(f *fakeLister, url string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	(&Handler{Store: f, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}).ServeHTTP(w, httptest.NewRequest("GET", url, nil))
	return w
}

func TestPages(t *testing.T) {
	// Same timestamp on both rows, so the cursor has to carry the id too.
	at := time.Date(2026, 12, 26, 20, 30, 0, 0, time.UTC)
	f := &fakeLister{rows: []store.Row{{ID: "11111111-1111-1111-1111-111111111111", Timestamp: at}, {ID: "22222222-2222-2222-2222-222222222222", Timestamp: at}}}
	var p page
	_ = json.Unmarshal(get(f, "/v1/activity?limit=1").Body.Bytes(), &p)
	if len(p.Items) != 1 || p.NextCursor == nil {
		t.Fatalf("page: %+v", p)
	}
	if w := get(f, "/v1/activity?before="+*p.NextCursor); w.Code != 200 || f.before == nil || f.before.ID != f.rows[0].ID || !f.before.Time.Equal(at) {
		t.Errorf("cursor did not round trip: %+v", f.before)
	}
}

func TestEmptyAndErrors(t *testing.T) {
	if got := get(&fakeLister{}, "/v1/activity").Body.String(); got != "{\"items\":[],\"next_cursor\":null}\n" {
		t.Errorf("empty feed: %s", got)
	}
	for _, q := range []string{"limit=0", "limit=51", "limit=x", "before=x", "before=%27%20OR%201=1"} {
		if w := get(&fakeLister{}, "/v1/activity?"+q); w.Code != 400 {
			t.Errorf("%s: code %d", q, w.Code)
		}
	}
	if w := get(&fakeLister{err: errors.New("down")}, "/v1/activity"); w.Code != 503 || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("failure: %d %v", w.Code, w.Header())
	}
}
