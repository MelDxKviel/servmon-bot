# servmon-bot

A Telegram server monitor written in Go. One binary can run in three roles:

- `standalone` — Telegram bot and collectors on one server;
- `hub` — one Telegram bot controlling any number of remote agents;
- `agent` — authenticated HTTP API on every monitored server, with no Telegram credentials.

## What is implemented

- CPU, per-core load, RAM/swap, disks, network rate, uptime, temperatures and top processes.
- Docker list/stats/logs/start/stop/restart, destructive confirmations, paginated containers and log lines.
- Optional shell execution with allowlist, timeout, bounded output attachment, full audit and confirmation.
- Multi-host selection via `/hosts` and `/host`; every destructive callback is pinned to its host ID.
- CPU/RAM/disk/load, container, service and agent-reachability alerts with cooldown and recovery.
- SQLite metric history and server-side PNG charts (`/chart`).
- Runtime threshold changes persisted to JSON (`/threshold`).
- systemd service monitoring and optional authenticated control API.
- Scheduled package-update/free-space checks.
- Telegram long polling or webhook delivery.
- Linux amd64/arm64 static builds, Docker and systemd deployment files.

## Telegram commands

| Command | Action |
|---|---|
| `/hosts`, `/host <id>` | List/select a monitored host |
| `/status` | Host dashboard |
| `/cpu`, `/mem`, `/disk`, `/net`, `/top`, `/uptime` | Detailed system views |
| `/docker` | Paginated containers and actions |
| `/logs <container> [lines]` | Container logs |
| `/exec <command>` | Confirm and execute a command when enabled |
| `/alerts` | Thresholds and current rule state |
| `/threshold <cpu|mem|disk|load> <value>` | Persist a per-host threshold |
| `/chart [cpu|mem|disk|load] [duration]` | PNG trend, e.g. `/chart cpu 24h` |
| `/services` | Watched/all systemd services |
| `/checks` | Run package/free-space checks now |

All commands are restricted to `ADMIN_IDS`. Dashboard refreshes edit the existing message.

## Quick start: one host

```sh
cp .env.example .env
# Set BOT_TOKEN and ADMIN_IDS; leave ROLE=standalone.
make build
set -a; . ./.env; set +a
./servmon
```

SQLite history starts at `HISTORY_INTERVAL` (default 5 minutes), so a chart needs two samples.

## Multi-host setup

### 1. Start an agent on each monitored server

Create `/etc/servmon/agent.env`:

```dotenv
ROLE=agent
NODE_ID=web-1
NODE_NAME="Web 1"
AGENT_LISTEN=127.0.0.1:9080
AGENT_TOKEN=generate-a-different-long-random-token-per-host
DOCKER_ENABLED=true
EXEC_ENABLED=false
WATCH_SERVICES=nginx,postgresql
```

Install the binary and `deploy/servmon-agent.service`, then expose the loopback API through a private VPN, reverse proxy, or SSH tunnel. Example tunnel from the hub:

```sh
ssh -N -L 19081:127.0.0.1:9080 web-1.example
```

For direct TCP, set `AGENT_LISTEN=:9080`, configure `AGENT_TLS_CERT`/`AGENT_TLS_KEY`, restrict the firewall to the hub, and use an `https://` URL. Plain HTTP must only cross a trusted private tunnel because bearer tokens are otherwise visible on the network.

### 2. Configure the hub

Copy `hosts.example.json` to `/etc/servmon/hosts.json`, set one entry per agent, and protect it with mode `0600`. Host IDs are 1–20 letters, digits, `_` or `-`.

```json
{
  "hosts": [
    {
      "id": "web-1",
      "name": "Web 1",
      "url": "http://127.0.0.1:19081",
      "token": "the-agent-token"
    }
  ]
}
```

Hub environment:

```dotenv
ROLE=hub
BOT_TOKEN=...
ADMIN_IDS=123456789
HOSTS_FILE=/etc/servmon/hosts.json
HISTORY_DB=/var/lib/servmon/servmon.db
SETTINGS_FILE=/var/lib/servmon/settings.json
```

Set `HUB_INCLUDE_LOCAL=true` to monitor the hub itself too. The hub tolerates unavailable agents at startup and raises reachability alerts.

### Agent API

All `/v1/*` endpoints require `Authorization: Bearer <AGENT_TOKEN>`. The API exposes health/capabilities, snapshots, per-core CPU, network, processes, temperatures, Docker operations, exec, systemd services and maintenance checks. Request bodies are size-limited; IDs/actions are validated; service actions never use a shell.

## Configuration

See [`.env.example`](.env.example) for every option. Important groups:

| Variables | Purpose |
|---|---|
| `ROLE`, `NODE_ID`, `NODE_NAME` | Process role and stable agent identity |
| `BOT_TOKEN`, `ADMIN_IDS`, `ALERT_CHAT_ID` | Telegram access |
| `HOSTS_FILE`, `HUB_INCLUDE_LOCAL`, `AGENT_REQUEST_TIMEOUT` | Hub topology |
| `AGENT_LISTEN`, `AGENT_TOKEN`, `AGENT_TLS_*` | Agent transport |
| `CPU_THRESHOLD`, `MEM_THRESHOLD`, `DISK_THRESHOLD`, `LOAD_THRESHOLD` | Default alerts |
| `WATCH_CONTAINERS`, `WATCH_SERVICES`, `ALERT_COOLDOWN` | Watched objects and anti-spam |
| `HISTORY_*`, `SETTINGS_FILE` | SQLite trends and chat-persisted settings |
| `SYSTEMD_ENABLED`, `SERVICE_CONTROL_ENABLED` | systemd visibility/control |
| `CHECK_*`, `PACKAGE_CHECK_COMMAND`, `DISK_FREE_MIN_GB` | Scheduled maintenance |
| `TELEGRAM_MODE`, `WEBHOOK_*` | Polling/webhook choice |

`PACKAGE_CHECK_COMMAND` is explicit and disabled when empty. It should only inspect updates and print one non-empty line per available package, for example:

```dotenv
PACKAGE_CHECK_COMMAND="apt list --upgradable 2>/dev/null | tail -n +2"
```

## Telegram webhook mode

```dotenv
TELEGRAM_MODE=webhook
WEBHOOK_URL=https://monitor.example/telegram/webhook
WEBHOOK_LISTEN=127.0.0.1:8443
WEBHOOK_PATH=/telegram/webhook
WEBHOOK_SECRET=a-long-random-telegram-webhook-secret
```

Usually a reverse proxy terminates public TLS and forwards to `WEBHOOK_LISTEN`. Direct TLS is available through `WEBHOOK_TLS_CERT` and `WEBHOOK_TLS_KEY`. The secret header is always validated.

## Deployment

### systemd (recommended)

Manual one-liner bootstrap (from a built binary in the repo tree):

```sh
make build   # or: make cross  → dist/servmon-linux-amd64
sudo ./deploy/install.sh --binary ./servmon --role standalone
sudoedit /etc/servmon/servmon.env   # BOT_TOKEN, ADMIN_IDS, …
sudo systemctl start servmon
journalctl -u servmon -f
```

Equivalent steps without the script:

```sh
make build
sudo install -m 0755 servmon /usr/local/bin/servmon
sudo useradd --system --no-create-home --shell /usr/sbin/nologin servmon
sudo install -d -o servmon -g servmon -m 0750 /etc/servmon /var/lib/servmon
sudo install -m 0640 .env.example /etc/servmon/servmon.env  # then edit
sudo install -m 0644 deploy/servmon.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now servmon
```

Use `deploy/install.sh --role agent` (or `deploy/servmon-agent.service`) for an agent. The default units run unprivileged and with hardening. Writing history/settings under `/var/lib/servmon` requires that directory to belong to the `servmon` user. If Docker features are needed, add `servmon` to the `docker` group.

Upgrades (local or after `scp`):

```sh
sudo ./deploy/update.sh /path/to/servmon          # restarts servmon
sudo ./deploy/update.sh --unit servmon-agent …    # agent unit
```

### Continuous deployment (GitHub Actions → SSH → systemd)

On every push to `main` (and via **Actions → Deploy → Run workflow**), CI:

1. runs `go vet` / `go test`;
2. cross-builds a static Linux binary;
3. copies it to the server over SSH;
4. runs `sudo /usr/local/lib/servmon/update.sh` (atomic replace + restart + rollback on failure).

#### 1. Server once

Create a deploy user with SSH key auth (example user name `deploy`):

```sh
sudo adduser --disabled-password --gecos '' deploy
sudo mkdir -p /home/deploy/.ssh
sudo nano /home/deploy/.ssh/authorized_keys   # paste the public key
sudo chown -R deploy:deploy /home/deploy/.ssh
sudo chmod 700 /home/deploy/.ssh
sudo chmod 600 /home/deploy/.ssh/authorized_keys
```

Allow passwordless deploy commands (edit the user name if needed):

```sh
# from the repo on the server, or curl the raw file
sudo sed 's/^deploy /deploy /' deploy/sudoers.servmon-deploy \
  | sudo tee /etc/sudoers.d/servmon-deploy >/dev/null
sudo chmod 440 /etc/sudoers.d/servmon-deploy
sudo visudo -cf /etc/sudoers.d/servmon-deploy
```

First install (binary + unit + env template). Either copy a release binary to the host and run:

```sh
sudo ./deploy/install.sh --binary ./servmon-linux-amd64 --role standalone
sudoedit /etc/servmon/servmon.env    # set BOT_TOKEN and ADMIN_IDS
sudo systemctl start servmon
```

…or, after secrets below are set, run **Actions → Deploy → setup=true** once, then fill `/etc/servmon/servmon.env` and `systemctl start servmon`.

#### 2. GitHub repository secrets

**Settings → Secrets and variables → Actions** on [MelDxKviel/servmon-bot](https://github.com/MelDxKviel/servmon-bot):

| Secret | Required | Description |
|---|---|---|
| `DEPLOY_HOST` | yes | Server hostname or IP |
| `DEPLOY_USER` | yes | SSH user (e.g. `deploy`) |
| `DEPLOY_SSH_KEY` | yes | Private key (PEM/OpenSSH) matching `authorized_keys` |
| `DEPLOY_PORT` | no | SSH port (default `22`) |
| `DEPLOY_ARCH` | no | `amd64` (default) or `arm64` |
| `DEPLOY_UNIT` | no | `servmon` (default) or `servmon-agent` |
| `DEPLOY_KNOWN_HOSTS` | recommended | Output of `ssh-keyscan -p PORT -H HOST` |

Do **not** put `BOT_TOKEN` in GitHub secrets for this flow — it lives only in `/etc/servmon/servmon.env` on the server.

Generate a deploy key pair on your laptop if needed:

```sh
ssh-keygen -t ed25519 -C servmon-deploy -f servmon-deploy -N ""
# public → server authorized_keys
# private → GitHub secret DEPLOY_SSH_KEY (full file contents)
ssh-keyscan -p 22 -H YOUR_HOST
# paste → DEPLOY_KNOWN_HOSTS
```

#### 3. Day-to-day

```text
git push origin main   →  CI test + build + SSH update + systemctl restart
```

Manual run: **Actions → Deploy → Run workflow** (pick arch / unit / first-time setup).

### Docker

```sh
cp .env.example .env
docker compose -f deploy/docker-compose.yml up -d --build
```

Host metrics use read-only `/proc` and `/sys` mounts. `/exec` in Docker runs inside the container. Docker actions require a writable Docker socket. Tag releases also publish multi-arch images to `ghcr.io/<owner>/servmon-bot` (see `.github/workflows/release.yml`).

## Security

1. Telegram updates are ignored unless the sender is in `ADMIN_IDS`.
2. Agent tokens must be unique, random, stored with mode `0600`, and transported over TLS/VPN/SSH.
3. `/exec` and systemd control are off by default; `/exec` is confirmed, timed out, limited and audited.
4. Run as the dedicated unprivileged `servmon` user. Use narrow sudo rules only when unavoidable.
5. Docker socket access is root-equivalent. Do not enable it unless needed.
6. `hosts.json`, bot tokens, agent tokens, SQLite files and settings are ignored by git.
7. `insecure_skip_verify` exists for temporary lab setups only and should not be used in production.

## Development

```sh
make fmt
make test
make vet
make lint
make cross
```

Project packages include `target` (local/remote clients and agent API), `history`, `chart`, `settings`, `service`, `checks`, `alerts`, `system`, `docker`, `executor` and `bot`.

## License

MIT
