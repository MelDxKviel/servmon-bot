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

```sh
make build
sudo install -m 0755 servmon /usr/local/bin/servmon
sudo useradd --system --no-create-home --shell /usr/sbin/nologin servmon
sudo install -d -o servmon -g servmon -m 0750 /etc/servmon /var/lib/servmon
sudo install -m 0600 .env.example /etc/servmon/servmon.env  # then edit
sudo install -m 0644 deploy/servmon.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now servmon
```

Use `deploy/servmon-agent.service` for an agent. The default units run unprivileged and with hardening. Writing history/settings under `/var/lib/servmon` requires that directory to belong to the `servmon` user.

### Docker

```sh
cp .env.example .env
docker compose -f deploy/docker-compose.yml up -d --build
```

Host metrics use read-only `/proc` and `/sys` mounts. `/exec` in Docker runs inside the container. Docker actions require a writable Docker socket.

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
