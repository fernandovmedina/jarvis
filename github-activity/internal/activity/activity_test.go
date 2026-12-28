package activity

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

const sha = "a12bc34a12bc34a12bc34a12bc34a12bc34a12bc"

func newSanitizer() *Sanitizer {
	s := NewSanitizer([]string{"Owner"})
	s.now = func() time.Time { return time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC) }
	return s
}

// Anything that must not survive sanitizing is marked with LEAK, so the tests only
// have to search for that word.
func repo(private bool) map[string]any {
	vis := "public"
	if private {
		vis = "private"
	}
	return map[string]any{"id": 42, "full_name": "owner/LEAK-repo", "name": "LEAK-repo", "private": private, "visibility": vis,
		"html_url": "https://github.com/owner/LEAK-repo", "description": "LEAK-description"}
}

func commit(msg string) map[string]any {
	return map[string]any{"id": sha, "message": msg, "timestamp": "2026-12-26T14:30:00-06:00", "distinct": true,
		"url": "https://evil.example/LEAK", "author": map[string]any{"username": "owner", "email": "LEAK@example.com", "name": "LEAK"},
		"added": []string{"LEAK.go"}}
}

func push(private bool, commits ...map[string]any) map[string]any {
	return map[string]any{"ref": "refs/heads/LEAK-branch", "repository": repo(private), "sender": map[string]any{"login": "owner"}, "commits": commits,
		"compare": "https://github.com/LEAK"}
}

func pull(private bool, action string, merged bool) map[string]any {
	t := "2026-12-26T20:30:00Z"
	return map[string]any{"action": action, "repository": repo(private), "sender": map[string]any{"login": "OWNER"},
		"pull_request": map[string]any{"number": 7, "title": "LEAK-title", "body": "LEAK-body", "merged": merged,
			"created_at": t, "updated_at": t, "closed_at": t, "merged_at": t, "head": map[string]any{"ref": "LEAK-head"}}}
}

func run(t *testing.T, event string, payload any) Result {
	t.Helper()
	b, _ := json.Marshal(payload)
	res, err := newSanitizer().Sanitize(event, b)
	if err != nil {
		t.Fatalf("%s: %v", event, err)
	}
	return res
}

func TestPrivateItemsCarryNothing(t *testing.T) {
	results := []Result{run(t, "push", push(true, commit("LEAK-message"), commit("LEAK-second")))}
	for _, a := range []string{"opened", "reopened", "closed"} {
		results = append(results, run(t, "pull_request", pull(true, a, a == "closed")))
	}
	n := 0
	for _, r := range results {
		for _, it := range r.Items {
			n++
			b, _ := json.Marshal(it)
			if s := string(b); strings.Contains(s, "LEAK") || strings.Contains(s, sha[:7]) || strings.Contains(strings.ToLower(s), "owner") {
				t.Errorf("private item leaks: %s", s)
			}
			want := Item{Type: it.Type, Action: it.Action, Visibility: Private, Repository: PrivateRepository, OccurredAt: it.OccurredAt}
			if it != want {
				t.Errorf("private item has details: %+v", it)
			}
		}
	}
	if n != 5 {
		t.Fatalf("got %d items, want 5", n)
	}
}

func TestVisibilityFailsClosed(t *testing.T) {
	// Enterprise "internal" repositories can come with private=false.
	internal := repo(false)
	internal["visibility"] = "internal"
	p := push(false, commit("LEAK"))
	p["repository"] = internal
	if it := run(t, "push", p).Items[0]; it.Visibility != Private || it.Message != nil {
		t.Errorf("internal repository treated as public: %+v", it)
	}

	missing := repo(false)
	delete(missing, "private")
	for name, r := range map[string]any{"no private flag": missing, "no repository": nil} {
		p["repository"] = r
		b, _ := json.Marshal(p)
		if _, err := newSanitizer().Sanitize("push", b); !errors.Is(err, ErrInvalid) || strings.Contains(err.Error(), "LEAK") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestPublicCommit(t *testing.T) {
	// A bidi override and an escape code, both of which could mess up the page.
	it := run(t, "push", push(false, commit("feat: add\u202e timeline\x1b[31m\n\nLong body"))).Items[0]
	if *it.Message != "feat: add timeline[31m" || *it.SHA != "a12bc34" || it.Repository != "owner/LEAK-repo" ||
		*it.URL != "https://github.com/owner/LEAK-repo/commit/"+sha || !it.OccurredAt.Equal(time.Date(2026, 12, 26, 20, 30, 0, 0, time.UTC)) {
		t.Errorf("unexpected item: %+v message=%q url=%q", it, *it.Message, *it.URL)
	}
	it = run(t, "push", push(false, commit(strings.Repeat("ñ", 500)))).Items[0]
	if n := len([]rune(*it.Message)); n != 200 {
		t.Errorf("message has %d characters", n)
	}
}

func TestPushSkips(t *testing.T) {
	repeated := commit("x")
	repeated["distinct"] = false
	other := commit("x")
	other["author"] = map[string]any{"username": "someone-else"}
	tag := push(false, commit("x"))
	tag["ref"] = "refs/tags/v1"
	deleted := push(false, commit("x"))
	deleted["deleted"] = true
	for name, p := range map[string]map[string]any{
		"already pushed": push(false, repeated), "other author": push(false, other), "tag": tag, "deleted": deleted,
		"merge": push(false, commit("Merge pull request #1 from a/b"), commit("Merge branch 'dev' into main")),
	} {
		if res := run(t, "push", p); len(res.Items) != 0 {
			t.Errorf("%s: got %d items", name, len(res.Items))
		}
	}
	unlinked := commit("x")
	unlinked["author"] = map[string]any{"name": "Owner"}
	if res := run(t, "push", push(false, unlinked)); len(res.Items) != 1 {
		t.Error("commit with an unlinked email was dropped")
	}
}

func TestFutureTimestampIsClamped(t *testing.T) {
	c := commit("x")
	c["timestamp"] = "2099-01-01T00:00:00Z"
	if at := run(t, "push", push(false, c)).Items[0].OccurredAt; at.Year() != 2026 {
		t.Errorf("occurred at %v", at)
	}
}

func TestPullRequestActions(t *testing.T) {
	for _, tc := range []struct {
		action string
		merged bool
		want   string
	}{{"opened", false, "opened"}, {"reopened", false, "reopened"}, {"closed", false, "closed"}, {"closed", true, "merged"},
		{"edited", false, ""}, {"synchronize", false, ""}} {
		res := run(t, "pull_request", pull(false, tc.action, tc.merged))
		if tc.want == "" {
			if len(res.Items) != 0 {
				t.Errorf("%s created an entry", tc.action)
			}
			continue
		}
		if it := res.Items[0]; *it.Action != tc.want || *it.PRNumber != 7 || *it.URL != "https://github.com/owner/LEAK-repo/pull/7" {
			t.Errorf("%s: %+v", tc.action, it)
		}
	}
	p := pull(false, "opened", false)
	p["sender"] = map[string]any{"login": "dependabot[bot]"}
	if len(run(t, "pull_request", p).Items) != 0 {
		t.Error("bot activity was stored")
	}
}

func TestRepositoryEvents(t *testing.T) {
	for action, want := range map[string]bool{"privatized": true, "deleted": true, "renamed": false, "publicized": false} {
		res := run(t, "repository", map[string]any{"action": action, "repository": repo(action == "privatized")})
		if (res.RedactRepositoryID != nil) != want || len(res.Items) != 0 {
			t.Errorf("%s: %+v", action, res)
		}
	}
}
