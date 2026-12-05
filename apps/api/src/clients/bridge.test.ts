// Node.js
import assert from "node:assert/strict";
import { once } from "node:events";
import { createServer, type RequestListener } from "node:http";
import { test, type TestContext } from "node:test";

// Errors
import {
  BadGatewayError,
  ServiceUnavailableError,
} from "../lib/errors/index.ts";

// Clients
import { BridgeClient } from "./bridge.ts";

// Constants
const REQUEST = {
  to: "+15551234567",
  provider: "cartesia",
  providerAgentId: "agent_123",
};
const BRIDGE_API_TOKEN = "private-token";
const BRIDGE_CALL_ID = "20bcefc3-f22d-5e65-a10c-ab17eb921376";

/**
 * listen serves a test handler on an unused local port.
 *
 * @param t - The test that closes the server when it ends.
 * @param handler - Answers each request.
 * @returns The server's base URL.
 */
async function listen(
  t: TestContext,
  handler: RequestListener,
): Promise<string> {
  const server = createServer(handler);
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  t.after(async () => {
    server.closeAllConnections();
    await new Promise<void>((resolve, reject) => {
      server.close((error) => (error ? reject(error) : resolve()));
    });
  });
  const address = server.address();
  assert.ok(address && typeof address !== "string");
  return `http://127.0.0.1:${address.port}`;
}

test("failed bridge responses are mapped without leaking bodies or retrying", async (t) => {
  for (const status of [400, 401, 403, 500, 503]) {
    let requests = 0;
    const url = await listen(t, (req, res) => {
      requests++;
      req.resume();
      res.writeHead(status);
      res.end("private-provider-detail");
    });
    await assert.rejects(
      new BridgeClient(url, BRIDGE_API_TOKEN).createCall(REQUEST),
      (error: unknown) => {
        assert.ok(
          error instanceof
            (status === 503 ? ServiceUnavailableError : BadGatewayError),
        );
        assert.ok(!error.message.includes("private-provider-detail"));
        return true;
      },
    );
    assert.equal(requests, 1);
  }
});

test("accepted calls return the bridge's call ID", async (t) => {
  const url = await listen(t, (req, res) => {
    req.resume();
    res.writeHead(202, { "Content-Type": "application/json" });
    res.end(JSON.stringify({ callId: BRIDGE_CALL_ID }));
  });
  assert.deepEqual(
    await new BridgeClient(url, BRIDGE_API_TOKEN).createCall(REQUEST),
    { callId: BRIDGE_CALL_ID },
  );
});

test("invalid acceptance replies cannot become successful API responses", async (t) => {
  for (const body of [
    "not JSON",
    "null",
    "{}",
    '{"callId":"wrong"}',
    '{"callId":123}',
    '{"callId":"7f89fb58-646e-44f1-b91c-a430c06bc912"}',
  ]) {
    let requests = 0;
    const url = await listen(t, (req, res) => {
      requests++;
      req.resume();
      res.writeHead(202, { "Content-Type": "application/json" });
      res.end(body);
    });
    await assert.rejects(
      new BridgeClient(url, BRIDGE_API_TOKEN).createCall(REQUEST),
      BadGatewayError,
    );
    assert.equal(requests, 1);
  }
});

test("deadlines cover both response headers and the response body", async (t) => {
  for (const sendHeaders of [false, true]) {
    let requests = 0;
    const url = await listen(t, (req, res) => {
      requests++;
      req.resume();
      if (sendHeaders) {
        res.writeHead(202, { "Content-Type": "application/json" });
        res.flushHeaders();
      }
    });
    await assert.rejects(
      new BridgeClient(url, BRIDGE_API_TOKEN, 100).createCall(REQUEST),
      sendHeaders ? BadGatewayError : ServiceUnavailableError,
    );
    assert.equal(requests, 1);
  }
});

test("redirects cannot forward bridge credentials or start a second request", async (t) => {
  let forwarded = 0;
  const destination = await listen(t, (req, res) => {
    forwarded++;
    req.resume();
    res.end();
  });
  const url = await listen(t, (req, res) => {
    req.resume();
    res.writeHead(307, { Location: `${destination}/call` });
    res.end();
  });
  await assert.rejects(
    new BridgeClient(url, BRIDGE_API_TOKEN).createCall(REQUEST),
    ServiceUnavailableError,
  );
  assert.equal(forwarded, 0);
});

test("connection failures become a service-unavailable error", async (t) => {
  const url = await listen(t, (req) => req.socket.destroy());
  await assert.rejects(
    new BridgeClient(url, BRIDGE_API_TOKEN).createCall(REQUEST),
    ServiceUnavailableError,
  );
});

test("a transport failure keeps the reason it failed", async () => {
  // Use port 65534, which has no listener, so the connection is refused
  await assert.rejects(
    new BridgeClient(
      "http://127.0.0.1:65534",
      BRIDGE_API_TOKEN,
      1000,
    ).createCall(REQUEST),
    (error: unknown) => {
      assert.ok(error instanceof ServiceUnavailableError);
      assert.ok(error.cause instanceof Error);
      return true;
    },
  );
});
