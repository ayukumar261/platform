// Node.js
import assert from "node:assert/strict";
import { test } from "node:test";

// NATS
import type { JetStreamClient } from "@nats-io/jetstream";

// Protobuf
import { fromBinary, toJson } from "@bufbuild/protobuf";

// Call Requests
import { CallRequestSchema, Carrier } from "@repo/proto/calls/v1/requests";
import { Provider } from "@repo/proto/calls/v1/events";

// Clients
import { callRequestPublisher } from "./nats.ts";

// Constants
const REQUEST = {
  callId: "7f89fb58-646e-44f1-b91c-a430c06bc912",
  from: "+15550000000",
  to: "+15551234567",
  carrier: Carrier.TWILIO,
  provider: Provider.CARTESIA,
  providerAgentId: "agent_123",
};

test("a call request is sent once with its call ID as the message ID", async (t) => {
  const publish = t.mock.fn<JetStreamClient["publish"]>(async () => ({
    stream: "CALL_REQUESTS",
    seq: 1,
    duplicate: false,
  }));

  await callRequestPublisher({ publish })(REQUEST);

  assert.equal(publish.mock.callCount(), 1);
  const [subject, data, options] = publish.mock.calls[0]!.arguments;
  assert.equal(subject, "call_requests.v1");
  assert.deepEqual(options, {
    msgID: REQUEST.callId,
    expect: { streamName: "CALL_REQUESTS" },
  });
  assert.ok(data instanceof Uint8Array);
  assert.deepEqual(
    toJson(CallRequestSchema, fromBinary(CallRequestSchema, data)),
    {
      callId: REQUEST.callId,
      from: "+15550000000",
      to: "+15551234567",
      carrier: "CARRIER_TWILIO",
      provider: "PROVIDER_CARTESIA",
      providerAgentId: "agent_123",
    },
  );
});

test("an unconfirmed call request becomes nats_unavailable and keeps its cause", async () => {
  const cause = new Error("timeout");
  const publish = callRequestPublisher({
    async publish() {
      throw cause;
    },
  });
  await assert.rejects(publish(REQUEST), {
    name: "ServiceUnavailableError",
    code: "nats_unavailable",
    cause,
  });
});
