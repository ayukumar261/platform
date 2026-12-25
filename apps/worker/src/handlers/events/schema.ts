// Protobuf
import { fromBinary } from "@bufbuild/protobuf";
import type { Timestamp } from "@bufbuild/protobuf/wkt";

// Call Events
import {
  AnsweredBy,
  type CallEvent,
  CallEventSchema,
  Direction,
  EndedBy,
} from "@repo/proto/calls/v1/events";

// Constants
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const DIRECTIONS = [Direction.INBOUND, Direction.OUTBOUND];
const ANSWERED_BY = [AnsweredBy.AGENT, AnsweredBy.SIP];
const ENDED_BY = [EndedBy.AGENT, EndedBy.SIP, EndedBy.PLATFORM];

export type ParsedCallEvent = CallEvent & {
  occurredAt: Timestamp;
  event: Exclude<CallEvent["event"], { case: undefined }>;
};

/**
 * parseCallEvent decodes a JetStream message and checks it can be stored.
 *
 * @param data - The Protobuf bytes from the bridge.
 * @returns The checked event.
 * @throws Error when the bytes cannot be decoded or a field is invalid.
 */
export function parseCallEvent(data: Uint8Array): ParsedCallEvent {
  const event = fromBinary(CallEventSchema, data);
  if (!UUID.test(event.id)) throw new Error("Invalid event ID");
  if (!UUID.test(event.callId)) throw new Error("Invalid call ID");
  if (!event.occurredAt) throw new Error("Missing occurred_at");
  if (!event.event.case) throw new Error("Missing payload");

  // Reject values that the calls table does not accept
  if (
    event.event.case === "callStarted" &&
    !DIRECTIONS.includes(event.event.value.direction)
  ) {
    throw new Error("Invalid direction");
  }
  if (
    event.event.case === "callAnswered" &&
    !ANSWERED_BY.includes(event.event.value.answeredBy)
  ) {
    throw new Error("Invalid answered_by");
  }
  if (
    event.event.case === "callEnded" &&
    !ENDED_BY.includes(event.event.value.endedBy)
  ) {
    throw new Error("Invalid ended_by");
  }
  return event as ParsedCallEvent;
}
