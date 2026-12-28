package store

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fernandovmedina/jarvis/github-activity/internal/activity"
)

func pool(t *testing.T, env string) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv(env)
	if url == "" {
		t.Skipf("%s is not set; run scripts/test.sh", env)
	}
	p, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

// Runs against an empty, migrated database, with the same roles as production.
func TestDatabase(t *testing.T) {
	ctx := context.Background()
	w, r := Writer{pool(t, "TEST_WRITER_URL")}, Reader{pool(t, "TEST_READER_URL")}
	s := activity.NewSanitizer([]string{"owner"})
	save := func(delivery, event, body string) {
		t.Helper()
		res, err := s.Sanitize(event, []byte(body))
		if err == nil {
			err = w.Save(ctx, delivery, res)
		}
		if err != nil {
			t.Fatalf("%s: %v", delivery, err)
		}
	}
	push := func(name, private, sha string) string {
		return strings.NewReplacer("NAME", name, "PRIV", private, "SHA", sha).Replace(`{"ref":"refs/heads/main",
		  "repository":{"id":9,"full_name":"owner/NAME","private":PRIV},"sender":{"login":"owner"},"commits":[
		  {"id":"SHA","message":"NAME one","timestamp":"2026-01-01T00:00:00Z","distinct":true,"author":{"username":"owner"}},
		  {"id":"SHA","message":"NAME two","timestamp":"2026-01-01T00:00:00Z","distinct":true,"author":{"username":"owner"}}]}`)
	}
	list := func() ([]Row, string) {
		t.Helper()
		rows, err := r.List(ctx, nil, 50)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(rows)
		return rows, string(b)
	}

	save("d1", "push", push("visible", "false", strings.Repeat("a", 40)))
	save("d1", "push", push("visible", "false", strings.Repeat("a", 40))) // redelivery
	save("d2", "push", push("SECRET", "true", strings.Repeat("b", 40)))
	rows, text := list()
	if len(rows) != 4 {
		t.Fatalf("got %d rows, want 4", len(rows))
	}
	if strings.Contains(text, "SECRET") || strings.Contains(text, "bbbbbbb") || !strings.Contains(text, "visible one") {
		t.Fatalf("unexpected feed: %s", text)
	}

	// All four rows share a timestamp, so paging depends on the tiebreak.
	seen, cursor := map[string]bool{}, (*Cursor)(nil)
	for range 4 {
		page, err := r.List(ctx, cursor, 1)
		if err != nil || len(page) != 1 || seen[page[0].ID] {
			t.Fatalf("paging: %v %v", page, err)
		}
		seen[page[0].ID] = true
		cursor = &Cursor{page[0].Timestamp, page[0].ID}
	}

	save("d3", "repository", `{"action":"privatized","repository":{"id":9}}`)
	if rows, text = list(); len(rows) != 4 || strings.Contains(text, "visible") || strings.Contains(text, "aaaaaaa") {
		t.Fatalf("privatized repository is still visible: %s", text)
	}

	// The database refuses what the code should never send.
	leak := "LEAK"
	err := w.Save(ctx, "d4", activity.Result{Items: []activity.Item{{Type: "commit", Visibility: "private",
		Repository: activity.PrivateRepository, Message: &leak, OccurredAt: time.Now()}}})
	if err == nil || strings.Contains(err.Error(), leak) {
		t.Errorf("private row with a message: %v", err)
	}
	// Each of these must fail with permission denied.
	for name, q := range map[string]func() error{
		"reader reads the table": func() error { _, e := r.Pool.Exec(ctx, "SELECT delivery_id FROM github_activity"); return e },
		"reader writes":          func() error { _, e := r.Pool.Exec(ctx, "DELETE FROM public_activity"); return e },
		"writer reads messages":  func() error { _, e := w.Pool.Exec(ctx, "SELECT message FROM github_activity"); return e },
		"writer deletes":         func() error { _, e := w.Pool.Exec(ctx, "DELETE FROM github_activity"); return e },
	} {
		if q() == nil {
			t.Errorf("%s: allowed", name)
		}
	}
}
