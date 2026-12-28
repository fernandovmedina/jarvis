// Package store is the PostgreSQL side. Writer and Reader connect with
// different roles; the reader's role can only select from the public view.
package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/fernandovmedina/jarvis/github-activity/internal/activity"
)

type Writer struct{ Pool *pgxpool.Pool }

// Save stores a delivery in one transaction. The (delivery_id, position) key
// makes GitHub redeliveries harmless.
func (w Writer) Save(ctx context.Context, delivery string, res activity.Result) error {
	err := pgx.BeginFunc(ctx, w.Pool, func(tx pgx.Tx) error {
		// Repository went private or was deleted: wipe the details but keep the
		// rows, so the timeline doesn't get holes.
		if id := res.RedactRepositoryID; id != nil {
			if _, err := tx.Exec(ctx, `
				UPDATE github_activity
				SET visibility = 'private', repository = $2, repository_id = NULL,
				    message = NULL, title = NULL, sha = NULL, pr_number = NULL, url = NULL
				WHERE repository_id = $1`, *id, activity.PrivateRepository); err != nil {
				return err
			}
		}
		// i is the position inside the delivery. It's stable because the same
		// payload always gives the same items in the same order.
		for i, it := range res.Items {
			if _, err := tx.Exec(ctx, `
				INSERT INTO github_activity
				  (delivery_id, position, type, action, visibility, repository, repository_id,
				   message, title, sha, pr_number, url, occurred_at)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
				ON CONFLICT DO NOTHING`,
				delivery, i, it.Type, it.Action, it.Visibility, it.Repository, it.RepositoryID,
				it.Message, it.Title, it.SHA, it.PRNumber, it.URL, it.OccurredAt); err != nil {
				return err
			}
		}
		return nil
	})
	return safe(err)
}

// Row is an entry as the public API returns it.
type Row struct {
	ID         string    `json:"id"`
	Type       string    `json:"type"`
	Action     *string   `json:"action"`
	Visibility string    `json:"visibility"`
	Repository string    `json:"repository"`
	Message    *string   `json:"message"`
	Title      *string   `json:"title"`
	SHA        *string   `json:"sha"`
	PRNumber   *int      `json:"pr"`
	URL        *string   `json:"url"`
	Timestamp  time.Time `json:"timestamp"`
}

type Reader struct{ Pool *pgxpool.Pool }

// Cursor points after the last row of a page.
type Cursor struct {
	Time time.Time
	ID   string
}

// List returns up to limit rows, newest first, with the id as tiebreak.
func (r Reader) List(ctx context.Context, before *Cursor, limit int) ([]Row, error) {
	// Nil parameters become NULL, so one query covers the first page and the rest.
	var at *time.Time
	var id *string
	if before != nil {
		at, id = &before.Time, &before.ID
	}
	// Keyset pagination: new entries arrive at the top all the time, and OFFSET
	// would repeat rows between pages.
	rows, err := r.Pool.Query(ctx, `
		SELECT id::text, type, action, visibility, repository, message, title, sha, pr_number, url, occurred_at
		FROM public_activity
		WHERE $1::timestamptz IS NULL OR (occurred_at, id) < ($1, $2::uuid)
		ORDER BY occurred_at DESC, id DESC
		LIMIT $3`, at, id, limit)
	if err != nil {
		return nil, safe(err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Row, error) {
		var v Row
		err := row.Scan(&v.ID, &v.Type, &v.Action, &v.Visibility, &v.Repository, &v.Message, &v.Title, &v.SHA, &v.PRNumber, &v.URL, &v.Timestamp)
		// pgx returns local time. The API always speaks UTC.
		v.Timestamp = v.Timestamp.UTC()
		return v, err
	})
	return out, safe(err)
}

// safe drops the server's message, which can quote row values, and keeps the
// SQLSTATE, so errors can be logged.
func safe(err error) error {
	if err == nil {
		return nil
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		return fmt.Errorf("postgres error %s", pg.Code)
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return errors.New("postgres timeout")
	}
	return errors.New("postgres unavailable")
}
