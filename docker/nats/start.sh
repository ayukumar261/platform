#!/bin/sh
set -eu

nats-server "$@" &
server_pid=$!

# Stop NATS on exit
stop_server() {
  kill -TERM "$server_pid" 2>/dev/null || true
  wait "$server_pid" || true
}
trap stop_server EXIT
trap 'exit 0' TERM INT

# Wait for JetStream
until wget -q -O /dev/null 'http://127.0.0.1:8222/healthz?js-enabled-only=true'; do
  kill -0 "$server_pid" || exit 1
  sleep 1
done

# Update a stream if it exists, or create it
ensure_stream() {
  if nats stream info "$1" >/dev/null 2>&1; then
    nats stream edit "$1" --config "$2" --force
  else
    nats stream add "$1" --config "$2"
  fi
}

# Update a consumer if it exists, or create it
ensure_consumer() {
  if nats consumer info "$1" "$2" >/dev/null 2>&1; then
    nats consumer edit "$1" "$2" --config "$3" --force
  else
    nats consumer add "$1" "$2" --config "$3"
  fi
}

# Store call events for the worker
ensure_stream CALL_EVENTS /etc/nats/call-events.json
ensure_consumer CALL_EVENTS worker /etc/nats/worker.json

# Queue call requests for the bridge
ensure_stream CALL_REQUESTS /etc/nats/call-requests.json
ensure_consumer CALL_REQUESTS bridge /etc/nats/bridge.json

# Keep running until NATS stops
wait "$server_pid"
