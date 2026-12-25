// Kysely
import type { Updateable } from "kysely";

// Protobuf
import { type JsonObject, toJson } from "@bufbuild/protobuf";
import { timestampDate } from "@bufbuild/protobuf/wkt";

// Call Events
import {
  AnsweredBy,
  CallEventSchema,
  Direction,
  EndedBy,
} from "@repo/proto/calls/v1/events";

// Clients
import type { Database } from "../../clients/database.ts";
import type { Calls } from "../../clients/database.types.ts";

// Handlers
import type { ParsedCallEvent } from "./schema.ts";

// Constants
const DIRECTIONS: Partial<Record<Direction, string>> = {
  [Direction.INBOUND]: "inbound",
  [Direction.OUTBOUND]: "outbound",
};
const ANSWERED_BY: Partial<Record<AnsweredBy, string>> = {
  [AnsweredBy.AGENT]: "agent",
  [AnsweredBy.SIP]: "sip",
};
const ENDED_BY: Partial<Record<EndedBy, string>> = {
  [EndedBy.AGENT]: "agent",
  [EndedBy.SIP]: "sip",
  [EndedBy.PLATFORM]: "platform",
};

/**
 * storeCallEvent saves an event and copies its fields onto its call.
 *
 * The steps are:
 * 1. Create the call's row if it is missing.
 * 2. Save the event as JSON unless it is already saved.
 * 3. Set the event's columns on the call's row.
 *
 * The steps share one transaction. Duplicate or out-of-order events are safe,
 * because each column comes from one event per call.
 *
 * @param database - The database that stores calls.
 * @param event - The checked event.
 * @returns Resolves once the transaction commits.
 * @throws Error when PostgreSQL fails or rejects a query.
 */
export async function storeCallEvent(
  database: Database,
  event: ParsedCallEvent,
): Promise<void> {
  // Name the event after its Protobuf payload field
  const type = CallEventSchema.field[event.event.case]!.name;

  // Turn the event into JSON with snake_case keys
  const json = toJson(CallEventSchema, event, {
    useProtoFieldName: true,
    alwaysEmitImplicit: true,
  }) as JsonObject;
  const occurredAt = timestampDate(event.occurredAt);

  // Pick the call columns that this event fills in
  let call: Updateable<Calls> = {};
  switch (event.event.case) {
    // Record who called whom
    case "callStarted":
      call = {
        direction: DIRECTIONS[event.event.value.direction],
        from: event.event.value.from,
        to: event.event.value.to,
      };
      break;

    // Record when the call was answered and who answered
    case "callAnswered":
      call = {
        answeredAt: occurredAt,
        answeredBy: ANSWERED_BY[event.event.value.answeredBy],
      };
      break;

    // Record when the call ended and who hung up
    case "callEnded":
      call = {
        endedAt: occurredAt,
        endedBy: ENDED_BY[event.event.value.endedBy],
      };
      break;

    // Record when the call ended and why it failed
    case "callFailed":
      call = {
        endedAt: occurredAt,
        failureCode: event.event.value.code || null,
        failureMessage: event.event.value.message || null,
      };
      break;
  }

  await database.transaction().execute(async (transaction) => {
    // Create the call's row if it does not exist yet
    await transaction
      .insertInto("calls")
      .values({ id: event.callId })
      .onConflict((conflict) => conflict.column("id").doNothing())
      .execute();

    // Save the event unless it was already saved
    await transaction
      .insertInto("callEvents")
      .values({
        id: event.id,
        callId: event.callId,
        type,
        occurredAt,
        payload: json[type] as JsonObject,
      })
      .onConflict((conflict) => conflict.column("id").doNothing())
      .execute();

    // Fill in the call's columns if this event sets any
    if (Object.keys(call).length > 0) {
      await transaction
        .updateTable("calls")
        .set(call)
        .where("id", "=", event.callId)
        .execute();
    }
  });
}
