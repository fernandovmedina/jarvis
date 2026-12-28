-- Idempotent: the migrate service runs every file on each start.
-- writer_password and reader_password are psql variables.
\set ON_ERROR_STOP on
BEGIN;

CREATE TABLE IF NOT EXISTS github_activity (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  delivery_id   text        NOT NULL,
  position      smallint    NOT NULL, -- a push stores one row per commit
  type          text        NOT NULL CHECK (type IN ('commit', 'pull_request')),
  action        text        CHECK (action IN ('opened', 'reopened', 'closed', 'merged')),
  visibility    text        NOT NULL CHECK (visibility IN ('public', 'private')),
  repository    text        NOT NULL,
  repository_id bigint,
  message       text        CHECK (char_length(message) <= 200),
  title         text        CHECK (char_length(title) <= 200),
  sha           text        CHECK (sha ~ '^[0-9a-f]{7}$'),
  pr_number     integer     CHECK (pr_number > 0),
  url           text        CHECK (url LIKE 'https://github.com/%'),
  occurred_at   timestamptz NOT NULL,
  created_at    timestamptz NOT NULL DEFAULT now(),

  UNIQUE (delivery_id, position),
  CONSTRAINT action_matches_type CHECK ((type = 'pull_request') = (action IS NOT NULL)),
  -- The last line of defence: a private row cannot hold any detail.
  CONSTRAINT private_rows_are_generic CHECK (
    visibility = 'public' OR (
      repository = 'Private repository'
      AND num_nonnulls(repository_id, message, title, sha, pr_number, url) = 0
    )
  ),
  CONSTRAINT public_rows_are_complete CHECK (
    visibility = 'private' OR (repository_id IS NOT NULL AND url IS NOT NULL)
  )
);

-- Same order as the feed query, so a page is a short index scan.
CREATE INDEX IF NOT EXISTS github_activity_feed ON github_activity (occurred_at DESC, id DESC);
-- Used by the redaction update. Private rows have no repository id, so skip them.
CREATE INDEX IF NOT EXISTS github_activity_repository ON github_activity (repository_id) WHERE repository_id IS NOT NULL;

-- What the public API may read: no delivery id, repository id or ingestion time.
CREATE OR REPLACE VIEW public_activity AS
  SELECT id, type, action, visibility, repository, message, title, sha, pr_number, url, occurred_at
  FROM github_activity;

-- Postgres has no CREATE ROLE IF NOT EXISTS, hence the gexec trick.
-- Passwords are set every time, so rotating one only takes a restart.
SELECT 'CREATE ROLE activity_writer LOGIN' WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'activity_writer') \gexec
SELECT 'CREATE ROLE activity_reader LOGIN' WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'activity_reader') \gexec
ALTER ROLE activity_writer PASSWORD :'writer_password';
ALTER ROLE activity_reader PASSWORD :'reader_password';

-- Start from zero, then grant only what each role really uses.
REVOKE ALL ON github_activity, public_activity FROM PUBLIC, activity_writer, activity_reader;
GRANT INSERT ON github_activity TO activity_writer;
-- Only for hiding a repository that became private.
GRANT SELECT (repository_id) ON github_activity TO activity_writer;
GRANT UPDATE (visibility, repository, repository_id, message, title, sha, pr_number, url) ON github_activity TO activity_writer;
GRANT SELECT ON public_activity TO activity_reader;

COMMIT;
