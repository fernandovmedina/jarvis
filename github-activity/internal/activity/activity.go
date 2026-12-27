// Package activity turns GitHub webhook payloads into the only records this
// system stores. It is the privacy boundary: nothing outside this package sees
// a payload, and private events are built from scratch out of constants, a
// validated action and a timestamp, never by removing fields from the original.
package activity

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
)

const (
	TypeCommit      = "commit"
	TypePullRequest = "pull_request"

	Public  = "public"
	Private = "private"

	// PrivateRepository replaces the name of every private repository.
	PrivateRepository = "Private repository"

	maxTextRunes = 200
	maxCommits   = 100
)

// ErrInvalid means the payload lacks something needed to classify it safely.
// Its text never contains payload content, so it can be logged.
var ErrInvalid = errors.New("invalid payload")

// Item is one feed entry. For private items every pointer except Action is nil.
type Item struct {
	Type         string
	Action       *string
	Visibility   string
	Repository   string
	RepositoryID *int64
	Message      *string
	Title        *string
	SHA          *string
	PRNumber     *int
	URL          *string
	OccurredAt   time.Time
}

// Result is what an event asks the store to do.
type Result struct {
	Items []Item
	// RedactRepositoryID is set when a public repository stopped being public.
	RedactRepositoryID *int64
}

type repository struct {
	ID         int64  `json:"id"`
	FullName   string `json:"full_name"`
	Private    *bool  `json:"private"`
	Visibility string `json:"visibility"`
}

type account struct {
	Login string `json:"login"`
}

type pushPayload struct {
	Ref        string      `json:"ref"`
	Deleted    bool        `json:"deleted"`
	Repository *repository `json:"repository"`
	Sender     account     `json:"sender"`
	Commits    []struct {
		ID        string `json:"id"`
		Message   string `json:"message"`
		Timestamp string `json:"timestamp"`
		Distinct  bool   `json:"distinct"`
		Author    struct {
			Username string `json:"username"`
		} `json:"author"`
	} `json:"commits"`
}

type pullRequestPayload struct {
	Action      string      `json:"action"`
	Repository  *repository `json:"repository"`
	Sender      account     `json:"sender"`
	PullRequest *struct {
		Number    int        `json:"number"`
		Title     string     `json:"title"`
		Merged    bool       `json:"merged"`
		CreatedAt *time.Time `json:"created_at"`
		UpdatedAt *time.Time `json:"updated_at"`
		ClosedAt  *time.Time `json:"closed_at"`
		MergedAt  *time.Time `json:"merged_at"`
	} `json:"pull_request"`
}

type repositoryPayload struct {
	Action     string      `json:"action"`
	Repository *repository `json:"repository"`
}

var (
	repoName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]+$`)
	fullSHA  = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
	// Merges already appear as merged pull requests.
	mergeCommit = regexp.MustCompile(`^Merge (pull request|branch|branches|remote-tracking branch|tag|commit) `)
)

// Sanitizer builds feed entries for the activity of the given accounts.
type Sanitizer struct {
	logins map[string]bool
	now    func() time.Time
}

func NewSanitizer(logins []string) *Sanitizer {
	m := make(map[string]bool, len(logins))
	for _, l := range logins {
		if l = strings.ToLower(strings.TrimSpace(l)); l != "" {
			m[l] = true
		}
	}
	return &Sanitizer{logins: m, now: time.Now}
}

// Supported reports whether an X-GitHub-Event value is handled.
func Supported(event string) bool {
	return event == "push" || event == "pull_request" || event == "repository"
}

// Sanitize parses a payload whose signature was already verified.
func (s *Sanitizer) Sanitize(event string, body []byte) (Result, error) {
	switch event {
	case "push":
		return s.push(body)
	case "pull_request":
		return s.pullRequest(body)
	case "repository":
		return s.repository(body)
	}
	return Result{}, fmt.Errorf("%w: unsupported event", ErrInvalid)
}

// isPublic fails closed: a repository counts as public only when the payload
// says so and nothing in it disagrees.
func isPublic(r *repository) (bool, error) {
	if r == nil || r.Private == nil {
		return false, fmt.Errorf("%w: no repository visibility", ErrInvalid)
	}
	if *r.Private || (r.Visibility != "" && r.Visibility != Public) {
		return false, nil
	}
	if r.ID <= 0 || !repoName.MatchString(r.FullName) {
		return false, fmt.Errorf("%w: malformed repository", ErrInvalid)
	}
	return true, nil
}

// privateItem is the only constructor for private entries. Its parameters are
// the complete list of what may survive from a private event.
func privateItem(kind string, action *string, at time.Time) Item {
	return Item{Type: kind, Action: action, Visibility: Private, Repository: PrivateRepository, OccurredAt: at}
}

func publicItem(kind string, action *string, r *repository, at time.Time) Item {
	id := r.ID
	return Item{Type: kind, Action: action, Visibility: Public, Repository: r.FullName, RepositoryID: &id, OccurredAt: at}
}

func (s *Sanitizer) push(body []byte) (Result, error) {
	var p pushPayload
	if json.Unmarshal(body, &p) != nil {
		return Result{}, fmt.Errorf("%w: malformed JSON", ErrInvalid)
	}
	public, err := isPublic(p.Repository)
	if err != nil {
		return Result{}, err
	}
	if p.Deleted || !strings.HasPrefix(p.Ref, "refs/heads/") {
		return Result{}, nil
	}

	commits := p.Commits
	if len(commits) > maxCommits {
		commits = commits[len(commits)-maxCommits:]
	}
	var res Result
	for _, c := range commits {
		// distinct is false when the commit was already pushed to another
		// branch, which happens on every promotion from dev to main.
		if !c.Distinct || mergeCommit.MatchString(c.Message) {
			continue
		}
		author := c.Author.Username
		if author == "" { // The commit email is not linked to an account.
			author = p.Sender.Login
		}
		if !s.logins[strings.ToLower(author)] {
			continue
		}
		at, err := time.Parse(time.RFC3339, c.Timestamp)
		if err != nil {
			return Result{}, fmt.Errorf("%w: malformed commit timestamp", ErrInvalid)
		}
		at = s.clamp(at)
		if !public {
			res.Items = append(res.Items, privateItem(TypeCommit, nil, at))
			continue
		}
		if !fullSHA.MatchString(c.ID) {
			return Result{}, fmt.Errorf("%w: malformed commit id", ErrInvalid)
		}
		item := publicItem(TypeCommit, nil, p.Repository, at)
		item.Message = ptr(firstLine(c.Message))
		item.SHA = ptr(c.ID[:7])
		item.URL = ptr("https://github.com/" + p.Repository.FullName + "/commit/" + c.ID)
		res.Items = append(res.Items, item)
	}
	return res, nil
}

func (s *Sanitizer) pullRequest(body []byte) (Result, error) {
	var p pullRequestPayload
	if json.Unmarshal(body, &p) != nil {
		return Result{}, fmt.Errorf("%w: malformed JSON", ErrInvalid)
	}
	public, err := isPublic(p.Repository)
	if err != nil {
		return Result{}, err
	}
	if p.PullRequest == nil {
		return Result{}, fmt.Errorf("%w: no pull request", ErrInvalid)
	}
	pr := p.PullRequest

	var action string
	var at *time.Time
	switch p.Action {
	case "opened":
		action, at = "opened", pr.CreatedAt
	case "reopened":
		action, at = "reopened", pr.UpdatedAt
	case "closed":
		action, at = "closed", pr.ClosedAt
		if pr.Merged {
			action, at = "merged", pr.MergedAt
		}
	default: // edited, synchronize, labeled... are noise in a timeline.
		return Result{}, nil
	}
	if !s.logins[strings.ToLower(p.Sender.Login)] {
		return Result{}, nil
	}
	if at == nil {
		return Result{}, fmt.Errorf("%w: no pull request timestamp", ErrInvalid)
	}
	when := s.clamp(*at)
	if !public {
		return Result{Items: []Item{privateItem(TypePullRequest, &action, when)}}, nil
	}
	if pr.Number <= 0 {
		return Result{}, fmt.Errorf("%w: malformed pull request number", ErrInvalid)
	}
	item := publicItem(TypePullRequest, &action, p.Repository, when)
	item.Title = ptr(firstLine(pr.Title))
	item.PRNumber = ptr(pr.Number)
	item.URL = ptr(fmt.Sprintf("https://github.com/%s/pull/%d", p.Repository.FullName, pr.Number))
	return Result{Items: []Item{item}}, nil
}

// repository hides entries that were stored while a repository was public.
func (s *Sanitizer) repository(body []byte) (Result, error) {
	var p repositoryPayload
	if json.Unmarshal(body, &p) != nil {
		return Result{}, fmt.Errorf("%w: malformed JSON", ErrInvalid)
	}
	if p.Action != "privatized" && p.Action != "deleted" {
		return Result{}, nil
	}
	if p.Repository == nil || p.Repository.ID <= 0 {
		return Result{}, fmt.Errorf("%w: malformed repository", ErrInvalid)
	}
	return Result{RedactRepositoryID: &p.Repository.ID}, nil
}

// clamp keeps a wrong clock from pinning an entry to the top of the feed.
func (s *Sanitizer) clamp(t time.Time) time.Time {
	if now := s.now(); t.After(now) {
		t = now
	}
	return t.UTC().Truncate(time.Second)
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	s = strings.Map(func(r rune) rune {
		// Cf covers bidi overrides and zero-width characters.
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > maxTextRunes {
		s = strings.TrimSpace(string(r[:maxTextRunes-1])) + "…"
	}
	return s
}

func ptr[T any](v T) *T { return &v }
