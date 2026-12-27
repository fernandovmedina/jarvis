#!/usr/bin/env bash
# Copies this directory to the LAN server and restarts what changed.
# The server's .env and tunnel.env are never touched.
set -euo pipefail
cd "$(dirname "$0")/.."
host="${1:-fernandovmedina@192.168.0.84}"
rsync -az --delete --exclude .env --exclude tunnel.env ./ "$host:services/github-activity/"
ssh "$host" 'set -e
  cd ~/services/github-activity
  docker compose up -d --build
  mkdir -p ~/.config/systemd/user
  cp systemd/* ~/.config/systemd/user/
  systemctl --user daemon-reload
  systemctl --user enable --now github-activity-webhooks.timer
  docker compose ps'
