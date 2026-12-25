// Node.js
import assert from "node:assert/strict";
import { test } from "node:test";

// Protobuf
import { create, type MessageInitShape, toBinary } from "@bufbuild/protobuf";
import { timestampDate, timestampFromDate } from "@bufbuild/protobuf/wkt";

// Call Events
import {
  AnsweredBy,
  CallEventSchema,
  Direction,
  EndedBy,
} from "@repo/proto/calls/v1/events";

// Handlers
import { parseCallEvent } from "./schema.ts";

// Constants
const EVENT_ID = "0b6f7c1e-2d3a-4b5c-8d9e-0f1a2b3c4d5e";
const CALL_ID = "20bcefc3-f22d-5e65-a10c-ab17eb921376";
const OCCURRED_AT = new Date("2026-12-05T12:00:00.000Z");

/**
 * encode builds a valid call event with the given fields and encodes it.
 *
 * @param fields - The payload, and any fields that replace the defaults.
 * @returns The Protobuf bytes.
 */
function encode(fields: MessageInitShape<typeof CallEventSchema>): Uint8Array {
  return toBinary(
    CallEventSchema,
    create(CallEventSchema, {
      id: EVENT_ID,
      callId: CALL_ID,
      occurredAt: timestampFromDate(OCCURRED_AT),
      ...fields,
    }),
  );
}

test("a valid event keeps its IDs, time, and payload", () => {
  const event = parseCallEvent(
    encode({ event: { case: "agentSaid", value: { text: "Hello" } } }),
  );

  assert.equal(event.id, EVENT_ID);
  assert.equal(event.callId, CALL_ID);
  assert.deepEqual(timestampDate(event.occurredAt), OCCURRED_AT);
  assert.ok(event.event.case === "agentSaid");
  assert.equal(event.event.value.text, "Hello");
});

test("events with a known direction, answered_by, or ended_by are accepted", () => {
  assert.doesNotThrow(() =>
    parseCallEvent(
      encode({
        event: { case: "callStarted", value: { direction: Direction.INBOUND } },
      }),
    ),
  );
  assert.doesNotThrow(() =>
    parseCallEvent(
      encode({
        event: { case: "callAnswered", value: { answeredBy: AnsweredBy.SIP } },
      }),
    ),
  );
  assert.doesNotThrow(() =>
    parseCallEvent(
      encode({ event: { case: "callEnded", value: { endedBy: EndedBy.SIP } } }),
    ),
  );
});

test("bytes that are not a call event are rejected", () => {
  assert.throws(() => parseCallEvent(new Uint8Array([1, 2, 3])));
});

test("events without an ID, call ID, time, or payload are rejected", () => {
  const payload = { case: "participantLeft", value: {} } as const;
  assert.throws(
    () => parseCallEvent(encode({ id: "", event: payload })),
    /Invalid event ID/,
  );
  assert.throws(
    () => parseCallEvent(encode({ callId: "call-1", event: payload })),
    /Invalid call ID/,
  );
  assert.throws(
    () => parseCallEvent(encode({ occurredAt: undefined, event: payload })),
    /Missing occurred_at/,
  );
  assert.throws(() => parseCallEvent(encode({})), /Missing payload/);
});

test("events with an unspecified direction, answered_by, or ended_by are rejected", () => {
  assert.throws(
    () => parseCallEvent(encode({ event: { case: "callStarted", value: {} } })),
    /Invalid direction/,
  );
  assert.throws(
    () =>
      parseCallEvent(encode({ event: { case: "callAnswered", value: {} } })),
    /Invalid answered_by/,
  );
  assert.throws(
    () => parseCallEvent(encode({ event: { case: "callEnded", value: {} } })),
    /Invalid ended_by/,
  );
});
