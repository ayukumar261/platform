// NATS
import type { JetStreamClient } from "@nats-io/jetstream";

// Protobuf
import { create, type MessageInitShape, toBinary } from "@bufbuild/protobuf";

// Call Requests
import { CallRequestSchema } from "@repo/proto/calls/v1/requests";

// Errors
import { ServiceUnavailableError } from "../lib/errors/index.ts";

// Constants
const STREAM = "CALL_REQUESTS";
const SUBJECT = "call_requests.v1";

export type CallRequest = MessageInitShape<typeof CallRequestSchema> & {
  callId: string;
};

export type PublishCallRequest = (request: CallRequest) => Promise<void>;

/**
 * callRequestPublisher makes the function that queues calls for the bridge.
 *
 * The call ID is also the message ID, so JetStream keeps one copy of a request
 * that is sent twice. If JetStream does not confirm a request, it may still be
 * queued, so the call may still start.
 *
 * @param jetStream - The JetStream client that sends each request.
 * @returns A function that resolves once JetStream has stored the request, and
 *   throws ServiceUnavailableError if it does not confirm that.
 */
export function callRequestPublisher(
  jetStream: Pick<JetStreamClient, "publish">,
): PublishCallRequest {
  return async (request) => {
    const data = toBinary(
      CallRequestSchema,
      create(CallRequestSchema, request),
    );
    try {
      await jetStream.publish(SUBJECT, data, {
        msgID: request.callId,
        expect: { streamName: STREAM },
      });
    } catch (error) {
      throw new ServiceUnavailableError({
        code: "nats_unavailable",
        message:
          "Could not confirm the call request. The call may still start.",
        cause: error,
      });
    }
  };
}
