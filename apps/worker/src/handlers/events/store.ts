// Protobuf
import { type JsonObject, toJson } from "@bufbuild/protobuf";
import { timestampDate } from "@bufbuild/protobuf/wkt";

// Call Events
import { CallEventSchema, Direction } from "@repo/proto/calls/v1/events";

// Clients
import type { Database } from "../../clients/database.ts";

// Handlers
import type { ParsedCallEvent } from "./schema.ts";

// Constants
const DIRECTIONS: Partial<Record<Direction, string>> = {
  [Direction.INBOUND]: "inbound",
  [Direction.OUTBOUND]: "outbound",
};

/**
 * storeCallEvent saves an event, and creates its call if it is missing.
 *
 * The steps are:
 * 1. Create the call's row if it is missing.
 * 2. Save the event as JSON unless it is already saved.
 * 3. Set the call's direction and numbers if this is call_started.
 *
 * The steps share one transaction. Duplicate or out-of-order events are safe,
 * because only call_started changes the call's columns. How the call went, such
 * as when it was answered and who ended it, is only in its events.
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

    // Record who called whom
    if (event.event.case === "callStarted") {
      await transaction
        .updateTable("calls")
        .set({
          direction: DIRECTIONS[event.event.value.direction],
          from: event.event.value.from,
          to: event.event.value.to,
        })
        .where("id", "=", event.callId)
        .execute();
    }
  });
}
