# servmon-bot

A lightweight Telegram bot for monitoring **a single server**. It runs *on* the
server it watches and gives the owner live metrics, Docker control, optional
shell execution and threshold-based alerts — all from a single static Go binary
(~15 MB, ~20–30 MB RAM).

## Features

- **System monitoring** — CPU, RAM/swap, disks per mount point, load average,
  uptime, network counters/speed, temperatures (when available), top processes.
- **Docker** — list containers, per-container stats (CPU%/mem/net), start / stop
  / restart (with confirmation), and tailing logs.
- **Command execution** — run shell commands and get stdout/stderr back
  (admin-only, disabled by default, with timeout, output limits and audit log).
- **Alerting** — background threshold checks (CPU/RAM/disk/load) and container
  liveness with cooldown and "recovered" notifications.
- **Access control** — only allowlisted Telegram user IDs are served; every
  admin action and every `/exec` is written to the audit log.

## Commands

| Command | Action |
|---|---|
| `/start`, `/help` | Greeting, command list and the main inline menu |
| `/status` | Dashboard: CPU, RAM, swap, disks, load, uptime, hostname (🔄 Refresh) |
| `/cpu` | CPU detail with per-core bars |
| `/mem` | Memory and swap |
| `/disk` | All mount points with progress bars |
| `/net` | Network counters and speed |
| `/top` | Top processes (toggle CPU / RAM) |
| `/uptime` | Uptime, boot time, host info |
| `/docker` | Container list with inline actions |
| `/logs <name> [lines]` | Container logs (default 50 lines) |
| `/exec <cmd>` | Run a command (if enabled, admin only) |
| `/alerts` | Current thresholds and rule state |

Most dashboards update in place via the **Refresh** button instead of posting new
messages. Stop/restart of a container asks for confirmation first.

## Quick start

1. Create a bot with [@BotFather](https://t.me/BotFather) and copy the token.
2. Find your numeric user ID (e.g. via [@userinfobot](https://t.me/userinfobot)).
3. Configure and run:

```sh
cp .env.example .env
# edit .env: set BOT_TOKEN and ADMIN_IDS
make build
set -a; . ./.env; set +a   # export the env
./servmon
```

## Configuration

All configuration is via environment variables (12-factor). See
[`.env.example`](.env.example) for the full annotated list.

| Variable | Default | Description |
|---|---|---|
| `BOT_TOKEN` | — | **Required.** Bot token |
| `ADMIN_IDS` | — | **Required.** Comma-separated allowlisted user IDs |
| `ALERT_CHAT_ID` | first admin | Where alerts are sent |
| `POLL_INTERVAL` | `60s` | Alert polling period |
| `CPU_THRESHOLD` | `90` | CPU % alert threshold |
| `MEM_THRESHOLD` | `90` | RAM % alert threshold |
| `DISK_THRESHOLD` | `90` | Disk % alert threshold (per mount) |
| `LOAD_THRESHOLD` | `0` | Load(1m) threshold; `0` disables |
| `ALERT_COOLDOWN` | `15m` | Minimum gap between repeat alerts |
| `WATCH_CONTAINERS` | all | Container names to watch (empty = all) |
| `EXEC_ENABLED` | `false` | Master switch for `/exec` |
| `EXEC_TIMEOUT` | `30s` | Per-command timeout |
| `EXEC_SHELL` | `/bin/sh` | Shell used for `-c` |
| `EXEC_ALLOWLIST` | empty | If set, only these first tokens are allowed |
| `EXEC_MAX_OUTPUT` | `8000` | Output chars before sending as a file |
| `DOCKER_ENABLED` | `true` | Enable Docker features |
| `DOCKER_SOCKET` | `/var/run/docker.sock` | Docker socket path |
| `DOCKER_API_VERSION` | `v1.43` | Engine API version |
| `HOST_PROC` | empty | For containers: path to host `/proc` |
| `HOST_SYS` | empty | For containers: path to host `/sys` |
| `LOG_LEVEL` | `info` | `debug` / `info` / `warn` / `error` |

## Deployment

There is an important fork between the two options regarding **host visibility**
and where `/exec` runs:

### systemd (bare binary) — recommended

Best when you want full host visibility and to run commands **on the host
itself**. The binary sees the real `/proc`, `/sys`, real disks, and `/exec` runs
in the host context.

```sh
make build
sudo install -m 0755 servmon /usr/local/bin/servmon

sudo useradd --system --no-create-home --shell /usr/sbin/nologin servmon
sudo mkdir -p /etc/servmon
sudo cp .env.example /etc/servmon/servmon.env   # then edit it
sudo chmod 600 /etc/servmon/servmon.env
sudo chown servmon:servmon /etc/servmon/servmon.env

sudo cp deploy/servmon.service /etc/systemd/system/servmon.service
sudo systemctl daemon-reload
sudo systemctl enable --now servmon
journalctl -u servmon -f
```

For Docker features, add the user to the `docker` group
(`sudo usermod -aG docker servmon`) — note this is **root-equivalent**.

### Docker

Easier to roll out, but with caveats:

- Host metrics require mounting `/proc` and `/sys` and setting `HOST_PROC` /
  `HOST_SYS` (already wired in the compose file).
- `/exec` runs **inside the container**, not on the host.
- Docker features need the socket mounted (root-equivalent — see below).
- `/top` only sees host processes if you add `pid: host`.

```sh
cp .env.example .env   # set BOT_TOKEN, ADMIN_IDS
docker compose -f deploy/docker-compose.yml up -d --build
```

## Security

This tool can have full access to your server. Security is built into the design,
but you must deploy it responsibly:

1. **Allowlist** — only `ADMIN_IDS` are served; everyone else is ignored.
2. **`/exec` is off by default.** Enabling it allows arbitrary shell commands;
   the bot logs a warning at startup when it's on.
3. **`EXEC_ALLOWLIST`** restricts `/exec` to specific commands (by first token).
4. **Timeout + output limits** apply to every command.
5. **Audit log** — all admin actions and every `/exec` (user, command, exit code,
   duration) are logged via `slog`.
6. **Run unprivileged.** Use a dedicated `servmon` user. If a task needs
   elevation, add a narrow `sudoers` rule for that specific command — do **not**
   run the bot as root.
7. **Keep secrets out of git.** `.env` is gitignored; `.env.example` holds no
   values. Use the systemd `EnvironmentFile` or Docker secrets.
8. **Destructive actions are confirmed** (container stop/restart).
9. **The Docker socket is root-equivalent.** Mounting `docker.sock` grants full
   control of the host. Only enable Docker features if you actually need them.

## Development

```sh
make test     # unit tests
make vet      # go vet
make lint     # golangci-lint (if installed)
make cross    # static linux amd64 + arm64 binaries into dist/
```

### Project layout

```
cmd/servmon          bootstrap, DI, signal handling
internal/config      env config + validation
internal/system      gopsutil collectors
internal/docker      thin HTTP-over-socket Engine API client + log demux
internal/executor    command runner (timeout, allowlist, limits, audit)
internal/alerts      ticker engine, thresholds, cooldown
internal/bot         telego wiring, middleware, handlers, formatting, keyboards
deploy               Dockerfile, docker-compose.yml, systemd unit
```

> Note: handlers live directly in `internal/bot` (as `*_handlers.go`) rather than
> a nested `handlers` sub-package, so they can share the unexported formatting and
> keyboard helpers without exporting the whole rendering surface.

## Testing checklist (manual)

- `/status` on a real machine renders correctly.
- `/docker` lists containers; start/stop a throwaway container.
- `/exec echo ok` (with `EXEC_ENABLED=true`).
- Trigger an alert (e.g. `stress` or fill a tmpfs) and confirm the push plus the
  recovered notification.

## License

MIT
