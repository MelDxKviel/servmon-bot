#!/usr/bin/env bash
# First-time bootstrap of servmon on a Linux host (standalone/hub or agent).
# Idempotent: safe to re-run. Does not overwrite an existing env file.
#
# Usage (as root or via sudo):
#   ./deploy/install.sh [--binary /path/to/servmon] [--role standalone|agent] [--start]
#
# After install, edit /etc/servmon/servmon.env (or agent.env), then:
#   systemctl enable --now servmon
#   # or: systemctl enable --now servmon-agent

set -euo pipefail

BINARY_SRC=""
ROLE="standalone"
START=0
UNIT_NAME="servmon"
ENV_NAME="servmon.env"
UNIT_SRC=""

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --binary)
      BINARY_SRC="${2:-}"
      shift 2
      ;;
    --role)
      ROLE="${2:-}"
      shift 2
      ;;
    --start)
      START=1
      shift
      ;;
    -h|--help)
      sed -n '2,12p' "$0"
      exit 0
      ;;
    *)
      echo "unknown argument: $1" >&2
      exit 2
      ;;
  esac
done

if [[ "$(id -u)" -ne 0 ]]; then
  echo "run as root (or sudo)" >&2
  exit 1
fi

case "$ROLE" in
  standalone|hub)
    UNIT_NAME="servmon"
    ENV_NAME="servmon.env"
    UNIT_SRC="${SCRIPT_DIR}/servmon.service"
    ;;
  agent)
    UNIT_NAME="servmon-agent"
    ENV_NAME="agent.env"
    UNIT_SRC="${SCRIPT_DIR}/servmon-agent.service"
    ;;
  *)
    echo "role must be standalone, hub, or agent (got: $ROLE)" >&2
    exit 2
    ;;
esac

if [[ -z "$BINARY_SRC" ]]; then
  for candidate in \
    "${REPO_ROOT}/servmon" \
    "${REPO_ROOT}/dist/servmon-linux-amd64" \
    "${REPO_ROOT}/dist/servmon-linux-arm64" \
    /tmp/servmon.new
  do
    if [[ -f "$candidate" ]]; then
      BINARY_SRC="$candidate"
      break
    fi
  done
fi

if [[ -z "$BINARY_SRC" || ! -f "$BINARY_SRC" ]]; then
  echo "binary not found; pass --binary /path/to/servmon" >&2
  exit 1
fi

if [[ ! -f "$UNIT_SRC" ]]; then
  echo "unit file missing: $UNIT_SRC" >&2
  exit 1
fi

echo "==> creating servmon system user"
if ! id -u servmon >/dev/null 2>&1; then
  useradd --system --no-create-home --shell /usr/sbin/nologin servmon
fi

# Docker socket access (optional). Ignore if docker group is absent.
if getent group docker >/dev/null 2>&1; then
  usermod -aG docker servmon || true
fi

echo "==> creating directories"
install -d -o root -g root -m 0755 /etc/servmon
install -d -o servmon -g servmon -m 0750 /var/lib/servmon

ENV_PATH="/etc/servmon/${ENV_NAME}"
if [[ ! -f "$ENV_PATH" ]]; then
  echo "==> writing env template ${ENV_PATH} (edit before start)"
  if [[ -f "${REPO_ROOT}/.env.example" ]]; then
    install -o root -g servmon -m 0640 "${REPO_ROOT}/.env.example" "$ENV_PATH"
  else
    cat >"$ENV_PATH" <<'EOF'
ROLE=standalone
NODE_ID=local
BOT_TOKEN=
ADMIN_IDS=
HISTORY_DB=/var/lib/servmon/servmon.db
SETTINGS_FILE=/var/lib/servmon/settings.json
LOG_LEVEL=info
EOF
    chown root:servmon "$ENV_PATH"
    chmod 0640 "$ENV_PATH"
  fi
  if [[ "$ROLE" == "agent" ]]; then
    # Prefer agent-oriented defaults when bootstrapping from the shared example.
    sed -i \
      -e 's/^ROLE=.*/ROLE=agent/' \
      -e 's/^# AGENT_LISTEN=.*/AGENT_LISTEN=127.0.0.1:9080/' \
      -e 's/^# AGENT_TOKEN=.*/AGENT_TOKEN=/' \
      "$ENV_PATH" 2>/dev/null || true
  elif [[ "$ROLE" == "hub" ]]; then
    sed -i \
      -e 's/^ROLE=.*/ROLE=hub/' \
      -e 's|^# HOSTS_FILE=.*|HOSTS_FILE=/etc/servmon/hosts.json|' \
      "$ENV_PATH" 2>/dev/null || true
  fi
else
  echo "==> keeping existing ${ENV_PATH}"
fi

echo "==> installing binary -> /usr/local/bin/servmon"
install -o root -g root -m 0755 "$BINARY_SRC" /usr/local/bin/servmon

echo "==> installing systemd unit ${UNIT_NAME}.service"
install -o root -g root -m 0644 "$UNIT_SRC" "/etc/systemd/system/${UNIT_NAME}.service"
systemctl daemon-reload
systemctl enable "${UNIT_NAME}.service"

if [[ "$START" -eq 1 ]]; then
  if grep -Eq '^(BOT_TOKEN|AGENT_TOKEN)=$|# BOT_TOKEN=|^BOT_TOKEN=\s*$' "$ENV_PATH" 2>/dev/null; then
    # Soft check: empty tokens are common right after template install.
    if ! grep -Eq '^(BOT_TOKEN|AGENT_TOKEN)=.+' "$ENV_PATH"; then
      echo "warning: ${ENV_PATH} still looks unconfigured; starting anyway" >&2
    fi
  fi
  systemctl restart "${UNIT_NAME}.service"
  systemctl --no-pager --full status "${UNIT_NAME}.service" || true
else
  echo
  echo "Install complete. Next steps:"
  echo "  1. Edit ${ENV_PATH} (BOT_TOKEN + ADMIN_IDS for standalone/hub, AGENT_TOKEN for agent)"
  echo "  2. systemctl start ${UNIT_NAME}"
  echo "  3. journalctl -u ${UNIT_NAME} -f"
fi
