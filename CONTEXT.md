# CONTEXT.md — Jarvis

Personal AI assistant ("Jarvis") running 24/7 on a home server, reachable through Telegram, voice and SSH. It manages GitHub repos, Google tools and personal tasks, and keeps a dynamic portfolio up to date.

## Goals

- **Always-on personal assistant** that the owner talks to by text (Telegram) or voice.
- **Dynamic portfolio:** every push to a GitHub repo is reviewed; if it is relevant (employability, tech stack, configuration, technical merit), Jarvis opens a PR on the portfolio adding it. Irrelevant pushes are ignored.
- **Repo awareness:** read personal and Neurovix repos freely for context; any modification goes through a PR and needs the owner's explicit permission.
- **Agenda:** morning briefing with the day's plan; reminders 60, 30 and 5 minutes before each event; notify about agenda changes.
- **Email:** read, delete spam, draft replies; send only after approval.
- **Finances:** track everything (expenses, income, subscriptions) in MXN, in Google Sheets and a local SQLite database.
- **Reminders/alerts:** Telegram text or voice call depending on importance. Jarvis may message at any time and decides when something is important enough to call.
- **Extensible:** more tools will be connected over time. The owner connects tools himself to learn.

## Owner

- Software developer: full-stack, Linux, server configuration, DevOps, networking, infrastructure; learning AI/ML.
- SEO Intern at Justia (automating manual tasks).
- CEO and main developer of **Neurovix** (software company).
- President of the programming club at TecNM Campus Saltillo; hackathons and competitions.
- Location: Monterrey, Nuevo León (UTC-6).
- Jarvis addresses him as: Señor, Sir, Fernando, Fer, MrVix, SrVix, Jefe, Boss.
- Language: replies in the language he writes in (Spanish or English). Tone: formal.

## Hardware

| | |
|---|---|
| Device | Microsoft Surface Pro 3 (model 1631) |
| CPU | Intel Core i5-4300U (2 cores / 4 threads) |
| RAM | 3.7 GB + 3.7 GB swap |
| GPU | Intel HD (Haswell), not usable for AI |
| Disk | 117 GB (LVM `fedora_hermes-root`) |
| Power | Plugged in 24/7; battery kept in, UEFI **Battery Limit** enabled (caps at 50%) |

Too weak to run useful local LLMs; inference is done through cloud APIs.

## Audio

- **Cards:** card 1 `PCH` (Realtek **ALC288**) — laptop speakers and headphone jack, playback `hw:1,0`; card 0 `HDMI` — only `pcmC0D3p/7p/8p`, usable only with a display attached.
- **Stack:** `alsa-utils` 1.2.16 (`aplay`, `amixer`, `speaker-test`, `alsactl`). No PipeWire, no PulseAudio — no daemon, direct ALSA only. The Hermes-bundled `ffmpeg` has only the `pulse` output, so it cannot play to these speakers.
- **Mixer:** `Master Playback Volume` sits after the per-output amps. On a fresh install it was at `0` with the switch off, which silences the speakers while `Speaker` still reads 127. Current state: Master 127 (100 %), Speaker 127, Headphone 127, switches on.
- **Persisted:** `/var/lib/alsa/asound.state` (root, from Nov 24) is replayed early at boot by `alsa-restore.service` (`WantedBy=sound.target`). Because that file was written before the level was raised, the owner's own `audio-volume.service` (+ `audio-volume.timer`, `OnBootSec=35s`, lingering enabled) forces Master/Speaker/Headphone to 100 % 35 s after every boot — no root needed, since the mixer writes are permitted by the `/dev/snd` ACL. `sudo alsactl store` would be the canonical fix.
- **Test:** `speaker-test -D hw:1,0 -c2 -t sine -f 440 -l1` plays 440 Hz on both channels. Confirm the hardware amp, not just the control: `/proc/asound/card1/codec#0` → `Amp-Out vals: [0x4b 0x4b]` (raised); `[0x00 0x00]` means inaudible even when the control reads 127.
- **Write access:** `fernandovmedina` is not in the `audio` group but has an ACL on `/dev/snd/pcmC1D0p` and `/dev/snd/controlC1` — `test -w` is the authoritative check.

- **Text to speech:** Piper (`piper-tts` 1.9.0) installed into the interpreter the gateway runs
  (`~/.hermes/tools/python-3.14.9+20261021-linux-x64/bin/python3`). One voice:
  `en_GB-northern_english_male-medium` (61 MB) in `~/.hermes/cache/piper-voices/`; no language
  auto-switching, by instruction. Hermes calls it through a **command provider**
  (`tts.provider: piper-local`, `tts.providers.piper-local` → `~/.agent/scripts/piper_tts.sh` with
  `{input_path} {output_path} {format} {voice} {speed}`), not the built-in `piper` provider: the
  gateway was running before the package was installed and caches its import state, so built-in
  Piper answers "package not installed" until the gateway restarts. Output: ogg/opus 40 kbps mono,
  `voice_compatible: true` → native Telegram voice bubble. Measured: 2.34 s to render 8.35 s of
  speech, 248 MB peak RSS.
- **Capture:** internal microphone array on card 1, `pcmC1D0c` (writable by the owner). Working
  setting: `Capture` 50 %, `Internal Mic Boost` 1, `Loopback Mixing` disabled. Verified with
  `arecord -D hw:1,0 -f S16_LE -r 48000 -c2 -d3` → RMS −25 dBFS, peak −9.4 dBFS (80 % + boost 2
  clipped at 0 dBFS). `stt` is still on the cloud provider; local Whisper is not configured.

## Operating system

- Fedora Server 44, kernel 7.3, headless (TTY only).
- Hostname: `jarvis-agent`.
- Console font: `eurlatgr` (`/etc/vconsole.conf`); a larger Terminus font is preferred.
- Lid close: default behavior (not yet set to ignore).
- Installed: docker 29.10, git, gh 2.97, sqlite3, python3, Node (bundled with Hermes), alsa-utils 1.2.16.

## Network

| | |
|---|---|
| Interface | `wlp1s0` (Wi-Fi) |
| IPv4 | `192.168.0.84/24`, reserved on the router (static lease bound to MAC `8e:2b:14:19:07:1c`) |
| Gateway | `192.168.0.1` |
| IPv6 | Yes (ISP-assigned, SLAAC) |
| Firewall | firewalld active, zone `FedoraServer`: only `ssh` + `dhcpv6-client`, no extra ports or rich rules |
| SSH | sshd active, publickey only (password and keyboard-interactive refused); root login enabled on purpose, key-only |
| Remote access | Two Cloudflare Tunnels: `jarvis.fervazquezdev.com` → SSH (behind Cloudflare Access) and `supabase.fervazquezdev.com` → self-hosted Supabase gateway (see [Self-hosted Supabase](#self-hosted-supabase)) |

From the Mac, `ssh jarvis` connects without a password (`~/.ssh/config`: `Host jarvis` → `192.168.0.84`, user `fernandovmedina`).

The server keeps `192.168.0.84` on Wi-Fi: in the router's Private Network table the `jarvis-agent` entry was switched from DHCP to **Static**, reserving that address for its MAC (screenshot: `public/network.png`). The server itself still asks for its address over DHCP; the router always hands back the same one, so `ssh jarvis` keeps working. The MAC is locally administered (NetworkManager's per-network address), so if it ever changes the reservation must be updated. Remote access from outside the home goes through a Cloudflare Tunnel, which also lets GitHub webhooks reach the server for the portfolio workflow without opening router ports.

> **Checked 2026-12-27:** the two tunnels and the Supabase stack described below are no longer on the server. The `cloudflared` package, its units and `~/supabase-project` are gone, and the Cloudflare account had no tunnels. The only tunnel now is the one in [GitHub activity pipeline](#github-activity-pipeline). `fernandovmedina` is in the `docker` group, so `docker` works without `sudo`.

### Cloudflare Tunnel

- **Client:** `cloudflared` 2026.11.1 (RPM `cloudflared-2026.11.1-1.x86_64`), binary `/usr/bin/cloudflared`; `/usr/local/sbin/cloudflared` is a symlink to it.
- **Mode:** remotely managed and token-based — there is no `config.yml`. The tunnel token lives in `/etc/cloudflared/token` (`root:root`, mode `0600`).
- **Service:** system unit `cloudflared.service` (`/etc/systemd/system/cloudflared.service`), `ExecStart=/usr/bin/cloudflared --no-autoupdate tunnel run --token-file /etc/cloudflared/token`, `Restart=on-failure`, enabled at boot. Logs: `journalctl -u cloudflared -f`.
- **Tunnel ID:** `8d7463f5-dbcc-4874-b1a5-e95c563c6934`.
- **Ingress:** `jarvis.fervazquezdev.com` → `ssh://localhost:22`, catch-all `http_status:404`. Routes are managed in the Cloudflare dashboard (Zero Trust → Networks → Tunnels); the server only holds the token.
- **Protection:** the hostname is behind Cloudflare Access (team domain `delicate-glitter-2023.cloudflareaccess.com`). A plain browser request returns `302` to the Access login, so nothing reaches SSH without an Access session or service token.
- **Connecting from outside:** `ssh -o ProxyCommand="cloudflared access ssh --hostname %h" fernandovmedina@jarvis.fervazquezdev.com` — needs `cloudflared` on the client and a valid Access session/token.
- **Known quirk:** on start-up the journal shows `timeout: no recent network activity` against the IPv6 edge for a couple of connections; cloudflared retries and re-registers over IPv4 (dfw/iah/atl) until all four connections are up. Harmless but noisy.

### Firewall

- **Zone:** `FedoraServer` (default, active) on `wlp1s0` — services `ssh` and `dhcpv6-client` only; no opened ports, no source ports, no rich rules, `masquerade: no`.
- **Forwarding:** the zone says `forward: yes`, but `net.ipv4.ip_forward = 0` and `net.ipv6.conf.all.forwarding = 0`, so it forwards nothing.
- **Exposure:** the zone still allows only `ssh` and `dhcpv6-client`, but there are now more listeners on all interfaces than sshd: Docker publishes Supabase's `8000`, `5432` and `6543` on `0.0.0.0` (and `127.0.0.1:20241/20242` for supavisor metrics), plus Hermes `127.0.0.1:34701`, cloudflared metrics `127.0.0.1:20241`, systemd-resolved `:53`, chronyd `:323`. Docker writes its own nftables rules that bypass the firewalld zone, so whether 5432/6543/8000 answer from the LAN is unverified — test with `nc -z 192.168.0.84 5432` from another machine.
- **No WAN path:** traceroute lands on carrier NAT (`187.161.179.5` → `10.254.1.61`), so nothing is reachable from the internet except through the tunnel.
- **Containers:** docker daemon active and running the Supabase stack (13 containers, see Self-hosted Supabase); the agent user is not in the `docker` group, so `docker`/`docker compose` need `sudo`. The compose file publishes three ports, which is why the old "no hidden published ports" no longer holds.
- **Check:** `sudo firewall-cmd --list-all` (as a normal user every rule-reading call fails with `Authorization failed.` — that is polkit, not a broken firewall).

### SSH hardening

- **Where:** drop-in inside `/etc/ssh/sshd_config.d/` (root-only directory) carrying `PasswordAuthentication no` and `KbdInteractiveAuthentication no`; both are in effect. Confirm with `sudo sshd -T | grep -iE 'permitrootlogin|passwordauthentication|kbdinteractive'`.
- **Root login: `PermitRootLogin yes`, by the owner's decision.** `sshd -T` reports `permitrootlogin yes` and the drop-in does not override it. Accepted because root can only present a key (`passwordauthentication no` is global) and the server has no WAN path — the only outside door is the tunnel hostname behind Cloudflare Access, which admits the owner's email. It stops being safe if password or keyboard-interactive auth is re-enabled, a key is added to `/root/.ssh/authorized_keys`, the Access policy is widened, the route loses Access, or the tunnel gains another ingress. Whether `/root/.ssh/authorized_keys` exists is root-only and unchecked. Revert with `echo 'PermitRootLogin no' | sudo tee -a /etc/ssh/sshd_config.d/10-hardening.conf && sudo sshd -t && sudo systemctl reload sshd`.
- **Verified without root:** `ssh -o PreferredAuthentications=password -o PubkeyAuthentication=no fernandovmedina@localhost true` answers `Permission denied (publickey,gssapi-keyex,gssapi-with-mic)` — the daemon offers publickey only.
- **Keys:** `~/.ssh/id_ed25519_jarvis_agent_personal` and `~/.ssh/id_ed25519_jarvis_agent_neurovix`, mapped to the `github_jarvis_agent_personal` / `github_jarvis_agent_neurovix` host aliases in `~/.ssh/config`.
- **Trap:** sshd directives must never live in `/etc/ssh/ssh_config.d/`. The ssh *client* parses that entire directory, aborts on `Bad configuration option: permitrootlogin`, and every outgoing ssh on the machine dies — git over ssh, `gh`, `scp` — while `git push` reports it as an auth/repository error instead of a config error.

### Self-hosted Supabase

Owner-managed installation, running since 2026-12-17. It hosts the Minuteko database and its Auth/REST APIs on this box. The agent documents it and does not modify it.

| Item | Value |
|---|---|
| Deployment | `~/supabase-project` — upstream `supabase/supabase` **self-hosted v0.8.6** Docker Compose stack, `docker-compose.yml` + `.env` (directory, no git repo). Upstream clone for reference: `~/supabase` (tag `self-hosted/v0.8.6`) |
| Services | `studio`, `api-gw` (Envoy), `auth` (GoTrue), `rest` (PostgREST), `realtime`, `storage`, `imgproxy`, `meta`, `functions` (Edge Runtime), `db` (PostgreSQL 17), `supavisor`, `db-config`, `deno-cache` |
| Versions | `supabase/postgres:17.6.1.136`, `gotrue:v2.199.0`, `postgrest:v14.18`, `realtime:v2.177.1`, `storage-api:v1.98.7`, `studio:2026.11.30-sha-2135b29`, `supavisor:2.10.2`, `edge-runtime:v1.79.2`, `envoyproxy/envoy:v1.39.6`, `imgproxy:v4.0.25`, `postgres-meta:v0.100.1` |
| Public URL | `https://supabase.fervazquezdev.com` → `http://localhost:8000` (API gateway) |
| Tunnel | system unit `cloudflared-supabase.service` (`/etc/systemd/system/cloudflared-supabase.service`), `ExecStart=/usr/local/bin/cloudflared --no-autoupdate tunnel run --token-file /etc/cloudflared/supabase.token`, `Restart=on-failure`, enabled; token `root:root 0600`; tunnel ID `2f8d6271-673d-4d8d-bbec-e2b2ba7a80b7`; cloudflared 2026.12.2. Logs: `journalctl -u cloudflared-supabase -f` |
| Ports | `0.0.0.0`: `8000` gateway, `5432` Postgres, `6543` transaction pooler; `127.0.0.1`: `20241`, `20242` |
| Config (non-secret) | `API_EXTERNAL_URL=https://supabase.fervazquezdev.com/auth/v1`, `POSTGRES_PORT=5432`, `POOLER_PROXY_PORT_TRANSACTION=6543`, `SITE_URL=http://192.168.0.84:3000`, `DISABLE_SIGNUP=false`; keys and passwords live in `~/supabase-project/.env` (not recorded here) |
| Footprint | ~1.5 GB RSS of the 3.4 GB RAM (≈990 MB still available while idling); disk went from 13 % to 23 % used (~11 GB for images and volumes) |
| Verified 2026-12-17 | `GET /auth/v1/health` with the `apikey` header → `200`; `GET /rest/v1/` with the anon JWT → `403 RBAC: access denied` (Envoy denying that path, not a dead route); `GET /` (Studio) → `401` basic-auth challenge — the dashboard credentials are the ones in `.env` |
| Operate | `cd ~/supabase-project && sudo docker compose ps` / `sudo docker compose logs -f`; the agent user is not in the `docker` group |
| Known risk | `~/supabase-project/.env` is mode `0644` (world-readable) and holds the Postgres password, JWT keys and service-role key — should be `0600`; the compose file also publishes `5432`/`6543`/`8000` on `0.0.0.0` (see Firewall → Exposure) |

### GitHub activity pipeline

Feeds the "Recent Activity" section of the portfolio. Source and operating guide: `github-activity/` in this repo.

| Item | Value |
|---|---|
| Deployment | `~/services/github-activity`, Docker Compose: `server` (Go), `db` (PostgreSQL 17), `tunnel` (cloudflared). About 45 MB of RAM, no published ports |
| Tunnel | `github-activity`, ID `82731ea2-5445-4d5a-b7d3-a643d1c6fbb5`, managed in the Cloudflare dashboard |
| Public URLs | `https://hooks.fervzqz.tech/webhooks/github` (GitHub only, signed) and `https://activity.fervzqz.tech/v1/activity` (read-only) |
| Secrets | `.env` and `tunnel.env` in the deployment directory, mode 600 |
| Webhooks | One in each non-archived repository of `fernandovmedina` (28 on 2026-12-27); events `push`, `pull_request`, `repository` |
| Upkeep | `github-activity-webhooks.timer` (user unit, hourly) adds the webhook to new repositories and resends failed deliveries, using `gh` |
| Privacy | Private repositories are stored only as type, action and time |

## Stability

- **The 2026-11-24 freeze.** The system booted on 22 November at 16:09 and its journal stops dead at **08:23:28 on the 24th**, with no shutdown sequence, no OOM, no panic and nothing in `pstore`; the next entry is the manual reboot at 18:39, and `last` has no `shutdown` record for that boot. `sshd` logged **zero connection attempts** in the whole window, so the machine was not refusing the owner — it was gone.
- **What preceded it:** a `/24` ping sweep from this host (254 parallel `ping -c1` plus ARP resolution) at 08:22–08:23. The Wi-Fi card is a Marvell 88W8897 (`mwifiex_pcie`) running with `power_save: on`, a combination known to wedge under a broadcast burst. When it wedges it takes the PCIe path with it: journald stops writing, ssh stops answering, and a live console cannot read binaries — which is why ordinary commands read as "not found". PCIe ASPM is the second suspect on Surface hardware.
- **Mitigations, in `installation/freeze-hardening.sh`:** NetworkManager `802-11-wireless.powersave=2` plus a runtime `iw dev wlp1s0 set power_save off`; `pcie_aspm=off` on every kernel entry; `kexec-tools` **plus `kdump-utils`** (Fedora 44 split them: the second one ships `kdumpctl` and `kdump.service`) with `crashkernel=384M`, so the next hang leaves a vmcore; `kernel.softlockup_panic=1`, `hardlockup_panic=1`, `panic_on_rcu_stall=1` and `kernel.panic=10` so a hang turns into evidence and the box reboots itself instead of waiting for a human. Fedora 44 does not export the `kernel.hung_task_*` keys (systemd-sysctl logs an error for each one if you name them), so the script only writes keys that exist under `/proc/sys`.
- **Rule: never sweep the LAN from this server.** The ARP table can be populated by probing a handful of addresses; the device list belongs to the router's DHCP table (`192.168.0.1` → Private Network) or to a scan run from another machine.
- **How to confirm the fix survived a reboot:** `cat /proc/cmdline | tr ' ' '\n' | grep -E 'pcie_aspm|crashkernel'` and `systemctl is-active kdump`; `iw dev wlp1s0 get power_save` must answer `off`.
- **Not fixed by this:** the battery reports `49%`, `Not charging`, with empty `energy_full*` fields. If the pack or its gauge misbehaves, an instant power-off would look similar; keep an eye on `upower -d` and the charger.

## AI agent

- **Framework:** Hermes Agent (Nous Research), installed in `~/.hermes`, CLI at `~/.local/bin/hermes`.
- **Service:** systemd user unit `hermes-gateway.service` (`hermes gateway run`), `Restart=always`, linger enabled so it starts at boot.
  - Override: `~/.config/systemd/user/hermes-gateway.service.d/override.conf` clears the old broken `EnvironmentFile=`.
  - Logs: `journalctl --user -u hermes-gateway -f`.
- **Secrets:** `~/.hermes/.env` (mode 600). Contains DeepSeek, OpenRouter and OpenAI keys; only DeepSeek is in use.
- **Models:** primary `deepseek-v4-flash` (DeepSeek API). The fallback is currently also `deepseek-v4-flash`; the intended fallback is `deepseek-v4-pro`.
- **Model history:** OpenAI `gpt-6-luna` hit its quota (no payment method). OpenRouter free models were rate-limited / ran out. Switched to DeepSeek.
- **Persona:** `~/.hermes/SOUL.md` points to `~/.agent`.
- **Working directory:** `terminal.cwd` in `~/.hermes/config.yaml` = `/home/fernandovmedina/.agent`.
- **Chat history and memory:** stored by Hermes in `~/.hermes/state.db` and `~/.hermes/memories/`.
- **Messaging:** Telegram gateway connected.

### Context directory: `~/.agent`

| Path | Purpose |
|---|---|
| `AGENTS.md` | Entry point; tells Hermes which files to read |
| `context/global/AGENT.md` | Role, responsibilities, memory rules |
| `context/global/OWNER.md` | Owner profile and preferences (answered) |
| `context/global/TOOLS.md` | Available tools and their status |
| `rules/RULES.md` | What needs approval, what is allowed, what is never allowed |
| `skills/portfolio-sync/SKILL.md` | Portfolio workflow; symlinked into `~/.hermes/skills/` |
| `context/chatting/chat.db` | Empty, unused (Hermes keeps its own history) |

## Integrations

Everything Jarvis can reach outside the server, and where each credential lives. Google is the only third-party account it holds credentials for; speech runs locally on Piper, so no voice provider is involved.

| Integration | What it does | Credential / config | Status |
|---|---|---|---|
| DeepSeek API | Model inference, `deepseek-v4-flash` | `DEEPSEEK_API_KEY` in `~/.hermes/.env` | Active, primary |
| OpenRouter and OpenAI API | Alternative providers | `OPENROUTER_API_KEY`, `OPENAI_API_KEY` in `~/.hermes/.env` | Configured, unused |
| Telegram | Messaging gateway (`hermes-gateway.service`) | `TELEGRAM_BOT_TOKEN`, `TELEGRAM_HOME_CHANNEL`; only the owner's DM is allowed | Active |
| GitHub MCP | Read-only repo access, exposed as `mcp__github__*` tools | Local stdio server `~/.local/bin/github-mcp-stdio` | Active |
| GitHub CLI | Writes: branches, commits, pushes, PRs, issues | `gh` with both accounts (`fernandovmedina`, `neurovix`) plus the SSH host aliases | Active |
| context7 MCP | Up-to-date library documentation | `https://mcp.context7.com/mcp` | Active |
| Google Workspace | Gmail, Calendar, Drive, Sheets, Docs, Contacts | OAuth: `~/.hermes/google_token.json` + `~/.hermes/google_client_secret.json` | Active, one account |


Not part of this list:

- **Cloudflare.** Only the outbound tunnel, configured under `Network → Cloudflare Tunnel`. It authenticates with its tunnel token (`/etc/cloudflared/token`), not with a Cloudflare API token, and it is what makes `jarvis.fervazquezdev.com` reach SSH from outside the home network.
- **Supabase.** The server now hosts its own Supabase instance (see Network → Self-hosted Supabase); it is a service on the box, not an agent credential, and the agent does not modify it. The Minuteko projects still carry their own MCP config in their repos (`minuteko-backend/.mcp.json`); that belongs to those projects and is not loaded into Hermes here.

### Google Workspace

- **Account:** `fernandovazquez.favm@gmail.com` (personal). The business account is not connected yet.
- **Scopes granted:** `gmail.readonly`, `gmail.modify`, `gmail.send`, `calendar`, `drive`, `spreadsheets`, `documents`, `contacts.readonly`.
- **Access path:** the `google-workspace` skill drives `~/.hermes/skills/productivity/google-workspace/scripts/google_api.py`. The token refreshes on its own; if a call fails with `NOT_AUTHENTICATED` or `REFRESH_FAILED`, run `setup.py --check` and redo the OAuth exchange.
- **Verified working:** Gmail search and read, Calendar list, Drive search/upload/export, Sheets create and update, Docs create and edit (used to build the Minuteko client quotes).
- **Not granted:** Maps, Cloud Storage, YouTube, Tasks — no scopes for them, so those calls cannot work until the OAuth flow is re-run with the extra scopes.

## Console dashboard

`jarvis-term` is a full-screen TUI that shows what the agent is doing without opening the agent's own TUI: Telegram traffic, model and tool calls, hardware, addresses and logs. Green and white only, ASCII borders, no icons.

| | |
|---|---|
| Binary | `/usr/sbin/jarvis-term` (`root:root` 0755, 2.7 MB stripped), on `PATH` as `jarvis-term` |
| Source | `terminal/` in this repo — Rust 2021, `ratatui` 0.29, `rusqlite` (bundled), `libc`; single thread, no async runtime |
| Build cache | `~/.cache/jarvis-term` (`cargo build --release`, Rust 1.100) |
| Version check | `jarvis-term --version` → `jarvis-term 0.1.0` |
| Start | manual only: `jarvis-term` on tty1 or over SSH as `fernandovmedina`. No unit, no autostart |
| Env | `HERMES_HOME` overrides `~/.hermes` |

Panels, sources and refresh (each panel keeps at most 500 entries):

| Panel | Shows | Source | Refresh |
|---|---|---|---|
| Header | hostname, IPv4 per interface, uptime, load, clock | `/proc/sys/kernel/hostname`, `getifaddrs`, `/proc/uptime`, `/proc/loadavg` | 1 s / 10 s |
| SYSTEM | CPU total and per core, RAM, swap, temperatures, disk `/`, network rate, battery, services | `/proc/stat`, `/proc/meminfo`, hwmon `coretemp`, `statvfs`, `/proc/net/dev`, `/sys/class/power_supply`, `systemctl is-active` | 1 s (disk, battery and services 10 s) |
| API CALLS | every model call (model, provider, tokens in/out, latency) and every tool call (ok / ERROR) plus today's totals | `~/.hermes/logs/agent.log` | 0.5 s |
| TELEGRAM | owner and Jarvis messages, wrapped | `~/.hermes/state.db`, opened read-only, `source = 'telegram'` | 2 s |
| LOGS | gateway activity and every warning/error | `~/.hermes/logs/gateway.log`, `~/.hermes/logs/errors.log` | 0.5 s |

Services map to units: `gateway` → `hermes-gateway.service` (user unit), `tunnel` → `cloudflared.service`, `sshd` → `sshd.service`. Anything other than `active` renders in bold.

Keys: `q` / `Esc` / `Ctrl+C` quit; `Tab`, `Shift+Tab`, `1 2 3` focus API CALLS / TELEGRAM / LOGS; `Up`/`Down` (`k`/`j`) and `PgUp`/`PgDn` scroll; `Home` (`g`) and `End` (`G`) jump to the oldest line or follow the newest. A scrolled panel stops following and says so in its title.

Cost: about 9 MB RSS and roughly 1 % of one core; a 2.7 MB binary with SQLite compiled in, so no `sqlite-devel` needed at runtime.

```bash
cd terminal
cargo test --release
cargo build --release
sudo install -m 0755 target/release/jarvis-term /usr/sbin/jarvis-term
```

Traps:

- `~/.hermes/logs` is mode 700, so it must run as the user that owns `~/.hermes`; under any other account the API and LOGS panels stay empty.
- `acpitz` reports -269 °C on this hardware and is ignored; only hwmon `coretemp` is shown.
- The 1366×768 console font is tiny: `sudo setfont ter-v22n` for the session (not permanent yet).
- Rendering verified 2026-11-23 by capturing a frame from a pty: header, SYSTEM, API CALLS, TELEGRAM and LOGS all painted with live data.

## Tech stack

| Area | Tools |
|---|---|
| Agent | Hermes Agent, DeepSeek API |
| Messaging | Telegram gateway |
| MCP | GitHub (local, read-only) and context7 (HTTP) |
| Voice | Piper TTS locally, voice `en_GB-northern_english_male-medium` via the `piper-local` command provider; capture on the internal mic through ALSA |
| Code | GitHub via two SSH identities: `github_jarvis_agent_personal`, `github_jarvis_agent_neurovix`; `gh` CLI with both accounts |
| Google | Gmail, Calendar, Drive, Sheets, Docs, Contacts via OAuth; personal account connected, business account pending |
| Data | SQLite (finances, local data) |
| Containers | Docker |
| Remote access | Cloudflare Tunnel (`cloudflared` 2026.11.1) → `jarvis.fervazquezdev.com` (SSH, Cloudflare Access) and a second tunnel `cloudflared-supabase.service` → `supabase.fervazquezdev.com` |
| Supabase | Self-hosted Docker Compose v0.8.6 (PostgreSQL 17, GoTrue, PostgREST, Realtime, Storage, Studio) in `~/supabase-project`, ~1.5 GB RAM |
| Portfolio | Next.js + Tailwind CSS, hosted on Vercel, domain `fervazquezdev.com` (bought at Hostinger, DNS on Cloudflare) |

## Work remaining

- **Network:** review firewalld rules; recreate the SSH tunnel if remote access is still wanted (see the 2026-12-27 note).
- **Models:** set `deepseek-v4-pro` as the fallback instead of a second `deepseek-v4-flash`; remove unused OpenAI/OpenRouter keys from `~/.hermes/.env`; delete the old `~/secrets` folder.
- **Context files:** update `TOOLS.md` (still lists the old OpenAI model); remove `chat.db` and its mention in `AGENT.md`; restart the gateway and confirm it answers as Jarvis.
- **GitHub:** log in both accounts in `gh`; give the portfolio-sync skill the portfolio repo name.
- **Google:** the personal account is connected (Gmail, Calendar, Drive, Sheets, Docs, Contacts); connect the business account when a task needs it and create the finance Google Sheet plus the local SQLite schema.
- **Assistant behavior:** morning briefing, 60/30/5-minute event reminders, agenda change alerts (Hermes cron jobs).
- **Supabase (self-hosted):** chmod `~/supabase-project/.env` to `0600` (it is world-readable today); confirm from another LAN host whether `5432`/`6543`/`8000` are reachable (Docker bypasses the firewalld zone); decide whether Studio (`/`) and the pooler should stay published on all interfaces; add a backup for the Supabase volumes.
- **Server care:** set `HandleLidSwitch=ignore` so closing the lid doesn't suspend the server; make the Terminus console font permanent; verify Battery Limit keeps the battery at ~50%; check periodically for battery swelling; back up `~/.agent` and `~/.hermes`.
