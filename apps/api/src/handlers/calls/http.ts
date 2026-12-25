// Node.js
import { randomUUID } from "node:crypto";

// Express
import type { RequestHandler } from "express";

// Call Requests
import { Provider } from "@repo/proto/calls/v1/events";
import { Carrier } from "@repo/proto/calls/v1/requests";

// Clients
import type { Database } from "../../clients/database.ts";
import type { PublishCallRequest } from "../../clients/nats.ts";

// Errors
import {
  ForbiddenError,
  HttpError,
  NotFoundError,
  UnsupportedMediaTypeError,
} from "../../lib/errors/index.ts";

// Handlers
import { parseCreateCallRequest, parseGetCallRequest } from "./schema.ts";

// Logs
import { log } from "../../lib/logs/index.ts";

// Constants
// TODO: Delete when Corbyn AI is live
const ALLOWED_PHONE_NUMBER = "+16695776260";
// TODO: Delete when Corbyn AI is live
const PHONE_NUMBER = "+16692011081";
const CARRIER = Carrier.TWILIO;
const PROVIDERS: Record<string, Provider> = { cartesia: Provider.CARTESIA };

/**
 * createCall handles POST /call, which queues a call for the bridge.
 *
 * The steps are:
 * 1. Check the body format, destination number, and agent ID.
 * 2. Require the owner's test number as the destination.
 * 3. Find the agent that talks on the call.
 * 4. Save the call under a new ID, before anything can refer to it.
 * 5. Queue the call in NATS and return HTTP 202 with the call ID.
 *
 * This development endpoint has no caller authentication. Anyone who can
 * reach it can request a call, but only to the number allowed above.
 *
 * Acceptance means NATS stored the request, which outlives a bridge restart.
 * It does not mean the phone answered. A saved call without events is
 * queued. It is marked as failed if NATS does not confirm the request, though
 * in rare cases that call can still start.
 * The "Call accepted" log and the bridge's later call logs share one call_id.
 *
 * @param database - The PostgreSQL database that stores agents and calls.
 * @param publish - Queues a call for the bridge.
 * @returns An Express handler whose errors reach the shared error middleware.
 */
export function createCall(
  database: Database,
  publish: PublishCallRequest,
): RequestHandler {
  return async (req, res) => {
    // Require a JSON request body
    const contentType = req
      .get("content-type")
      ?.split(";")[0]
      ?.trim()
      .toLowerCase();
    if (contentType !== "application/json") {
      throw new UnsupportedMediaTypeError({
        code: "unsupported_media_type",
        message: "Set Content-Type to application/json.",
      });
    }

    // Validate the destination and agent ID
    const request = parseCreateCallRequest(req.body);

    // Limit test calls to the owner's phone
    if (request.to !== ALLOWED_PHONE_NUMBER) {
      throw new ForbiddenError({
        code: "destination_not_allowed",
        message: "Calls are limited to the configured test number.",
      });
    }

    // Find the agent
    const agent = await database
      .selectFrom("agents")
      .select(["provider", "providerAgentId"])
      .where("id", "=", request.agentId)
      .executeTakeFirst();
    if (!agent) {
      throw new NotFoundError({
        code: "agent_not_found",
        message: "No agent exists with this agentId.",
      });
    }

    // Save the call
    const callId = randomUUID();
    await database
      .insertInto("calls")
      .values({
        id: callId,
        direction: "outbound",
        from: PHONE_NUMBER,
        to: request.to,
      })
      .execute();

    // Queue the call
    try {
      await publish({
        callId,
        from: PHONE_NUMBER,
        to: request.to,
        carrier: CARRIER,
        provider: PROVIDERS[agent.provider],
        providerAgentId: agent.providerAgentId,
      });
    } catch (error) {
      // Mark the call as failed
      if (error instanceof HttpError) {
        await database
          .updateTable("calls")
          .set({
            endedAt: new Date(),
            failureCode: error.code,
            failureMessage: error.message,
          })
          .where("id", "=", callId)
          .execute();
      }
      throw error;
    }
    log.info("Call accepted", {
      call_id: callId,
      agent_id: request.agentId,
      provider: agent.provider,
      provider_agent_id: agent.providerAgentId,
    });
    res.status(202).json({ callId });
  };
}

/**
 * getCall handles GET /call/:id, which returns a call and its events so far.
 *
 * The steps are:
 * 1. Check that the ID is a UUID.
 * 2. Find the call.
 * 3. Find its events, oldest first, and return both.
 *
 * The transcript is the agent_said and agent_heard events. The worker saves
 * events shortly after they happen, so a live call can be slightly behind.
 * Fields that are not known yet are null.
 *
 * @param database - The PostgreSQL database that stores calls and their events.
 * @returns An Express handler whose errors reach the shared error middleware.
 */
export function getCall(database: Database): RequestHandler {
  return async (req, res) => {
    const request = parseGetCallRequest(req.params);

    // Find the call
    const call = await database
      .selectFrom("calls")
      .select([
        "id",
        "direction",
        "from",
        "to",
        "createdAt",
        "answeredAt",
        "answeredBy",
        "endedAt",
        "endedBy",
        "failureCode",
        "failureMessage",
      ])
      .where("id", "=", request.id)
      .executeTakeFirst();
    if (!call) {
      throw new NotFoundError({
        code: "call_not_found",
        message: "No call exists with this ID.",
      });
    }

    // Find the call's events
    const events = await database
      .selectFrom("callEvents")
      .select(["id", "type", "occurredAt", "payload"])
      .where("callId", "=", request.id)
      .orderBy("occurredAt")
      .orderBy("id")
      .execute();
    res.json({ ...call, events });
  };
}
