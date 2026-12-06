// NATS
import type { JsMsg } from "@nats-io/jetstream";

// Clients
import type { Database } from "../../clients/database.ts";

// Handlers
import { type ParsedCallEvent, parseCallEvent } from "./schema.ts";
import { storeCallEvent } from "./store.ts";

// Logs
import { log } from "../../lib/logs/index.ts";

// Constants
const RETRY_DELAY = 5000;

export type CallEventMessage = Pick<
  JsMsg,
  "subject" | "data" | "ack" | "nak" | "term"
>;

/**
 * handleCallEvent makes the function that stores each event from JetStream.
 *
 * The steps are:
 * 1. Check the event, and drop it if it is invalid.
 * 2. Store the event, and retry later if that fails.
 * 3. Acknowledge the event.
 *
 * @param database - The database that stores calls.
 * @returns A function that handles one message and never throws.
 */
export function handleCallEvent(
  database: Database,
): (message: CallEventMessage) => Promise<void> {
  return async (message) => {
    let event: ParsedCallEvent;
    try {
      event = parseCallEvent(message.data);
    } catch (error) {
      log.error("Call event rejected", {
        subject: message.subject,
        error: error instanceof Error ? error.message : String(error),
      });
      message.term();
      return;
    }

    try {
      await storeCallEvent(database, event);
    } catch (error) {
      log.error("Store call event failed", {
        event_id: event.id,
        call_id: event.callId,
        error: error instanceof Error ? error.message : String(error),
      });
      message.nak(RETRY_DELAY);
      return;
    }
    message.ack();
  };
}
