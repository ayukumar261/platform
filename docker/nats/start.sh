#!/bin/sh
set -eu

rm -f /tmp/call-events-ready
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

# Update the stream if it exists, or create it
if nats stream info CALL_EVENTS >/dev/null 2>&1; then
  nats stream edit CALL_EVENTS --config /etc/nats/call-events.json --force
else
  nats stream add CALL_EVENTS --config /etc/nats/call-events.json
fi

# Update the consumer if it exists, or create it
if nats consumer info CALL_EVENTS worker >/dev/null 2>&1; then
  nats consumer edit CALL_EVENTS worker --config /etc/nats/worker.json --force
else
  nats consumer add CALL_EVENTS worker --config /etc/nats/worker.json
fi

# Signal readiness to Docker Compose
touch /tmp/call-events-ready
wait "$server_pid"
