// Errors
import {
  BadGatewayError,
  ServiceUnavailableError,
} from "../lib/errors/index.ts";

// Clients
import type { Bridge, CallRequest } from "./bridge.types.ts";

export class BridgeClient implements Bridge {
  private readonly url: URL;
  private readonly token: string;
  private readonly timeoutMs: number;

  constructor(url: string, token: string, timeoutMs = 5000) {
    this.url = new URL("/call", url);
    this.token = token;
    this.timeoutMs = timeoutMs;
  }

  /**
   * createCall asks the bridge to start one outbound call,
   * connecting the provider's agent once the phone answers.
   *
   * The bridge owns the conversation after acceptance. A timeout can happen
   * after it has accepted the request, so this client never retries a POST.
   * Each new request can place another call.
   *
   * The error code "call_not_confirmed" means the call may have started. Every
   * other error means it did not.
   *
   * @param request - The call's ID, numbers, carrier, and agent.
   * @returns Resolves once the bridge accepts the call.
   * @throws ServiceUnavailableError when the bridge is unreachable or stopping.
   * @throws BadGatewayError when the bridge rejects the request.
   */
  async createCall(request: CallRequest): Promise<void> {
    let response: Response;
    try {
      // Send the request once
      response = await fetch(this.url, {
        method: "POST",
        headers: {
          Authorization: `Bearer ${this.token}`,
          "Content-Type": "application/json",
        },
        body: JSON.stringify({
          callId: request.callId,
          from: request.from,
          to: request.to,
          carrier: request.carrier,
          provider: request.provider,
          providerAgentId: request.providerAgentId,
        }),
        redirect: "error",
        signal: AbortSignal.timeout(this.timeoutMs),
      });
    } catch (error) {
      const { cause } = error as { cause?: { code?: string } };

      // Handle an unreachable bridge
      if (cause?.code === "ECONNREFUSED" || cause?.code === "ENOTFOUND") {
        throw new ServiceUnavailableError({
          code: "bridge_unavailable",
          message: "The bridge is not accepting calls.",
          cause: error,
        });
      }

      // Handle an unknown outcome
      throw new ServiceUnavailableError({
        code: "call_not_confirmed",
        message:
          "Could not confirm call acceptance. The call may already have started.",
        cause: error,
      });
    }

    // Reject unsuccessful replies
    await response.body?.cancel();
    if (response.status !== 202) {
      if (response.status === 503) {
        throw new ServiceUnavailableError({
          code: "bridge_unavailable",
          message: "The bridge is not accepting calls.",
        });
      }
      throw new BadGatewayError({
        code: "invalid_bridge_response",
        message: "The bridge could not accept the call request.",
        context: { bridge_status: response.status },
      });
    }
  }
}
