package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fernandovmedina/jarvis/github-activity/internal/activity"
)

const (
	secret  = "It's a Secret to Everybody"
	private = `{"ref":"refs/heads/LEAK","repository":{"id":1,"full_name":"owner/LEAK","private":true},"sender":{"login":"owner"},
	  "commits":[{"id":"LEAK","message":"LEAK","timestamp":"2026-01-01T00:00:00Z","distinct":true,"author":{"username":"owner"}}]}`
)

type fakeStore struct {
	calls int
	last  activity.Result
	err   error
}

func (f *fakeStore) Save(_ context.Context, _ string, r activity.Result) error {
	f.calls++
	f.last = r
	return f.err
}

func sign(body string) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(body))
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

// send makes a valid signed request. edit can then break one header at a time.
func send(st *fakeStore, body string, edit func(http.Header)) (*httptest.ResponseRecorder, string) {
	var logs bytes.Buffer
	h := &Handler{Secret: []byte(secret), Sanitizer: activity.NewSanitizer([]string{"owner"}), Store: st, Log: slog.New(slog.NewJSONHandler(&logs, nil))}
	r := httptest.NewRequest("POST", "/webhooks/github", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-GitHub-Event", "push")
	r.Header.Set("X-GitHub-Delivery", "72d3162e-cc78-11e3-81ab-4c9367dc0958")
	r.Header.Set("X-Hub-Signature-256", sign(body))
	if edit != nil {
		edit(r.Header)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w, logs.String()
}

// The example from GitHub's documentation.
func TestSignatureVector(t *testing.T) {
	if !validSignature([]byte(secret), []byte("Hello, World!"), "sha256=757107ea0eb2509fc211221cce984b8a37570b6d7586c22c46f4379c8b043e17") {
		t.Error("GitHub's own test vector was rejected")
	}
}

func TestRequests(t *testing.T) {
	set := func(k, v string) func(http.Header) { return func(h http.Header) { h.Set(k, v) } }
	for name, tc := range map[string]struct {
		body string
		edit func(http.Header)
		code int
		save int
	}{
		"valid":             {private, nil, 202, 1},
		"no signature":      {private, func(h http.Header) { h.Del("X-Hub-Signature-256") }, 401, 0},
		"wrong signature":   {private, set("X-Hub-Signature-256", sign(private+" ")), 401, 0},
		"sha1 signature":    {private, set("X-Hub-Signature-256", "sha1=abcd"), 401, 0},
		"ping":              {`{}`, set("X-GitHub-Event", "ping"), 204, 0},
		"unsupported event": {private, set("X-GitHub-Event", "issues"), 400, 0},
		"no delivery":       {private, set("X-GitHub-Delivery", ""), 400, 0},
		"form encoded":      {private, set("Content-Type", "application/x-www-form-urlencoded"), 415, 0},
		"bad JSON":          {`{"LEAK`, nil, 422, 0},
		"too large":         {strings.Repeat("x", maxBody+1), nil, 413, 0},
	} {
		st := &fakeStore{}
		w, logs := send(st, tc.body, tc.edit)
		if w.Code != tc.code || st.calls != tc.save {
			t.Errorf("%s: code %d, %d saves", name, w.Code, st.calls)
		}
		if strings.Contains(logs+w.Body.String(), "LEAK") {
			t.Errorf("%s: payload content in logs or response: %s %s", name, logs, w.Body)
		}
	}
}

func TestStoreFailureAsksForRetry(t *testing.T) {
	if w, _ := send(&fakeStore{err: errors.New("down")}, private, nil); w.Code != http.StatusServiceUnavailable {
		t.Errorf("code %d", w.Code)
	}
}
