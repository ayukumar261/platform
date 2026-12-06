FROM natsio/nats-box:0.20.2 AS cli

FROM nats:2.14-alpine
COPY --from=cli /usr/local/bin/nats /usr/local/bin/nats

# Limit events to 7 days or 256 MiB
COPY <<'JSON' /etc/nats/call-events.json
{
  "name": "CALL_EVENTS",
  "subjects": ["calls.v1.*"],
  "storage": "file",
  "num_replicas": 1,
  "retention": "limits",
  "max_age": 604800000000000,
  "max_bytes": 268435456,
  "discard": "old"
}
JSON

# Redeliver events until the worker stores them
COPY <<'JSON' /etc/nats/worker.json
{
  "durable_name": "worker",
  "ack_policy": "explicit",
  "deliver_policy": "all",
  "ack_wait": 30000000000,
  "max_deliver": -1
}
JSON

COPY --chmod=755 start.sh /usr/local/bin/start-nats
ENTRYPOINT ["/usr/local/bin/start-nats"]

# Enable JetStream and monitoring
CMD ["-js", "-sd", "/data", "-m", "8222"]
