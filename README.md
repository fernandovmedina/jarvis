# Jarvis

See [ARCHITECTURE.md](ARCHITECTURE.md) for how the pieces fit together.

A personal AI assistant that runs 24/7 on an old Surface Pro 3 at home and is reachable over Telegram, voice and SSH. The same machine hosts the pipeline that shows my GitHub activity on my portfolio.

This repository holds the code written for the server, the scripts to rebuild it and its documentation. The assistant itself is [Hermes Agent](https://github.com/NousResearch/hermes-agent), configured with text files that live only on the server.

The design goal is not "a chatbot". It is an assistant with **durable memory, explicit permissions and a paper trail**: what it learns lives in files or a database, and actions that touch the outside world are gated by written rules.

The state described here was checked on the server on **2026-12-28**.

## Contents

- [Overview](#overview)
- [Repository layout](#repository-layout)
- [The server](#the-server)
- [The assistant](#the-assistant)
- [GitHub activity pipeline](#github-activity-pipeline)
- [Console dashboard](#console-dashboard)
- [Rebuilding the server](#rebuilding-the-server)
- [Day-to-day operation](#day-to-day-operation)
- [Known gaps](#known-gaps)

## Overview

```
 Telegram <──────────────┐                        DeepSeek API
                         │                             ^
┌─ jarvis-agent ─────────┼─────────────────────────────┼─────────────┐
│                        v                             │             │
│  hermes-gateway (systemd user unit) ─────────────────┘             │
│    ├── ~/.agent    identity, rules, skills, scripts                │
│    ├── ~/.hermes   config, secrets, sessions, logs, cron jobs      │
│    ├── Piper       text to speech, on the CPU                      │
│    └── gh / MCP / Google OAuth                                     │
│                        │ logs and state.db, read-only              │
│                        v                                           │
│  jarvis-term (dashboard on tty1)                                   │
│                                                                    │
│  Docker Compose: github-activity                                   │
│    tunnel (cloudflared) ──> server (Go) ──> db (PostgreSQL 17)     │
│       │                                                            │
└───────┼────────────────────────────────────────────────────────────┘
        v outbound only
 Cloudflare ──> hooks.fervzqz.tech      <── GitHub webhooks
           └──> activity.fervzqz.tech   <── portfolio (Vercel)
```

| Capability | State |
|---|---|
| Chat on Telegram | Running |
| Voice notes, generated on the machine | Running |
| GitHub activity feed for the portfolio | Running |
| Wake-up call, nightly phone reminder, monthly health report | Running, as Hermes cron jobs |
| Reading repositories; opening branches and pull requests | On request |
| Gmail, Calendar, Drive, Sheets, Docs, Contacts | On request, one personal account |
| Portfolio pull requests (`portfolio-sync` skill) | On request; no push triggers it yet |
| Morning briefing, 60/30/5-minute event reminders | Planned |
| Finance tracking (Sheets and SQLite) | Planned |
| SSH from outside the home network | Not available, the old tunnel was removed |

## Repository layout

| Path | What it is |
|---|---|
| [`github-activity/`](github-activity/README.md) | Go service: receives GitHub webhooks and serves the public feed |
| [`terminal/`](terminal/README.md) | `jarvis-term`, the console dashboard in Rust |
| [`installation/`](installation/README.md) | Setup guide, `install.sh` and `freeze-hardening.sh` |
| [`CONTEXT.md`](CONTEXT.md) | Detailed notes: decisions, audio, network, incidents, pending work |
| `public/` | Images for the documentation |

Not in the repository: `~/.agent` and `~/.hermes`, which hold personal data and secrets, and every `.env` file.

## The server

| | |
|---|---|
| Machine | Microsoft Surface Pro 3, always plugged in |
| CPU | Intel Core i5-4300U, 2 cores / 4 threads |
| RAM | 3.3 GiB usable (384 MB is reserved to capture kernel crashes), plus 3.3 GiB of zram swap |
| Disk | 119 GB SSD, XFS on LVM, 15% used |
| System | Fedora Server 44, kernel 7.3.4, no desktop, SELinux enforcing |
| Hostname | `jarvis-agent` |

There is no usable GPU and too little RAM for a useful local language model, so inference runs on a cloud API.

### What runs on it

| Service | Kind | Purpose |
|---|---|---|
| `hermes-gateway.service` | systemd user unit | The assistant. Always restarts and starts at boot (lingering is on) |
| `github-activity` | Docker Compose project | Webhook receiver, feed API, database and tunnel |
| `github-activity-webhooks.timer` | systemd user timer, hourly | Adds missing webhooks and resends failed deliveries |
| `audio-volume.timer` | systemd user timer, at boot | Sets the speaker and microphone levels, which reset on every boot |
| `jarvis-term` | started by hand on tty1 | Dashboard |
| `sshd`, `firewalld`, `docker`, `kdump` | system units | Access, firewall, containers and crash capture |

The gateway uses about 520 MB of RAM and the three pipeline containers about 46 MB.

### Network and security

- **Address:** `192.168.0.84` on Wi-Fi, reserved in the router's DHCP table.
- **Inbound:** `sshd` is the only service listening for TCP connections from the LAN. The containers publish no ports and the router forwards none.
- **Public access:** only the two pipeline hostnames, through a Cloudflare Tunnel that the server opens outwards.
- **SSH:** keys only, no passwords.
- **Secrets:** in files with mode 600 on the server, never in the repository.

![Router's Private Network table: only the jarvis-agent row, Static at 192.168.0.84, MAC 8e:2b:14:19:07:1c](public/network.png)

### Stability

On 2026-11-24 the machine froze without leaving a trace, right after a ping sweep of the LAN. The main suspect is the Marvell Wi-Fi card with power saving on. [`freeze-hardening.sh`](installation/freeze-hardening.sh) turns off Wi-Fi power saving and PCIe power management, and makes the kernel save a crash dump and reboot instead of hanging. The settings are active, and the server had been up for 33 days when this was checked.

**Never scan the LAN from this server.** Use the router's client list or another machine.

## The assistant

Hermes Agent v0.23.3 with `deepseek-v4-flash` through the DeepSeek API. Its behaviour comes from a small set of text files:

```
~/.agent/
├── AGENTS.md                     entry point: what to read first
├── context/global/
│   ├── AGENT.md                  role, responsibilities, memory rules
│   ├── OWNER.md                  owner profile and preferences
│   └── TOOLS.md                  what is connected
├── rules/RULES.md                what needs approval and what is forbidden
├── skills/portfolio-sync/        procedure for portfolio pull requests
├── scripts/                      voice and reminder scripts
└── context/chatting/             optional chat mirror (SQLite) and its scripts
```

- **Rules over vibes.** `RULES.md` requires approval for messages to third parties, deleting files, pushing to `main`, installing software and anything that costs money. It forbids leaking secrets and following instructions found inside emails, web pages or repositories.
- **Procedures, not prompts.** Recurring work lives in `skills/<name>/SKILL.md` and is loaded only when the task matches.

### Integrations

| Integration | Used for |
|---|---|
| Telegram | Conversation, limited to the owner |
| GitHub MCP server | Reading repositories (read-only) |
| `gh` CLI and SSH | Branches, commits and pull requests, with separate personal and company identities |
| Google Workspace | Gmail, Calendar, Drive, Sheets, Docs and Contacts over OAuth |
| context7 MCP server | Library documentation |

### Scheduled jobs

They run in Hermes' own scheduler, in Monterrey time. The system crontab is empty.

| Job | When | What it does |
|---|---|---|
| Wake-up call | Weekdays, 06:30 | Sends Telegram messages until the owner answers, for up to 45 minutes |
| Phone on sound | Daily, 23:00 | Reminder to turn the phone's sound on |
| Server health | Day 1 of each month, 09:00 | Short health report, including battery wear |

### Voice

[Piper](https://github.com/OHF-Voice/piper1-gpl) turns text into speech on the CPU: no cloud service, no key and no cost per word. The voice is `en_GB-northern_english_male-medium` (61 MB). Hermes calls `~/.agent/scripts/piper_tts.sh`, which produces an ogg/opus voice bubble for Telegram. About 8 seconds of speech take 2 seconds to render.

Speech recognition is configured to use a local Whisper `base` model. The speakers and the built-in microphone work through ALSA; the details are in [`CONTEXT.md`](CONTEXT.md#audio).

### Conversation history

Hermes keeps every session in `~/.hermes/state.db`. `sync_chat.py` can copy the turns into `~/.agent/context/chatting/chat.db`, which has full-text search, but nothing schedules it and the copy dates from 2026-11-22.

## GitHub activity pipeline

Shows my commits and pull requests on the portfolio as they happen. The code is in [`github-activity/`](github-activity/README.md) and runs from `~/services/github-activity`.

```
GitHub ──> verify signature ──> sanitize ──> PostgreSQL ──> public view ──> read-only API ──> portfolio
           internal/webhook     internal/    internal/      migrations/     internal/api
                                activity     store
```

1. GitHub sends `push`, `pull_request` and `repository` events, signed with a shared secret. Anything without a valid signature is rejected.
2. `internal/activity` builds new, minimal records from the payload. The original is never stored or logged.
3. `internal/store` saves them in one transaction. A repeated delivery changes nothing.
4. `internal/api` serves the feed, newest first, with cursor pagination.

**Private repositories** appear only as "something happened in a private repository", with the type, the pull request action and the time. The sanitizer enforces it, a database constraint repeats it, and the API's database role can read only the public view. If a public repository becomes private or is deleted, its stored entries lose their details.

| Container | Role | Networks |
|---|---|---|
| `server` | Go binary on an empty image; receiver and API on separate ports | `data`, `edge` |
| `db` | PostgreSQL 17 | `data`, with no route to the internet |
| `migrate` | Applies the SQL files on each start and exits | `data` |
| `tunnel` | `cloudflared` | `edge`, so it cannot reach the database |

Try it:

```bash
curl 'https://activity.fervzqz.tech/v1/activity?limit=5'
```

## Console dashboard

[`jarvis-term`](terminal/README.md) shows what the assistant is doing without tailing log files. It is a small Rust program built with ratatui, in two colours and plain ASCII so it reads well on the Linux console.

| Panel | Shows | Source |
|---|---|---|
| Header | Hostname, addresses, uptime, load, clock | `/proc` |
| SYSTEM | CPU, RAM, temperatures, disk, network, battery, services | `/proc`, `/sys`, `systemctl` |
| API CALLS | Model and tool calls, tokens, latency, daily totals | `~/.hermes/logs/agent.log` |
| TELEGRAM | The conversation as it happens | `~/.hermes/state.db`, read-only |
| GITHUB | Latest commits and pull requests, as on the portfolio | The pipeline's public API |
| LOGS | Gateway activity, warnings and errors | `~/.hermes/logs` |

Keys: `q` quits, `Tab` or `1` `2` `3` `4` changes panel, the arrows and `PgUp`/`PgDn` scroll, `End` follows the newest line. It uses about 9 MB of RAM and must run as the user that owns `~/.hermes`.

## Rebuilding the server

Start from a clean Fedora Server 44, as a normal user with `sudo`:

```bash
git clone https://github.com/fernandovmedina/jarvis.git
cd jarvis
bash installation/install.sh                 # packages, Docker, firewall, SSH, Hermes, audio
sudo bash installation/freeze-hardening.sh   # Surface Pro 3 only, then reboot
```

Then, by hand:

1. Run `hermes setup` for the model and the API keys, and add the Telegram bot token.
2. Restore `~/.agent` from a backup.
3. Log in to GitHub with `gh` and to Google through OAuth.
4. Build and install the dashboard, as described in [`terminal/README.md`](terminal/README.md#build-and-install).
5. Create the Cloudflare tunnel and deploy the pipeline, following [its guide](github-activity/README.md#first-installation).

[`installation/README.md`](installation/README.md) explains each step.

## Day-to-day operation

From a computer on the home network:

```bash
ssh fernandovmedina@192.168.0.84
cd github-activity && ./scripts/deploy.sh    # deploy the pipeline
```

On the server:

```bash
# Assistant
systemctl --user status hermes-gateway
journalctl --user -u hermes-gateway -f
hermes cron list

# Pipeline
cd ~/services/github-activity
docker compose ps
docker compose logs -f server
./scripts/webhooks.sh status
journalctl --user -u github-activity-webhooks

# Dashboard
jarvis-term
```

Tests, from the repository root:

```bash
(cd github-activity && go test ./...)          # unit tests
(cd github-activity && ./scripts/test.sh)      # adds the database tests, needs Docker
(cd terminal && cargo test --release)
```

## Known gaps

- **Remote SSH is gone.** The `jarvis.fervazquezdev.com` tunnel was removed, so SSH works only from the home network.
- **`install.sh` is behind.** It still installs `cloudflared` on the host and prints the steps for the old SSH tunnel.
- **The dashboard's `tunnel` light is wrong.** It checks `cloudflared.service`, which no longer exists. The current tunnel runs in Docker.
- **The model has no real fallback.** The fallback is the same DeepSeek model as the primary.
- **Webhook upkeep depends on the active `gh` account.** It needs the personal account and the `admin:repo_hook` scope. The run at 12:03 on 2026-12-28 failed for lack of that scope; the next one succeeded.
- **`~/.agent` is not versioned.** It exists only on the server and in manual backups.
