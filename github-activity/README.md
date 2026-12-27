# GitHub activity pipeline

Shows the owner's commits and pull requests on the portfolio as they happen.
Public repositories appear with their details; private ones only as "something
happened in a private repository".

```
GitHub ── webhook ──> hooks.fervzqz.tech ──┐
                                    Cloudflare Tunnel ──> server (Go) ──> PostgreSQL
Portfolio (Vercel) ─> activity.fervzqz.tech ┘
```

Runs on the LAN server in `~/services/github-activity` with Docker Compose. No
port is published, not even to the LAN.

| Public URL | Purpose |
|---|---|
| `POST https://hooks.fervzqz.tech/webhooks/github` | GitHub deliveries, signature required |
| `GET https://activity.fervzqz.tech/v1/activity` | The feed, read-only |

## Privacy

`internal/activity` is the boundary. It parses the payload in memory and returns
new records:

- A private event keeps its type, its pull request action and its timestamp.
  Everything else is a constant. No payload is stored, queued or logged.
- A repository is public only if the payload says so and nothing contradicts it.
  Without a visibility flag the event is rejected.
- When a public repository becomes private or is deleted, its stored entries are
  turned into generic private ones.
- The database repeats the rule: a `CHECK` constraint refuses a private row with
  any detail. The API's role can only read the `public_activity` view, and the
  receiver's role can insert but not read messages.

No LLM takes part. If Hermes ever adds summaries, it should read the public API.

## What becomes an entry

- **Commits:** one entry each, by an account in `ACTIVITY_LOGINS`. Merge commits
  and commits already pushed to another branch are skipped, so promoting
  `dev` → `testing` → `main` does not repeat them.
- **Pull requests:** opened, reopened, closed or merged by one of those accounts.
- Only the first line of a message is kept, up to 200 characters.

## API

`GET /v1/activity?limit=20&before=<next_cursor>`, newest first, `limit` up to 50.

```json
{
  "items": [
    {
      "id": "uuid", "type": "commit", "action": null, "visibility": "public",
      "repository": "fernandovmedina/jarvis", "message": "docs: …", "title": null,
      "sha": "e6d4352", "pr": null, "url": "https://github.com/…",
      "timestamp": "2026-12-17T20:23:49Z"
    }
  ],
  "next_cursor": null
}
```

`type` is `commit` or `pull_request`. `action` is `opened`, `reopened`, `closed`
or `merged`, and null for commits. Private items have
`repository: "Private repository"` and null in every other detail.

## Operating it

```bash
go test ./...               # unit tests
./scripts/test.sh           # all tests, with a throwaway PostgreSQL (needs Docker)
./scripts/deploy.sh         # copy to the server and restart

# On the server, in ~/services/github-activity
docker compose ps
docker compose logs -f server
./scripts/webhooks.sh       # sync, redeliver, test, status, remove
```

`github-activity-webhooks.timer` (systemd user timer) runs hourly. It adds the
webhook to new repositories and resends deliveries that failed, because GitHub
does not retry them. To stop it:
`systemctl --user disable --now github-activity-webhooks.timer`.

### First installation

1. In Cloudflare, create a tunnel with two published applications:
   `hooks.<domain>`, path `^/webhooks/github$`, to `http://server:8080`, and
   `activity.<domain>`, path `^/v1/activity$`, to `http://server:8081`.
2. On the server create `.env` from `.env.example` and `tunnel.env` with
   `TUNNEL_TOKEN=…`, both with mode 600.
3. Run `./scripts/deploy.sh`, then `./scripts/webhooks.sh sync` on the server.

The webhook secret is in `.env` and in every webhook. To change it, run
`webhooks.sh remove`, edit `.env`, `docker compose up -d` and `webhooks.sh sync`.

## Limits

- Only repositories owned by the account active in `gh` on the server. Those of
  Neurovix, Roceel and other owners are not connected.
- Entries of a private repository that becomes public stay generic.
- A rebase or amend that is force-pushed creates new commits, so new entries.
