#!/usr/bin/env bash
# Atomic binary update + systemd restart. Used by CI/CD and manual upgrades.
#
# Usage (as root or via sudo):
#   update.sh [--unit servmon|servmon-agent] [/path/to/new-binary]
#
# Default binary path: /tmp/servmon.new
# Default unit: servmon (or SERVMON_UNIT)

set -euo pipefail

NEW_BINARY="/tmp/servmon.new"
UNIT="${SERVMON_UNIT:-servmon}"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --unit)
      UNIT="${2:-}"
      shift 2
      ;;
    -h|--help)
      sed -n '2,10p' "$0"
      exit 0
      ;;
    -*)
      echo "unknown argument: $1" >&2
      exit 2
      ;;
    *)
      NEW_BINARY="$1"
      shift
      ;;
  esac
done

if [[ "$(id -u)" -ne 0 ]]; then
  echo "run as root (or sudo)" >&2
  exit 1
fi

case "$UNIT" in
  servmon|servmon-agent) ;;
  *)
    echo "unit must be servmon or servmon-agent (got: $UNIT)" >&2
    exit 2
    ;;
esac

if [[ ! -f "$NEW_BINARY" ]]; then
  echo "new binary not found: $NEW_BINARY" >&2
  exit 1
fi

chmod +x "$NEW_BINARY" 2>/dev/null || true

if command -v file >/dev/null 2>&1; then
  if ! file "$NEW_BINARY" | grep -qi 'ELF'; then
    echo "refusing to install non-ELF file: $NEW_BINARY" >&2
    exit 1
  fi
fi

TARGET="/usr/local/bin/servmon"
BACKUP="/usr/local/bin/servmon.prev"
STAGING="/usr/local/bin/servmon.new"

echo "==> staging ${NEW_BINARY} -> ${STAGING}"
install -o root -g root -m 0755 "$NEW_BINARY" "$STAGING"

if [[ -f "$TARGET" ]]; then
  echo "==> backup ${TARGET} -> ${BACKUP}"
  cp -f "$TARGET" "$BACKUP"
fi

echo "==> replacing ${TARGET}"
mv -f "$STAGING" "$TARGET"

echo "==> restarting ${UNIT}"
systemctl daemon-reload
systemctl restart "${UNIT}.service"

# Give the process a moment to crash if config/binary is broken.
sleep 2
if ! systemctl is-active --quiet "${UNIT}.service"; then
  echo "ERROR: ${UNIT} failed to stay active" >&2
  systemctl --no-pager --full status "${UNIT}.service" || true
  journalctl -u "${UNIT}" -n 50 --no-pager || true
  if [[ -f "$BACKUP" ]]; then
    echo "==> rolling back to ${BACKUP}" >&2
    cp -f "$BACKUP" "$TARGET"
    systemctl restart "${UNIT}.service" || true
  fi
  exit 1
fi

echo "==> ${UNIT} is active"
systemctl --no-pager --full status "${UNIT}.service" | head -n 15 || true
ls -l "$TARGET"

if [[ "$NEW_BINARY" == /tmp/* ]]; then
  rm -f "$NEW_BINARY"
fi

echo "update ok"
