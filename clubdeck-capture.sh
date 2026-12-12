#!/bin/bash
# Kills any running Clubdeck, starts it with debugging ports, then shows every
# request/response live while logging it to disk.
#
#   ./clubdeck-capture.sh                       everything
#   ./clubdeck-capture.sh --api                 skip images, fonts, scripts
#   ./clubdeck-capture.sh --filter clubhouseapi only matching URLs
#
# Any extra arguments are passed to clubdeck-net.mjs. Ctrl-C stops the capture;
# Clubdeck keeps running.
#
# Each run writes two files to clubdeck-api/logs/:
#   <timestamp>.log    what you see on screen
#   <timestamp>.jsonl  full untruncated records (contains your auth token)

set -u

APP="Clubdeck"
PORT="${CLUBDECK_PORT:-9333}"
NODE_PORT="${CLUBDECK_NODE_PORT:-9334}"
DIR="$(cd "$(dirname "$0")" && pwd)"
VIEWER="$DIR/clubdeck-net.mjs"
LOG_DIR="$DIR/clubdeck-api/logs"
STAMP="$(date +%Y%m%d-%H%M%S)"
LOG="$LOG_DIR/$STAMP.log"
JSONL="$LOG_DIR/$STAMP.jsonl"

say() { printf '[%s] %s\n' "$(date +%H:%M:%S)" "$*" >&2; }
die() { say "error: $*"; exit 1; }
running() { pgrep -x "$APP" >/dev/null; }
port_up() { curl -s -o /dev/null --max-time 1 "http://127.0.0.1:$1/json/version"; }

command -v node >/dev/null || die "node is not installed"
[ -f "$VIEWER" ] || die "cannot find $VIEWER"
mkdir -p "$LOG_DIR" || die "cannot create $LOG_DIR"

# 1. Kill the running app: ask nicely, then force.
if running; then
  say "Quitting ${APP}..."
  osascript -e "quit app \"${APP}\"" >/dev/null 2>&1
  for _ in $(seq 1 25); do running || break; sleep 0.2; done
  if running; then pkill -x "$APP"; for _ in $(seq 1 15); do running || break; sleep 0.2; done; fi
  if running; then pkill -9 -x "$APP"; sleep 0.5; fi
  running && die "could not kill $APP"
fi

# 2. The ports must be free now, or something else owns them.
for p in "$PORT" "$NODE_PORT"; do
  owner="$(lsof -nP -iTCP:"$p" -sTCP:LISTEN -Fc 2>/dev/null | sed -n 's/^c//p' | head -1)"
  [ -z "$owner" ] || die "port $p is in use by \"$owner\"; set CLUBDECK_PORT / CLUBDECK_NODE_PORT"
done

# 3. Start with debugging ports and wait for both to open.
say "Starting ${APP} with debugging ports $PORT (windows) and $NODE_PORT (main process)..."
open -a "$APP" --args "--remote-debugging-port=$PORT" "--inspect=$NODE_PORT" || die "could not launch $APP"
for _ in $(seq 1 400); do
  port_up "$PORT" && port_up "$NODE_PORT" && break
  sleep 0.05
done
port_up "$NODE_PORT" || die "${APP} never opened port $NODE_PORT"

# 4. Capture: live on screen, copied to the log, full records to the .jsonl.
say "Logging to $LOG"
say "Full records in $JSONL"
node "$VIEWER" --app "$APP" --port "$PORT" --node-port "$NODE_PORT" --no-launch --save "$JSONL" "$@" 2>&1 | tee "$LOG"
status=${PIPESTATUS[0]}
say "Capture stopped. Log: $LOG"
exit "$status"
